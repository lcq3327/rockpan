package api

import "net/http"

func (s *Server) handleVFSDiff(w http.ResponseWriter, _ *http.Request) {
	writeP5NotImplemented(w, "P5-02", "vfs_diff")
}
