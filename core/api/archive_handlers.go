package api

import "net/http"

func (s *Server) handleArchiveList(w http.ResponseWriter, _ *http.Request, _ string) {
	writeP5NotImplemented(w, "P5-01", "archive_ls")
}

func (s *Server) handleArchivePreview(w http.ResponseWriter, _ *http.Request, _ string) {
	writeP5NotImplemented(w, "P5-01", "archive_preview")
}

func (s *Server) handleArchiveExtract(w http.ResponseWriter, _ *http.Request, _ string) {
	writeP5NotImplemented(w, "P5-01", "archive_extract")
}
