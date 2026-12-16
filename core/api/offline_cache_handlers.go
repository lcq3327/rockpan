package api

import "net/http"

func (s *Server) handleListOfflineCache(w http.ResponseWriter, _ *http.Request) {
	writeP6NotImplemented(w, "P6-02", "查看星标离线缓存列表")
}

func (s *Server) handlePinOfflineCache(w http.ResponseWriter, _ *http.Request) {
	writeP6NotImplemented(w, "P6-02", "固定星标文件至离线缓存")
}

func (s *Server) handleSyncOfflineCache(w http.ResponseWriter, _ *http.Request) {
	writeP6NotImplemented(w, "P6-02", "同步星标离线缓存")
}

func (s *Server) handleDeleteOfflineCache(w http.ResponseWriter, _ *http.Request, _ string) {
	writeP6NotImplemented(w, "P6-02", "清理离线缓存条目")
}

func (s *Server) handleReadOfflineCacheFile(w http.ResponseWriter, _ *http.Request, _ string) {
	writeP6NotImplemented(w, "P6-02", "读取已缓存离线文件")
}
