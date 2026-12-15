package server

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"

	"github.com/dbrmbota/excaly/internal/review"
)

const maxNotesBodyBytes int64 = 64 << 10

type notesListResponse struct {
	Notes []review.Note `json:"notes"`
}

func (s *Server) handleGetNotes(w http.ResponseWriter, r *http.Request) {
	if s.review == nil {
		writeError(w, http.StatusServiceUnavailable, "notes unavailable")
		return
	}
	doc, err := s.review.ReadNotes()
	if err != nil {
		s.cfg.logger.Warn("read notes", "error", err)
		writeError(w, http.StatusServiceUnavailable, "notes unavailable")
		return
	}
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)
		return
	}
	notes := doc.Notes
	if notes == nil {
		notes = []review.Note{}
	}
	writeJSON(w, http.StatusOK, notesListResponse{Notes: notes})
}

func (s *Server) handlePostNotes(w http.ResponseWriter, r *http.Request) {
	if s.review == nil {
		writeError(w, http.StatusServiceUnavailable, "notes unavailable")
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "content type must be application/json")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxNotesBodyBytes)
	var req review.AddInput
	if !decodeSingleJSONObject(w, r, &req) {
		return
	}
	note, err := s.review.AddNote(r.Context(), req)
	if err != nil {
		if errors.Is(err, review.ErrInvalidNote) {
			writeError(w, http.StatusBadRequest, "invalid note: elementIds and non-blank body are required")
			return
		}
		s.cfg.logger.Warn("add note", "error", err)
		writeError(w, http.StatusServiceUnavailable, "notes unavailable")
		return
	}
	writeJSON(w, http.StatusCreated, note)
}

func (s *Server) handleDeleteNote(w http.ResponseWriter, r *http.Request) {
	if s.review == nil {
		writeError(w, http.StatusServiceUnavailable, "notes unavailable")
		return
	}
	id := r.PathValue("id")
	if err := s.review.DeleteNote(r.Context(), id); err != nil {
		if errors.Is(err, review.ErrNoteNotFound) {
			writeError(w, http.StatusNotFound, "note not found")
			return
		}
		s.cfg.logger.Warn("delete note", "error", err)
		writeError(w, http.StatusServiceUnavailable, "notes unavailable")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusNoContent)
}

func decodeSingleJSONObject(w http.ResponseWriter, r *http.Request, dst any) bool {
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		writeDecodeError(w, err)
		return false
	}
	var trailing json.RawMessage
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err != nil {
			writeDecodeError(w, err)
		} else {
			writeError(w, http.StatusBadRequest, "unexpected data after request body")
		}
		return false
	}
	return true
}

func writeDecodeError(w http.ResponseWriter, err error) {
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
		return
	}
	writeError(w, http.StatusBadRequest, "invalid request body")
}
