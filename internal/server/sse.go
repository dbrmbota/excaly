package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	filesync "github.com/dbrmbota/excaly/internal/sync"
)

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	header := w.Header()
	header.Set("Content-Type", "text/event-stream")
	header.Set("Cache-Control", "no-cache")
	header.Set("X-Content-Type-Options", "nosniff")
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}

	states, unsubscribe := s.broker.Subscribe()
	defer unsubscribe()
	stream := s.render.connect()
	defer s.render.disconnect(stream, s.selection.Reset)

	flush := func() error { return http.NewResponseController(w).Flush() }
	if _, err := io.WriteString(w, ": connected\n\n"); err != nil {
		return
	}
	if err := flush(); err != nil {
		return
	}

	ticker := time.NewTicker(s.cfg.keepaliveInterval)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.sseDone:
			return
		case <-stream.wake:
			id, ok := s.render.takeDispatch(stream)
			if !ok {
				continue
			}
			if err := writeSSERender(w, id); err != nil {
				return
			}
		case state, ok := <-states:
			if !ok {
				return
			}
			if err := writeSSEState(w, state); err != nil {
				return
			}
		case <-ticker.C:
			if _, err := io.WriteString(w, ": keepalive\n\n"); err != nil {
				return
			}
		}
		if err := flush(); err != nil {
			return
		}
	}
}

func writeSSERender(w io.Writer, requestID string) error {
	data, err := json.Marshal(struct {
		RequestID string `json:"requestId"`
	}{requestID})
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "event: render\ndata: %s\n\n", data)
	return err
}

func writeSSEState(w io.Writer, state filesync.State) error {
	event := "invalid"
	if state.Status == filesync.StatusOK {
		event = "scene"
	}
	data, err := json.Marshal(newFileResponse(state, nil))
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data)
	return err
}
