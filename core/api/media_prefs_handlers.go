package api

import "net/http"

func (s *Server) handleGetMediaPrefs(w http.ResponseWriter, _ *http.Request) {
	writeP5NotImplemented(w, "P5-04", "media_prefs_get")
}

func (s *Server) handleSaveMediaPrefs(w http.ResponseWriter, _ *http.Request) {
	writeP5NotImplemented(w, "P5-04", "media_prefs_save")
}
