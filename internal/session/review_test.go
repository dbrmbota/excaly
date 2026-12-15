package session_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dbrmbota/excaly/internal/inspect"
	"github.com/dbrmbota/excaly/internal/review"
	"github.com/dbrmbota/excaly/internal/session"
)

func TestClientWaitReviewSuccessDefaultAndAuth(t *testing.T) {
	_, canonical := canonicalScene(t)
	stub, addr := newStubControl(t, canonical)
	var gotTimeoutMs atomic.Int64
	var hits atomic.Int32
	wantRes := review.Result{
		Verdict:    review.VerdictApprovedWithNotes,
		GlobalNote: "minor tweak",
		Revision:   4,
		Notes: []review.Note{{
			ID:         "n1",
			ElementIDs: []string{"el-1"},
			Body:       "rename",
			CreatedAt:  "2026-04-17T12:00:00Z",
		}},
		Elements:      []inspect.Target{{ID: "el-1", Type: "rectangle", Label: "Auth"}},
		UnresolvedIDs: []string{},
	}
	stub.setWaitReviewHandler(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get("Authorization") != "Bearer "+stub.token {
			writeStubJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		var body struct {
			TimeoutMs int64 `json:"timeoutMs"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeStubJSON(w, http.StatusBadRequest, map[string]string{"error": "bad"})
			return
		}
		gotTimeoutMs.Store(body.TimeoutMs)
		writeStubJSON(w, http.StatusOK, wantRes)
	})

	client := session.NewClientWithTimeout(15 * time.Millisecond)
	desc := makeDesc(canonical, addr, stub.token)

	// Timeout=0 defaults to 30m (1800000 ms) and ignores 15ms probe timeout.
	got, err := client.WaitReview(t.Context(), desc, 0)
	if err != nil {
		t.Fatalf("WaitReview(0) error: %v", err)
	}
	if gotTimeoutMs.Load() != 1800000 || !reflect.DeepEqual(got, wantRes) {
		t.Fatalf("WaitReview(0) = timeoutMs=%d res=%+v, want 1800000 / %+v", gotTimeoutMs.Load(), got, wantRes)
	}
	_, _, _, auth, origin, cookie := stub.snapshot()
	if auth != "Bearer "+stub.token || len(origin) != 0 || cookie != "" {
		t.Errorf("headers auth=%q origin=%v cookie=%q", auth, origin, cookie)
	}

	// Long-poll outlives 15ms probe timeout.
	stub.setWaitReviewHandler(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		time.Sleep(80 * time.Millisecond)
		writeStubJSON(w, http.StatusOK, wantRes)
	})
	if _, err := client.WaitReview(t.Context(), desc, 500*time.Millisecond); err != nil {
		t.Fatalf("WaitReview outliving 15ms probe timeout failed: %v", err)
	}
}

func TestClientWaitReviewFailuresNoRetryNoRedirectAndGrace(t *testing.T) {
	_, canonical := canonicalScene(t)
	stub, addr := newStubControl(t, canonical)
	desc := makeDesc(canonical, addr, stub.token)
	client := session.NewClient()
	var hits atomic.Int32

	// Invalid timeout bounds & sub-ms rejected before network call.
	for _, bad := range []time.Duration{-time.Second, 500 * time.Microsecond, 1500 * time.Microsecond, 25 * time.Hour} {
		if _, err := client.WaitReview(t.Context(), desc, bad); !errors.Is(err, review.ErrInvalidWaitTimeout) {
			t.Errorf("WaitReview(%s) = %v, want ErrInvalidWaitTimeout", bad, err)
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("hits = %d, want 0", hits.Load())
	}

	// Only HTTP 408 maps to review.ErrWaitTimeout; never retried.
	stub.setWaitReviewHandler(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		writeStubJSON(w, http.StatusRequestTimeout, map[string]string{"error": "review wait timed out"})
	})
	_, err := client.WaitReview(t.Context(), desc, 100*time.Millisecond)
	if !errors.Is(err, review.ErrWaitTimeout) || hits.Load() != 1 {
		t.Fatalf("408 wait err=%v hits=%d, want ErrWaitTimeout and 1 hit", err, hits.Load())
	}

	// HTTP 503 maps to review.ErrUnavailable (not ErrWaitTimeout).
	stub.setWaitReviewHandler(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		writeStubJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "notes unavailable"})
	})
	_, err = client.WaitReview(t.Context(), desc, 100*time.Millisecond)
	if !errors.Is(err, review.ErrUnavailable) || errors.Is(err, review.ErrWaitTimeout) || hits.Load() != 2 {
		t.Fatalf("503 wait err=%v hits=%d", err, hits.Load())
	}

	// HTTP 500 / malformed 200 / redirect must NOT look like ErrWaitTimeout or retry.
	stub.setWaitReviewHandler(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		writeStubJSON(w, http.StatusInternalServerError, map[string]string{"error": "boom"})
	})
	_, err = client.WaitReview(t.Context(), desc, 100*time.Millisecond)
	if err == nil || errors.Is(err, review.ErrWaitTimeout) || hits.Load() != 3 {
		t.Fatalf("500 wait err=%v hits=%d", err, hits.Load())
	}

	stub.setWaitReviewHandler(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"verdict":"approved"}`)
	})
	_, err = client.WaitReview(t.Context(), desc, 100*time.Millisecond)
	if err == nil || errors.Is(err, review.ErrWaitTimeout) {
		t.Fatalf("malformed 200 wait err=%v", err)
	}

	stub.setWaitReviewHandler(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/api/health2", http.StatusTemporaryRedirect)
	})
	if _, err := client.WaitReview(t.Context(), desc, 100*time.Millisecond); err == nil {
		t.Fatal("WaitReview followed redirect")
	}
	if _, _, redirectHits, _, _, _ := stub.snapshot(); redirectHits != 0 {
		t.Errorf("redirectHits = %d, want 0", redirectHits)
	}

	// Server sleeping past timeout + 1s (within 5s grace) still delivers 408; caller shorter ctx cancels early without ErrWaitTimeout.
	stub.setWaitReviewHandler(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(150 * time.Millisecond):
			writeStubJSON(w, http.StatusRequestTimeout, map[string]string{"error": "review wait timed out"})
		case <-r.Context().Done():
		}
	})
	if _, err := client.WaitReview(t.Context(), desc, 20*time.Millisecond); !errors.Is(err, review.ErrWaitTimeout) {
		t.Fatalf("5s grace wait err=%v, want ErrWaitTimeout", err)
	}

	shortCtx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	if _, err := client.WaitReview(shortCtx, desc, 5*time.Second); !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, review.ErrWaitTimeout) {
		t.Fatalf("caller deadline err=%v, want DeadlineExceeded and NOT ErrWaitTimeout", err)
	}
}
