package api

import "net/http"

// MigrationExportRequest 定义导出主密码加密迁移包（.rpbak）请求参数。
type MigrationExportRequest struct {
	Passphrase string `json:"passphrase"`
}

// MigrationImportSummaryDTO 描述新设备导入 .rpbak 并重封入库后的恢复结果汇总。
type MigrationImportSummaryDTO struct {
	ConflictPolicy    string   `json:"conflict_policy"` // skip | overwrite
	AccountsRestored  int      `json:"accounts_restored"`
	AccountsSkipped   int      `json:"accounts_skipped"`
	MountsRestored    int      `json:"mounts_restored"`
	BackupsRestored   int      `json:"backups_restored"`
	PrefsRestored     int      `json:"prefs_restored"`
	VaultDomainsSealed []string `json:"vault_domains_sealed"`
}

func (s *Server) handleMigrationExport(w http.ResponseWriter, _ *http.Request) {
	writeJSONError(w, http.StatusNotImplemented, ".rpbak 加密迁移导出将在 S7-05 实现")
}

func (s *Server) handleMigrationImport(w http.ResponseWriter, _ *http.Request) {
	writeJSONError(w, http.StatusNotImplemented, ".rpbak 加密迁移导入将在 S7-05 实现")
}
