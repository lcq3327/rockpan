package api

import "net/http"

func (s *Server) handleDrivePhotoEXIF(w http.ResponseWriter, _ *http.Request, _ string) {
	writeP5NotImplemented(w, "P5-04", "drive_photo_exif")
}

func (s *Server) handleDriveAlbumTimeline(w http.ResponseWriter, _ *http.Request, _ string) {
	writeP5NotImplemented(w, "P5-04", "drive_album_timeline")
}
