package api

import (
	"context"
	"encoding/json"
	"time"

	"github.com/lcq3327/rockpan/core/mcp"
)

func (s *Server) registerMCPResources(eng *mcp.Server) {
	eng.RegisterResource(mcp.ResourceDef{
		URI:         "rockpan://drives",
		Name:        "allowed_drives",
		Description: "当前允许 MCP 访问的非加密网盘列表",
		MimeType:    "application/json",
	}, func(ctx context.Context, uri string) ([]mcp.ResourceContent, error) {
		ctx, cancel := mcpTimeoutCtx(ctx, 15*time.Second)
		defer cancel()
		items, err := s.mcpListAllowedDrives(ctx)
		if err != nil {
			return nil, err
		}
		b, err := json.MarshalIndent(map[string]any{"drives": items}, "", "  ")
		if err != nil {
			return nil, err
		}
		return []mcp.ResourceContent{{URI: uri, MimeType: "application/json", Text: string(b)}}, nil
	})

	eng.RegisterResource(mcp.ResourceDef{
		URI:         "rockpan://quotas",
		Name:        "drive_quotas",
		Description: "允许访问的非加密网盘容量配额快照",
		MimeType:    "application/json",
	}, func(ctx context.Context, uri string) ([]mcp.ResourceContent, error) {
		ctx, cancel := mcpTimeoutCtx(ctx, 25*time.Second)
		defer cancel()
		drives, err := s.mcpListAllowedDrives(ctx)
		if err != nil {
			return nil, err
		}
		quotas := make([]map[string]any, 0, len(drives))
		for _, d := range drives {
			did, _ := d["id"].(string)
			binding, _, _, bErr := s.ensureDriveVFSBinding(ctx, did)
			if bErr != nil {
				continue
			}
			q, qErr := s.cfg.VFS.Quota(ctx, binding.Mount.VFSPath)
			if qErr != nil {
				quotas = append(quotas, map[string]any{"drive_id": did, "error": qErr.Error()})
				continue
			}
			free := q.Total - q.Used
			if free < 0 {
				free = 0
			}
			quotas = append(quotas, map[string]any{
				"drive_id": did,
				"name":     d["name"],
				"total":    q.Total,
				"used":     q.Used,
				"free":     free,
			})
		}
		b, err := json.MarshalIndent(map[string]any{"quotas": quotas}, "", "  ")
		if err != nil {
			return nil, err
		}
		return []mcp.ResourceContent{{URI: uri, MimeType: "application/json", Text: string(b)}}, nil
	})

	eng.RegisterResource(mcp.ResourceDef{
		URI:         "rockpan://transfers",
		Name:        "transfers",
		Description: "当前传输任务队列快照（已过滤加密区与白名单外网盘）",
		MimeType:    "application/json",
	}, func(ctx context.Context, uri string) ([]mcp.ResourceContent, error) {
		ctx, cancel := mcpTimeoutCtx(ctx, 10*time.Second)
		defer cancel()
		_, rawResp, err := s.mcpFilteredTransfersPayload(ctx)
		if err != nil {
			return nil, err
		}
		return []mcp.ResourceContent{{URI: uri, MimeType: "application/json", Text: string(rawResp)}}, nil
	})

	eng.RegisterResource(mcp.ResourceDef{
		URI:         "rockpan://op-logs",
		Name:        "op_logs",
		Description: "近期操作审计日志快照（已过滤加密区记录）",
		MimeType:    "application/json",
	}, func(ctx context.Context, uri string) ([]mcp.ResourceContent, error) {
		ctx, cancel := mcpTimeoutCtx(ctx, 10*time.Second)
		defer cancel()
		items, total, err := s.mcpListFilteredOpLogs(ctx, 50, "", "")
		if err != nil {
			return nil, err
		}
		b, err := json.MarshalIndent(map[string]any{"items": items, "total": total}, "", "  ")
		if err != nil {
			return nil, err
		}
		return []mcp.ResourceContent{{URI: uri, MimeType: "application/json", Text: string(b)}}, nil
	})
}
