package api

import "net/http"

func (s *Server) handleGetConsoleStatus(w http.ResponseWriter, _ *http.Request) {
	writeP6NotImplemented(w, "P6-03", "读取无头控制台运行态")
}

func (s *Server) handleListConsoleShares(w http.ResponseWriter, _ *http.Request) {
	writeP6NotImplemented(w, "P6-03", "列出只读外链分享")
}

func (s *Server) handleCreateConsoleShare(w http.ResponseWriter, _ *http.Request) {
	writeP6NotImplemented(w, "P6-03", "创建无头只读外链分享")
}

func (s *Server) handleDeleteConsoleShare(w http.ResponseWriter, _ *http.Request, _ string) {
	writeP6NotImplemented(w, "P6-03", "吊销无头只读外链分享")
}
