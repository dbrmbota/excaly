package server

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"

	filesync "github.com/dbrmbota/excaly/internal/sync"
)

type fileResponse struct {
	Status         filesync.Status `json:"status"`
	Revision       int64           `json:"revision"`
	Content        json.RawMessage `json:"content,omitempty"`
	Error          string          `json:"error,omitempty"`
	TestDebounceMs *int64          `json:"testDebounceMs,omitempty"`
}

type saveRequest struct {
	BaseRevision *int64          `json:"baseRevision"`
	Content      json.RawMessage `json:"content"`
	Force        bool            `json:"force"`
}

func newFileResponse(state filesync.State, testDebounceMs *int64) fileResponse {
	resp := fileResponse{Status: state.Status, Revision: state.Revision, TestDebounceMs: testDebounceMs}
	if state.Status == filesync.StatusOK {
		resp.Content = state.Content
	} else {
		resp.Error = state.Error
	}
	return resp
}

func (s *Server) handleGetFile(w http.ResponseWriter, r *http.Request) {
	state := s.file.Snapshot()
	var testDebounceMs *int64
	if d := s.cfg.testSaveDebounce; d > 0 {
		ms := max(d.Milliseconds(), 1)
		testDebounceMs = &ms
	}
	writeJSON(w, http.StatusOK, newFileResponse(state, testDebounceMs))
}

func (s *Server) handlePutFile(w http.ResponseWriter, r *http.Request) {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "content type must be application/json")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, s.cfg.maxBodyBytes)
	bodyError := func(err error) {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid request body")
	}

	dec := json.NewDecoder(r.Body)
	var req saveRequest
	if err := dec.Decode(&req); err != nil {
		bodyError(err)
		return
	}
	var trailing json.RawMessage
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err != nil {
			bodyError(err)
		} else {
			writeError(w, http.StatusBadRequest, "unexpected data after request body")
		}
		return
	}
	if req.BaseRevision == nil || *req.BaseRevision < 1 {
		writeError(w, http.StatusBadRequest, "baseRevision must be at least 1")
		return
	}

	rev, err := s.file.Save(*req.BaseRevision, req.Content, req.Force)
	if err != nil {
		var conflict *filesync.ConflictError
		switch {
		case errors.As(err, &conflict):
			s.broker.Publish(conflict.State)
			writeJSON(w, http.StatusConflict, newFileResponse(conflict.State, nil))
		case errors.Is(err, filesync.ErrInvalidContent):
			writeError(w, http.StatusBadRequest, "invalid scene JSON")
		default:
			s.cfg.logger.Error("save scene file", "error", err)
			writeError(w, http.StatusInternalServerError, "failed to save file")
		}
		return
	}
	s.broker.Publish(s.file.Snapshot())
	writeJSON(w, http.StatusOK, fileResponse{Status: filesync.StatusOK, Revision: rev})
}
