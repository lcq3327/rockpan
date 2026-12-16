package api

import "net/http"

func (s *Server) handleStorageQuotas(w http.ResponseWriter, _ *http.Request) {
	writeP5NotImplemented(w, "P5-06", "storage_quotas")
}

func (s *Server) handleListUnionPools(w http.ResponseWriter, _ *http.Request) {
	writeP5NotImplemented(w, "P5-06", "union_list")
}

func (s *Server) handleCreateUnionPool(w http.ResponseWriter, _ *http.Request) {
	writeP5NotImplemented(w, "P5-06", "union_create")
}

func (s *Server) handlePatchUnionPool(w http.ResponseWriter, _ *http.Request, _ string) {
	writeP5NotImplemented(w, "P5-06", "union_patch")
}

func (s *Server) handleDeleteUnionPool(w http.ResponseWriter, _ *http.Request, _ string) {
	writeP5NotImplemented(w, "P5-06", "union_delete")
}

func (s *Server) handleListUnionFiles(w http.ResponseWriter, _ *http.Request, _ string) {
	writeP5NotImplemented(w, "P5-06", "union_ls")
}

func (s *Server) handleUploadUnionFile(w http.ResponseWriter, _ *http.Request, _ string) {
	writeP5NotImplemented(w, "P5-06", "union_upload")
}
