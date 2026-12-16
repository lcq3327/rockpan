package api

import "net/http"

func (s *Server) handleGetMobilePhotoBackup(w http.ResponseWriter, _ *http.Request) {
	writeP6NotImplemented(w, "P6-02", "读取移动端自动相册备份配置")
}

func (s *Server) handleSaveMobilePhotoBackup(w http.ResponseWriter, _ *http.Request) {
	writeP6NotImplemented(w, "P6-02", "保存移动端自动相册备份配置")
}

func (s *Server) handleRunMobilePhotoBackup(w http.ResponseWriter, _ *http.Request) {
	writeP6NotImplemented(w, "P6-02", "触发移动端相册增量备份")
}
