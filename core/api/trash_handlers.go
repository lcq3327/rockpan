package api

import "net/http"

func (s *Server) handleListTrash(w http.ResponseWriter, _ *http.Request) {
	writeP5NotImplemented(w, "P5-07", "trash_list")
}

func (s *Server) handleRestoreTrash(w http.ResponseWriter, _ *http.Request) {
	writeP5NotImplemented(w, "P5-07", "trash_restore")
}

func (s *Server) handlePurgeTrash(w http.ResponseWriter, _ *http.Request) {
	writeP5NotImplemented(w, "P5-07", "trash_purge")
}
