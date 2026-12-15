package session

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/dbrmbota/excaly/internal/review"
)

const (
	waitResponseGrace   = 5 * time.Second
	maxReviewErrorBytes = 64 << 10
	maxReviewBodyBytes  = 16 << 20
)

// WaitReview waits up to timeout (default 30m) for a review verdict using the
// non-redirecting render transport plus a 5s response grace.
func (c *Client) WaitReview(ctx context.Context, desc Descriptor, timeout time.Duration) (review.Result, error) {
	if err := desc.Validate(desc.FilePath); err != nil {
		return review.Result{}, err
	}
	if timeout == 0 {
		timeout = review.DefaultWaitTimeout
	}
	if err := review.ValidateWaitTimeout(timeout); err != nil {
		return review.Result{}, err
	}
	if timeout%time.Millisecond != 0 {
		return review.Result{}, fmt.Errorf("%w: must be whole milliseconds", review.ErrInvalidWaitTimeout)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return review.Result{}, err
	}

	reqBody, err := json.Marshal(struct {
		TimeoutMs int64 `json:"timeoutMs"`
	}{
		TimeoutMs: timeout.Milliseconds(),
	})
	if err != nil {
		return review.Result{}, fmt.Errorf("session: encode review wait request: %w", err)
	}

	reqCtx, cancel := context.WithTimeout(ctx, timeout+waitResponseGrace)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, "http://"+desc.Addr+"/api/control/review/wait", bytes.NewReader(reqBody))
	if err != nil {
		return review.Result{}, err
	}
	req.Header.Set("Authorization", "Bearer "+desc.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := c.renderClient.Do(req)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return review.Result{}, ctxErr
		}
		return review.Result{}, fmt.Errorf("session: review wait request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return review.Result{}, reviewWaitFailure(resp)
	}

	var res review.Result
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxReviewBodyBytes)).Decode(&res); err != nil {
		return review.Result{}, fmt.Errorf("session: decode review result: %w", err)
	}
	if !review.IsValidVerdict(res.Verdict) || res.Notes == nil || res.Elements == nil || res.UnresolvedIDs == nil {
		return review.Result{}, errors.New("session: malformed review result payload")
	}
	return res, nil
}

func reviewWaitFailure(resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxReviewErrorBytes))
	var envelope struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(body, &envelope)
	switch resp.StatusCode {
	case http.StatusRequestTimeout:
		return review.ErrWaitTimeout
	case http.StatusServiceUnavailable:
		if envelope.Error != "" {
			return fmt.Errorf("%w: %s", review.ErrUnavailable, envelope.Error)
		}
		return review.ErrUnavailable
	case http.StatusBadRequest:
		if envelope.Error != "" {
			return fmt.Errorf("%w: %s", review.ErrInvalidWaitTimeout, envelope.Error)
		}
		return review.ErrInvalidWaitTimeout
	default:
		if envelope.Error != "" {
			return fmt.Errorf("session: review wait status %d: %s", resp.StatusCode, envelope.Error)
		}
		return fmt.Errorf("session: review wait status %d", resp.StatusCode)
	}
}
