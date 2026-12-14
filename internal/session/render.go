package session

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/dbrmbota/excaly/internal/render"
)

const (
	maxRenderImageBytes = 64 << 20
	maxRenderErrorBytes = 64 << 10
	maxRenderTimeoutMs  = 300000
)

// RenderError is a render failure the server reported after dispatching to a tab.
type RenderError struct {
	Code    string
	Message string
}

func (e *RenderError) Error() string {
	switch e.Code {
	case "busy":
		return "another render is already in progress for this file; retry when it finishes"
	case "export_failed":
		return "browser export failed: " + e.Message
	case "tab_disconnected":
		return "the browser tab disconnected before finishing the render; retry"
	case "invalid_result":
		return "the browser returned an invalid render result: " + e.Message
	case "timeout":
		return "the browser tab did not finish the render in time; retry or raise --timeout"
	case "shutting_down":
		return "the excaly session is shutting down"
	default:
		return e.Message
	}
}

// Render sends the payload with the time left on ctx as the server-side budget.
func (c *Client) Render(ctx context.Context, desc Descriptor, payload render.Payload) (render.Image, error) {
	if err := desc.Validate(desc.FilePath); err != nil {
		return render.Image{}, err
	}
	envelope, err := json.Marshal(payload)
	if err != nil {
		return render.Image{}, fmt.Errorf("session: encode render input: %w", err)
	}
	if len(envelope) > render.MaxSceneBytes {
		return render.Image{}, fmt.Errorf("session: render input exceeds %d bytes", render.MaxSceneBytes)
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		return render.Image{}, errors.New("session: render requires a context deadline")
	}

	remainingMs := time.Until(deadline).Milliseconds()
	if remainingMs < 1 {
		return render.Image{}, fmt.Errorf("session: less than 1ms left to render: %w", context.DeadlineExceeded)
	}
	tail := fmt.Sprintf(`,"timeoutMs":%d}`, min(remainingMs, maxRenderTimeoutMs))
	head := envelope[:len(envelope)-1]
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+desc.Addr+"/api/control/render",
		io.MultiReader(bytes.NewReader(head), strings.NewReader(tail)))
	if err != nil {
		return render.Image{}, err
	}
	req.ContentLength = int64(len(head) + len(tail))
	req.Header.Set("Authorization", "Bearer "+desc.Token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.renderClient.Do(req)
	if err != nil {
		return render.Image{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return render.Image{}, renderFailure(resp)
	}
	return readRenderImage(resp, payload.Options.Format)
}

func readRenderImage(resp *http.Response, format render.Format) (render.Image, error) {
	wantType := "image/png"
	if format == render.FormatSVG {
		wantType = "image/svg+xml"
	}
	mediaType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || mediaType != wantType {
		return render.Image{}, fmt.Errorf("session: render returned content type %q, want %s", resp.Header.Get("Content-Type"), wantType)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxRenderImageBytes+1))
	if err != nil {
		return render.Image{}, fmt.Errorf("session: read render image: %w", err)
	}
	switch {
	case len(data) > maxRenderImageBytes:
		return render.Image{}, fmt.Errorf("session: render image exceeds %d bytes", maxRenderImageBytes)
	case resp.ContentLength >= 0 && int64(len(data)) != resp.ContentLength:
		return render.Image{}, fmt.Errorf("session: render image is %d bytes, server advertised %d", len(data), resp.ContentLength)
	case len(data) == 0:
		return render.Image{}, errors.New("session: render returned an empty image")
	}
	width, err := parseRenderDimension(resp.Header, "X-Excaly-Width")
	if err != nil {
		return render.Image{}, err
	}
	height, err := parseRenderDimension(resp.Header, "X-Excaly-Height")
	if err != nil {
		return render.Image{}, err
	}
	return render.Image{Bytes: data, Format: format, Width: width, Height: height}, nil
}

func parseRenderDimension(header http.Header, name string) (float64, error) {
	v, err := strconv.ParseFloat(header.Get(name), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
		return 0, fmt.Errorf("session: render returned invalid %s %q", name, header.Get(name))
	}
	return v, nil
}

// renderFailure matches status and code together, so ordinary HTTP errors never read as no-tab.
func renderFailure(resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxRenderErrorBytes))
	var envelope struct {
		Code  string `json:"code"`
		Error string `json:"error"`
	}
	_ = json.Unmarshal(body, &envelope)

	switch [2]any{resp.StatusCode, envelope.Code} {
	case [2]any{http.StatusConflict, "no_tab"}:
		return fmt.Errorf("%w (%s)", render.ErrNoTab, envelope.Error)
	case [2]any{http.StatusConflict, "busy"},
		[2]any{http.StatusUnprocessableEntity, "export_failed"},
		[2]any{http.StatusBadGateway, "tab_disconnected"},
		[2]any{http.StatusBadGateway, "invalid_result"},
		[2]any{http.StatusGatewayTimeout, "timeout"},
		[2]any{http.StatusServiceUnavailable, "shutting_down"}:
		return &RenderError{Code: envelope.Code, Message: envelope.Error}
	}
	if envelope.Error != "" {
		return fmt.Errorf("session: render status %d: %s", resp.StatusCode, envelope.Error)
	}
	return fmt.Errorf("session: render status %d", resp.StatusCode)
}

// LiveExecutor renders through an existing browser tab of the file's session.
type LiveExecutor struct {
	Registry *Registry
	Client   *Client
}

func (e LiveExecutor) Execute(ctx context.Context, in render.Input) (render.Image, error) {
	desc, health, err := e.Registry.Lookup(ctx, in.File)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return render.Image{}, ctxErr
		}
		if errors.Is(err, ErrNotFound) || errors.Is(err, ErrStale) {
			return render.Image{}, fmt.Errorf("%w: %w", render.ErrNoTab, err)
		}
		return render.Image{}, err
	}
	if health.Tabs < 1 {
		return render.Image{}, render.ErrNoTab
	}
	img, err := e.Client.Render(ctx, desc, in.Payload)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return render.Image{}, ctxErr
		}
		return render.Image{}, err
	}
	return img, nil
}
