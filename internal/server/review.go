package server

import (
	"errors"
	"net/http"
	"time"

	"github.com/dbrmbota/excaly/internal/review"
	filesync "github.com/dbrmbota/excaly/internal/sync"
)

const (
	minWaitTimeoutMs = int64(review.MinWaitTimeout / time.Millisecond)
	maxWaitTimeoutMs = int64(review.MaxWaitTimeout / time.Millisecond)
)

type reviewSubmitResponse struct {
	Delivered bool `json:"delivered"`
}

type reviewWaitRequest struct {
	TimeoutMs *int64 `json:"timeoutMs"`
}

func (s *Server) handlePostReviewSubmit(w http.ResponseWriter, r *http.Request) {
	if s.review == nil {
		writeError(w, http.StatusServiceUnavailable, "notes unavailable")
		return
	}
	if !hasMediaType(r, "application/json") {
		writeError(w, http.StatusUnsupportedMediaType, "content type must be application/json")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxNotesBodyBytes)
	var req review.SubmitInput
	if !decodeSingleJSONObject(w, r, &req) {
		return
	}
	state := s.file.Snapshot()
	snap := review.SceneSnapshot{
		Valid:    state.Status == filesync.StatusOK,
		Revision: state.Revision,
		Content:  state.Content,
		Error:    state.Error,
	}
	delivered, err := s.review.Submit(req, snap)
	if err != nil {
		if errors.Is(err, review.ErrInvalidVerdict) {
			writeError(w, http.StatusBadRequest, "verdict must be approved, approved_with_notes, or changes_requested")
			return
		}
		s.cfg.logger.Warn("submit review", "error", err)
		writeError(w, http.StatusServiceUnavailable, "notes unavailable")
		return
	}
	writeJSON(w, http.StatusOK, reviewSubmitResponse{Delivered: delivered})
}

func (s *Server) handleControlReviewWait(w http.ResponseWriter, r *http.Request) {
	if s.review == nil {
		writeError(w, http.StatusServiceUnavailable, "notes unavailable")
		return
	}
	if !hasMediaType(r, "application/json") {
		writeError(w, http.StatusUnsupportedMediaType, "content type must be application/json")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxNotesBodyBytes)
	var req reviewWaitRequest
	if !decodeSingleJSONObject(w, r, &req) {
		return
	}
	timeout := review.DefaultWaitTimeout
	if req.TimeoutMs != nil {
		if *req.TimeoutMs < minWaitTimeoutMs || *req.TimeoutMs > maxWaitTimeoutMs {
			writeError(w, http.StatusBadRequest, review.ErrInvalidWaitTimeout.Error())
			return
		}
		timeout = time.Duration(*req.TimeoutMs) * time.Millisecond
	}
	res, err := s.review.Wait(r.Context(), timeout)
	if err != nil {
		switch {
		case errors.Is(err, review.ErrWaitTimeout):
			writeError(w, http.StatusRequestTimeout, "review wait timed out")
		case errors.Is(err, review.ErrInvalidWaitTimeout):
			writeError(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, review.ErrUnavailable), errors.Is(err, review.ErrServiceClosed):
			s.cfg.logger.Warn("wait review", "error", err)
			writeError(w, http.StatusServiceUnavailable, "notes unavailable")
		}
		return
	}
	writeJSON(w, http.StatusOK, res)
}
