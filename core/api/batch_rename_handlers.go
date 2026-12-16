package api

import "net/http"

func (s *Server) handleBatchRenamePreview(w http.ResponseWriter, _ *http.Request, _ string) {
	writeP5NotImplemented(w, "P5-02", "batch_rename_preview")
}

func (s *Server) handleBatchRenameExecute(w http.ResponseWriter, _ *http.Request, _ string) {
	writeP5NotImplemented(w, "P5-02", "batch_rename_execute")
}

func (s *Server) handleBatchRenameRollback(w http.ResponseWriter, _ *http.Request, _ string) {
	writeP5NotImplemented(w, "P5-02", "batch_rename_rollback")
}
