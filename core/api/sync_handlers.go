package api

import "net/http"

func (s *Server) handleListSyncPairs(w http.ResponseWriter, _ *http.Request) {
	writeP6NotImplemented(w, "P6-01", "列出双向同步规则")
}

func (s *Server) handleCreateSyncPair(w http.ResponseWriter, _ *http.Request) {
	writeP6NotImplemented(w, "P6-01", "创建双向同步规则")
}

func (s *Server) handlePatchSyncPair(w http.ResponseWriter, _ *http.Request, _ string) {
	writeP6NotImplemented(w, "P6-01", "更新双向同步规则")
}

func (s *Server) handleDeleteSyncPair(w http.ResponseWriter, _ *http.Request, _ string) {
	writeP6NotImplemented(w, "P6-01", "删除双向同步规则")
}

func (s *Server) handleDryRunSyncPair(w http.ResponseWriter, _ *http.Request, _ string) {
	writeP6NotImplemented(w, "P6-01", "双向同步差异预演")
}

func (s *Server) handleRunSyncPair(w http.ResponseWriter, _ *http.Request, _ string) {
	writeP6NotImplemented(w, "P6-01", "执行受控双向同步")
}

func (s *Server) handleListSyncConflicts(w http.ResponseWriter, _ *http.Request, _ string) {
	writeP6NotImplemented(w, "P6-01", "查询双向同步冲突列表")
}

func (s *Server) handleResolveSyncConflict(w http.ResponseWriter, _ *http.Request, _, _ string) {
	writeP6NotImplemented(w, "P6-01", "裁决双向同步冲突")
}
