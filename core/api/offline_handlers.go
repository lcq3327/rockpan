package api

import "net/http"

func (s *Server) handleListOfflineTasks(w http.ResponseWriter, _ *http.Request) {
	writeP5NotImplemented(w, "P5-08", "offline_tasks_list")
}

func (s *Server) handleCreateOfflineTask(w http.ResponseWriter, _ *http.Request) {
	writeP5NotImplemented(w, "P5-08", "offline_tasks_create")
}

func (s *Server) handleCancelOfflineTask(w http.ResponseWriter, _ *http.Request, _ string) {
	writeP5NotImplemented(w, "P5-08", "offline_tasks_cancel")
}
