package api

import "net/http"

const (
	// PrefOAuthAppPrefix 存储自建 OAuth 应用的非敏元数据键前缀（完整凭据密钥写入 Vault）。
	PrefOAuthAppPrefix = "oauth.app."
	// VaultOAuthAppAADPrefix 为应用内保存的网盘 OAuth 凭据在 Vault 中的域绑定 AAD 前缀（S8-03）。
	VaultOAuthAppAADPrefix = "oauth_app:"
)

// OAuthAppStatusDTO 描述各网盘自建 OAuth 开放平台应用在本地的配置状态（绝不回传明文秘钥）。
type OAuthAppStatusDTO struct {
	Driver       string `json:"driver"`
	DriverTitle  string `json:"driver_title"`
	Configured   bool   `json:"configured"`
	BuiltIn      bool   `json:"built_in"`
	ClientIDMask string `json:"client_id_mask,omitempty"`
	UpdatedAt    int64  `json:"updated_at,omitempty"`
}

// OAuthAppSaveRequest 定义应用内保存/更新自建 OAuth 应用参数的请求体（加密入 Vault）。
type OAuthAppSaveRequest struct {
	Driver       string `json:"driver"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
}

func (s *Server) handleListOAuthApps(w http.ResponseWriter, r *http.Request) {
	writeJSONError(w, http.StatusNotImplemented, "OAuth 应用凭据列表接口（S8-03）尚未实现")
}

func (s *Server) handleSaveOAuthApp(w http.ResponseWriter, r *http.Request) {
	writeJSONError(w, http.StatusNotImplemented, "OAuth 应用凭据保存接口（S8-03）尚未实现")
}

func (s *Server) handleDeleteOAuthApp(w http.ResponseWriter, r *http.Request, drv string) {
	writeJSONError(w, http.StatusNotImplemented, "OAuth 应用凭据删除接口（S8-03）尚未实现")
}
