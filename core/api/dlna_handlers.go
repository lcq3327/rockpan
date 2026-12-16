package api

import "net/http"

func (s *Server) handleListDLNADevices(w http.ResponseWriter, _ *http.Request) {
	writeP5NotImplemented(w, "P5-05", "dlna_devices")
}

func (s *Server) handleDLNACast(w http.ResponseWriter, _ *http.Request) {
	writeP5NotImplemented(w, "P5-05", "dlna_cast")
}

func (s *Server) handleDLNAControl(w http.ResponseWriter, _ *http.Request) {
	writeP5NotImplemented(w, "P5-05", "dlna_control")
}

func (s *Server) handleDrivePlaylistM3U(w http.ResponseWriter, _ *http.Request, _ string) {
	writeP5NotImplemented(w, "P5-05", "drive_playlist_m3u")
}
