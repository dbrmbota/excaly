package server

import "net/http"

type shutdownResponse struct {
	Status string `json:"status"`
}

func (s *Server) handleShutdown(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusAccepted, shutdownResponse{Status: "shutting_down"})
	_ = http.NewResponseController(w).Flush()
	s.shutdownOnce.Do(func() { close(s.shutdownReq) })
}
