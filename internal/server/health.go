package server

import "net/http"

type healthResponse struct {
	Status   string `json:"status"`
	FilePath string `json:"filePath"`
	Revision int64  `json:"revision"`
	Tabs     int    `json:"tabs"`
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	state := s.file.Snapshot()
	writeJSON(w, http.StatusOK, healthResponse{
		Status:   "ok",
		FilePath: s.file.TargetPath(),
		Revision: state.Revision,
		Tabs:     s.Tabs(),
	})
}
