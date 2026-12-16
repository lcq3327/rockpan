package api

import "net/http"

func (s *Server) handleStorageAnalytics(w http.ResponseWriter, _ *http.Request) {
	writeP5NotImplemented(w, "P5-03", "storage_analytics")
}

func (s *Server) handleCleanEmptyDirs(w http.ResponseWriter, _ *http.Request) {
	writeP5NotImplemented(w, "P5-03", "clean_empty_dirs")
}
