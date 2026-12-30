package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	stdpath "path"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lcq3327/rockpan/core/mcp"
	"github.com/lcq3327/rockpan/core/store"
)

func strProp(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}

func intProp(desc string) map[string]any {
	return map[string]any{"type": "integer", "description": desc}
}

func boolProp(desc string) map[string]any {
	return map[string]any{"type": "boolean", "description": desc}
}

func strArrProp(desc string) map[string]any {
	return map[string]any{
		"type":        "array",
		"description": desc,
		"items":       map[string]any{"type": "string"},
	}
}

func objSchema(props map[string]any, required ...string) map[string]any {
	s := map[string]any{
		"type":       "object",
		"properties": props,
	}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func decodeMCPArgs[T any](raw json.RawMessage) (T, error) {
	var v T
	if len(bytes.TrimSpace(raw)) == 0 {
		return v, nil
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return v, mcp.NewRPCError(mcp.CodeInvalidParams, "工具参数格式非法: "+err.Error(), nil)
	}
	return v, nil
}

func roAnno() *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{ReadOnlyHint: mcp.BoolPtr(true), DestructiveHint: mcp.BoolPtr(false)}
}

func rwAnno() *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{ReadOnlyHint: mcp.BoolPtr(false), DestructiveHint: mcp.BoolPtr(false)}
}

func delAnno() *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{ReadOnlyHint: mcp.BoolPtr(false), DestructiveHint: mcp.BoolPtr(true)}
}

func (s *Server) registerMCPTools(eng *mcp.Server) {
	// ================= 1. 浏览与检索（read_only） =================
	eng.RegisterTool(mcp.ToolDef{
		Name:        "list_drives",
		Description: "列出当前 MCP 允许访问的非加密网盘实体及容量摘要（已自动剔除整盘 Crypt 加密盘）",
		InputSchema: objSchema(map[string]any{}),
		Annotations: roAnno(),
	}, func(ctx context.Context, _ json.RawMessage) (mcp.ToolResult, error) {
		ctx, cancel := mcpTimeoutCtx(ctx, 15*time.Second)
		defer cancel()
		items, err := s.mcpListAllowedDrives(ctx)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		return mcp.JSONResult(map[string]any{"drives": items})
	})

	eng.RegisterTool(mcp.ToolDef{
		Name:        "get_drive_quota",
		Description: "查询指定网盘的容量配额（已用、剩余、总量）",
		InputSchema: objSchema(map[string]any{"drive_id": strProp("网盘 ID")}, "drive_id"),
		Annotations: roAnno(),
	}, func(ctx context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
		in, err := decodeMCPArgs[struct {
			DriveID string `json:"drive_id"`
		}](raw)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		ctx, cancel := mcpTimeoutCtx(ctx, 15*time.Second)
		defer cancel()
		binding, err := s.mcpCheckDriveAllowed(ctx, in.DriveID)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		q, qErr := s.cfg.VFS.Quota(ctx, binding.Mount.VFSPath)
		if qErr != nil {
			return mcp.ToolError(qErr.Error()), nil
		}
		free := q.Total - q.Used
		if free < 0 {
			free = 0
		}
		driveName := binding.Mount.VolumeName
		if driveName == "" {
			if acc, aErr := s.cfg.Store.GetAccount(ctx, in.DriveID); aErr == nil && acc.Label != "" {
				driveName = acc.Label
			} else {
				driveName = in.DriveID
			}
		}
		return mcp.JSONResult(map[string]any{
			"drive_id": in.DriveID,
			"name":     driveName,
			"total":    q.Total,
			"used":     q.Used,
			"free":     free,
		})
	})

	eng.RegisterTool(mcp.ToolDef{
		Name:        "list_files",
		Description: "列出指定网盘目录内的非加密文件与子目录（路径相对盘根，如 / 或 /Docs）",
		InputSchema: objSchema(map[string]any{
			"drive_id": strProp("网盘 ID"),
			"path":     strProp("盘内相对目录路径，默认 /"),
		}, "drive_id"),
		Annotations: roAnno(),
	}, func(ctx context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
		in, err := decodeMCPArgs[struct {
			DriveID string `json:"drive_id"`
			Path    string `json:"path"`
		}](raw)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		ctx, cancel := mcpTimeoutCtx(ctx, vfsBrowserListTimeout)
		defer cancel()
		binding, fullVFS, err := s.mcpCheckCloudPathAllowed(ctx, in.DriveID, in.Path)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		entries, lErr := s.cfg.VFS.List(ctx, fullVFS)
		if lErr != nil {
			return mcp.ToolError(lErr.Error()), nil
		}
		type itemDTO struct {
			Name    string `json:"name"`
			Path    string `json:"path"`
			IsDir   bool   `json:"is_dir"`
			Size    int64  `json:"size"`
			ModTime int64  `json:"mod_time"`
		}
		out := make([]itemDTO, 0, len(entries))
		for _, ent := range entries {
			if ent.Name == ".rockpan_trash" {
				continue
			}
			childVFS := stdpath.Join(fullVFS, ent.Name)
			if s.mcpIsVFSPathCrypt(ctx, childVFS) {
				continue
			}
			out = append(out, itemDTO{
				Name:    ent.Name,
				Path:    mcpDriveRelPathFromVFS(binding.Mount.VFSPath, childVFS),
				IsDir:   ent.IsDir,
				Size:    ent.Size,
				ModTime: ent.ModTime.Unix(),
			})
		}
		return mcp.JSONResult(map[string]any{
			"drive_id": in.DriveID,
			"path":     mcpDriveRelPathFromVFS(binding.Mount.VFSPath, fullVFS),
			"entries":  out,
		})
	})

	eng.RegisterTool(mcp.ToolDef{
		Name:        "stat_file",
		Description: "查看单个文件或目录的元数据（名称、大小、修改时间、是否目录）",
		InputSchema: objSchema(map[string]any{
			"drive_id": strProp("网盘 ID"),
			"path":     strProp("盘内相对路径"),
		}, "drive_id", "path"),
		Annotations: roAnno(),
	}, func(ctx context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
		in, err := decodeMCPArgs[struct {
			DriveID string `json:"drive_id"`
			Path    string `json:"path"`
		}](raw)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		ctx, cancel := mcpTimeoutCtx(ctx, 15*time.Second)
		defer cancel()
		binding, fullVFS, err := s.mcpCheckCloudPathAllowed(ctx, in.DriveID, in.Path)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		ent, sErr := s.cfg.VFS.Stat(ctx, fullVFS)
		if sErr != nil {
			return mcp.ToolError(sErr.Error()), nil
		}
		return mcp.JSONResult(map[string]any{
			"drive_id": in.DriveID,
			"path":     mcpDriveRelPathFromVFS(binding.Mount.VFSPath, fullVFS),
			"name":     ent.Name,
			"is_dir":   ent.IsDir,
			"size":     ent.Size,
			"mod_time": ent.ModTime.Unix(),
			"hash":     ent.Hash,
		})
	})

	eng.RegisterTool(mcp.ToolDef{
		Name:        "search_files",
		Description: "在允许的非加密网盘范围内检索文件名关键字",
		InputSchema: objSchema(map[string]any{
			"query":    strProp("搜索关键字"),
			"drive_id": strProp("可选：限定网盘 ID"),
			"limit":    intProp("可选：返回上限（默认 50，最大 200）"),
		}, "query"),
		Annotations: roAnno(),
	}, func(ctx context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
		in, err := decodeMCPArgs[struct {
			Query   string `json:"query"`
			DriveID string `json:"drive_id"`
			Limit   int    `json:"limit"`
		}](raw)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		if strings.TrimSpace(in.Query) == "" {
			return mcp.ToolResult{}, mcp.NewRPCError(mcp.CodeInvalidParams, "query 不能为空", nil)
		}
		scope := "all"
		vfsPath := ""
		if strings.TrimSpace(in.DriveID) != "" {
			binding, err := s.mcpCheckDriveAllowed(ctx, in.DriveID)
			if err != nil {
				return mcp.ToolResult{}, err
			}
			scope = "drive"
			vfsPath = binding.Mount.VFSPath
		}
		limit := in.Limit
		if limit <= 0 || limit > 200 {
			limit = 50
		}
		q := url.Values{}
		q.Set("q", in.Query)
		q.Set("scope", scope)
		q.Set("limit", strconv.Itoa(limit))
		if vfsPath != "" {
			q.Set("vfs_path", vfsPath)
		}
		ctx, cancel := mcpTimeoutCtx(ctx, 20*time.Second)
		defer cancel()
		status, rawResp, iErr := s.invokeInternalHandler(ctx, http.MethodGet, "/api/search?"+q.Encode(), nil, s.handleCrossDriveSearch)
		if iErr != nil {
			return mcp.ToolError(iErr.Error()), nil
		}
		if status < 200 || status >= 300 {
			return mcpToolFromHTTPResult(status, rawResp)
		}
		var parsed struct {
			Hits []map[string]any `json:"hits"`
		}
		_ = json.Unmarshal(rawResp, &parsed)
		env := s.mcpEffectiveSettings(ctx)
		filtered := make([]map[string]any, 0, len(parsed.Hits))
		for _, h := range parsed.Hits {
			p, _ := h["vfs_path"].(string)
			did, _ := h["account_id"].(string)
			if did == "" {
				if p != "" {
					if b, _, rErr := s.cfg.VFS.Resolve(p); rErr == nil {
						did = b.Mount.AccountID
					}
				}
			}
			if did != "" && s.mcpIsDriveCrypt(ctx, did) {
				continue
			}
			if env.RestrictDrives && did != "" && !stringSliceContains(env.AllowedDriveIDs, did) {
				continue
			}
			if p != "" && (s.mcpIsVFSPathCrypt(ctx, p) || containsTrashPathSegment(p)) {
				continue
			}
			filtered = append(filtered, h)
		}
		return mcp.JSONResult(map[string]any{"hits": filtered, "count": len(filtered)})
	})

	eng.RegisterTool(mcp.ToolDef{
		Name:        "read_text_file",
		Description: "读取网盘内的纯文本文件内容（单次上限 256 KiB，禁止读取加密文件）",
		InputSchema: objSchema(map[string]any{
			"drive_id":  strProp("网盘 ID"),
			"path":      strProp("盘内相对文件路径"),
			"max_bytes": intProp("可选：读取字节上限，默认且最大 262144"),
		}, "drive_id", "path"),
		Annotations: roAnno(),
	}, func(ctx context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
		in, err := decodeMCPArgs[struct {
			DriveID  string `json:"drive_id"`
			Path     string `json:"path"`
			MaxBytes int    `json:"max_bytes"`
		}](raw)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		ctx, cancel := mcpTimeoutCtx(ctx, 30*time.Second)
		defer cancel()
		binding, fullVFS, err := s.mcpCheckCloudPathAllowed(ctx, in.DriveID, in.Path)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		ent, sErr := s.cfg.VFS.Stat(ctx, fullVFS)
		if sErr != nil {
			return mcp.ToolError(sErr.Error()), nil
		}
		if ent.IsDir {
			return mcp.ToolError("目标是目录，无法按文本文件读取"), nil
		}
		maxB := in.MaxBytes
		if maxB <= 0 || maxB > mcpMaxTextBytes {
			maxB = mcpMaxTextBytes
		}
		if ent.Size > int64(maxB) {
			return mcp.ToolError(fmt.Sprintf("文件大小 %d 字节超过文本读取上限 %d 字节", ent.Size, maxB)), nil
		}
		reader := s.cfg.VFS.NewCachedFileReader(fullVFS, ent)
		defer func() { _ = reader.Close() }()
		size := reader.EnsureSize(ctx)
		if size > int64(maxB) {
			return mcp.ToolError(fmt.Sprintf("文件大小 %d 字节超过文本读取上限 %d 字节", size, maxB)), nil
		}
		buf := make([]byte, size)
		var off int64
		for off < size {
			n, rErr := reader.ReadAt(ctx, buf[off:], off)
			off += int64(n)
			if errors.Is(rErr, io.EOF) {
				break
			}
			if rErr != nil {
				return mcp.ToolError("读取文本文件失败: " + rErr.Error()), nil
			}
		}
		buf = buf[:off]
		if !utf8.Valid(buf) || bytes.IndexByte(buf, 0) >= 0 {
			return mcp.ToolError("目标文件疑似二进制内容，仅支持 UTF-8 纯文本读取"), nil
		}
		return mcp.JSONResult(map[string]any{
			"drive_id": in.DriveID,
			"path":     mcpDriveRelPathFromVFS(binding.Mount.VFSPath, fullVFS),
			"size":     len(buf),
			"content":  string(buf),
		})
	})

	eng.RegisterTool(mcp.ToolDef{
		Name:        "list_transfers",
		Description: "查询当前传输任务队列与速率汇总（已过滤加密区与白名单外网盘）",
		InputSchema: objSchema(map[string]any{}),
		Annotations: roAnno(),
	}, func(ctx context.Context, _ json.RawMessage) (mcp.ToolResult, error) {
		ctx, cancel := mcpTimeoutCtx(ctx, 10*time.Second)
		defer cancel()
		status, rawResp, err := s.mcpFilteredTransfersPayload(ctx)
		if err != nil {
			return mcp.ToolError(err.Error()), nil
		}
		return mcpToolFromHTTPResult(status, rawResp)
	})

	eng.RegisterTool(mcp.ToolDef{
		Name:        "list_local_allowed_dirs",
		Description: "返回当前 MCP 允许读写的本地目录白名单（为空表示禁止访问本机磁盘）",
		InputSchema: objSchema(map[string]any{}),
		Annotations: roAnno(),
	}, func(ctx context.Context, _ json.RawMessage) (mcp.ToolResult, error) {
		env := s.mcpEffectiveSettings(ctx)
		return mcp.JSONResult(map[string]any{"allowed_local_dirs": env.AllowedLocalDirs})
	})

	// ================= 2. 整理与传输（read_write） =================
	eng.RegisterTool(mcp.ToolDef{
		Name:        "mkdir",
		Description: "在网盘指定路径创建新文件夹（需要 read_write 及以上权限）",
		InputSchema: objSchema(map[string]any{
			"drive_id": strProp("网盘 ID"),
			"path":     strProp("新建文件夹的盘内相对路径"),
		}, "drive_id", "path"),
		Annotations: rwAnno(),
	}, func(ctx context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
		if err := s.mcpRequireMode(ctx, mcpModeReadWrite, "mkdir"); err != nil {
			return mcp.ToolResult{}, err
		}
		in, err := decodeMCPArgs[struct {
			DriveID string `json:"drive_id"`
			Path    string `json:"path"`
		}](raw)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		ctx, cancel := mcpTimeoutCtx(ctx, 20*time.Second)
		defer cancel()
		binding, fullVFS, err := s.mcpCheckCloudPathAllowed(ctx, in.DriveID, in.Path)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		if fullVFS == binding.Mount.VFSPath {
			return mcp.ToolResult{}, mcp.NewRPCError(mcp.CodeInvalidParams, "不能创建挂载根目录本身", nil)
		}
		mErr := s.cfg.VFS.MakeDir(ctx, fullVFS)
		s.mcpRecordOp(ctx, "mkdir", "", fullVFS, mErr)
		if mErr != nil {
			return mcp.ToolError(mErr.Error()), nil
		}
		return mcp.JSONResult(map[string]any{"ok": true, "drive_id": in.DriveID, "path": mcpDriveRelPathFromVFS(binding.Mount.VFSPath, fullVFS)})
	})

	eng.RegisterTool(mcp.ToolDef{
		Name:        "create_text_file",
		Description: "在网盘内新建或覆盖写入 UTF-8 文本文件（上限 256 KiB，需要 read_write 及以上权限）",
		InputSchema: objSchema(map[string]any{
			"drive_id":  strProp("网盘 ID"),
			"path":      strProp("盘内相对文件路径"),
			"content":   strProp("UTF-8 文本内容"),
			"overwrite": boolProp("是否覆盖已存在文件，默认 false"),
		}, "drive_id", "path", "content"),
		Annotations: rwAnno(),
	}, func(ctx context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
		if err := s.mcpRequireMode(ctx, mcpModeReadWrite, "create_text_file"); err != nil {
			return mcp.ToolResult{}, err
		}
		in, err := decodeMCPArgs[struct {
			DriveID   string `json:"drive_id"`
			Path      string `json:"path"`
			Content   string `json:"content"`
			Overwrite bool   `json:"overwrite"`
		}](raw)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		if len(in.Content) > mcpMaxTextBytes {
			return mcp.ToolResult{}, mcp.NewRPCError(mcp.CodeInvalidParams, fmt.Sprintf("文本大小超过上限 %d 字节", mcpMaxTextBytes), nil)
		}
		ctx, cancel := mcpTimeoutCtx(ctx, 30*time.Second)
		defer cancel()
		binding, fullVFS, err := s.mcpCheckCloudPathAllowed(ctx, in.DriveID, in.Path)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		if !in.Overwrite {
			if _, stErr := s.cfg.VFS.Stat(ctx, fullVFS); stErr == nil {
				return mcp.ToolError("目标文件已存在，如需覆盖请显式设置 overwrite=true"), nil
			}
		}
		pErr := s.cfg.VFS.PutStream(ctx, fullVFS, strings.NewReader(in.Content), int64(len(in.Content)), time.Now(), in.Overwrite)
		s.mcpRecordOp(ctx, "create_text_file", "", fullVFS, pErr)
		if pErr != nil {
			return mcp.ToolError(pErr.Error()), nil
		}
		return mcp.JSONResult(map[string]any{"ok": true, "drive_id": in.DriveID, "path": mcpDriveRelPathFromVFS(binding.Mount.VFSPath, fullVFS), "bytes": len(in.Content)})
	})

	eng.RegisterTool(mcp.ToolDef{
		Name:        "rename_item",
		Description: "重命名网盘内的文件或目录（需要 read_write 及以上权限）",
		InputSchema: objSchema(map[string]any{
			"drive_id": strProp("网盘 ID"),
			"path":     strProp("原盘内相对路径"),
			"new_name": strProp("新名称（不含路径分隔符）"),
		}, "drive_id", "path", "new_name"),
		Annotations: rwAnno(),
	}, func(ctx context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
		if err := s.mcpRequireMode(ctx, mcpModeReadWrite, "rename_item"); err != nil {
			return mcp.ToolResult{}, err
		}
		in, err := decodeMCPArgs[struct {
			DriveID string `json:"drive_id"`
			Path    string `json:"path"`
			NewName string `json:"new_name"`
		}](raw)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		ctx, cancel := mcpTimeoutCtx(ctx, 20*time.Second)
		defer cancel()
		_, fullVFS, err := s.mcpCheckCloudPathAllowed(ctx, in.DriveID, in.Path)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		status, rawResp, iErr := s.invokeInternalHandler(ctx, http.MethodPost, "/api/vfs/rename", map[string]any{
			"path":     fullVFS,
			"new_name": in.NewName,
			"batch_id": "mcp-rename",
		}, s.handleVFSRename)
		if iErr != nil {
			return mcp.ToolError(iErr.Error()), nil
		}
		if status < 200 || status >= 300 {
			s.mcpRecordOp(ctx, "rename", fullVFS, in.NewName, errors.New(string(rawResp)))
		}
		return mcpToolFromHTTPResult(status, rawResp)
	})

	eng.RegisterTool(mcp.ToolDef{
		Name:        "move_item",
		Description: "移动文件或目录至目标目录（需要 read_write 及以上权限；跨盘移动受删除门控约束）",
		InputSchema: objSchema(map[string]any{
			"src_drive_id": strProp("源网盘 ID"),
			"src_path":     strProp("源盘内相对路径"),
			"dst_drive_id": strProp("目标网盘 ID"),
			"dst_dir":      strProp("目标盘内目录路径"),
			"on_conflict":  strProp("冲突策略：skip / rename / overwrite，默认 rename"),
		}, "src_drive_id", "src_path", "dst_drive_id", "dst_dir"),
		Annotations: rwAnno(),
	}, func(ctx context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
		if err := s.mcpRequireMode(ctx, mcpModeReadWrite, "move_item"); err != nil {
			return mcp.ToolResult{}, err
		}
		in, err := decodeMCPArgs[struct {
			SrcDriveID string `json:"src_drive_id"`
			SrcPath    string `json:"src_path"`
			DstDriveID string `json:"dst_drive_id"`
			DstDir     string `json:"dst_dir"`
			OnConflict string `json:"on_conflict"`
		}](raw)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		ctx, cancel := mcpTimeoutCtx(ctx, 30*time.Second)
		defer cancel()
		_, srcVFS, err := s.mcpCheckCloudPathAllowed(ctx, in.SrcDriveID, in.SrcPath)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		_, dstVFS, err := s.mcpCheckCloudPathAllowed(ctx, in.DstDriveID, in.DstDir)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		onConflict := strings.TrimSpace(in.OnConflict)
		if onConflict == "" {
			onConflict = "rename"
		}
		status, rawResp, iErr := s.invokeInternalHandler(ctx, http.MethodPost, "/api/vfs/move", map[string]any{
			"src_path":    srcVFS,
			"dst_dir":     dstVFS,
			"on_conflict": onConflict,
			"batch_id":    "mcp-move",
		}, s.handleVFSMove)
		if iErr != nil {
			return mcp.ToolError(iErr.Error()), nil
		}
		return mcpToolFromHTTPResult(status, rawResp)
	})

	eng.RegisterTool(mcp.ToolDef{
		Name:        "copy_item",
		Description: "复制文件或目录至目标目录（需要 read_write 及以上权限）",
		InputSchema: objSchema(map[string]any{
			"src_drive_id": strProp("源网盘 ID"),
			"src_path":     strProp("源盘内相对路径"),
			"dst_drive_id": strProp("目标网盘 ID"),
			"dst_dir":      strProp("目标盘内目录路径"),
			"on_conflict":  strProp("冲突策略：skip / rename / overwrite，默认 rename"),
		}, "src_drive_id", "src_path", "dst_drive_id", "dst_dir"),
		Annotations: rwAnno(),
	}, func(ctx context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
		if err := s.mcpRequireMode(ctx, mcpModeReadWrite, "copy_item"); err != nil {
			return mcp.ToolResult{}, err
		}
		in, err := decodeMCPArgs[struct {
			SrcDriveID string `json:"src_drive_id"`
			SrcPath    string `json:"src_path"`
			DstDriveID string `json:"dst_drive_id"`
			DstDir     string `json:"dst_dir"`
			OnConflict string `json:"on_conflict"`
		}](raw)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		ctx, cancel := mcpTimeoutCtx(ctx, 45*time.Second)
		defer cancel()
		_, srcVFS, err := s.mcpCheckCloudPathAllowed(ctx, in.SrcDriveID, in.SrcPath)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		_, dstVFS, err := s.mcpCheckCloudPathAllowed(ctx, in.DstDriveID, in.DstDir)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		onConflict := strings.TrimSpace(in.OnConflict)
		if onConflict == "" {
			onConflict = "rename"
		}
		status, rawResp, iErr := s.invokeInternalHandler(ctx, http.MethodPost, "/api/vfs/copy", map[string]any{
			"src_path":    srcVFS,
			"dst_dir":     dstVFS,
			"on_conflict": onConflict,
			"batch_id":    "mcp-copy",
		}, s.handleVFSCopy)
		if iErr != nil {
			return mcp.ToolError(iErr.Error()), nil
		}
		return mcpToolFromHTTPResult(status, rawResp)
	})

	eng.RegisterTool(mcp.ToolDef{
		Name:        "create_upload",
		Description: "将本机白名单目录内的文件入队上传至指定网盘（需要 read_write 及以上权限）",
		InputSchema: objSchema(map[string]any{
			"drive_id":   strProp("目标网盘 ID"),
			"local_path": strProp("本地文件路径（必须位于 allowed_local_dirs 内）"),
			"path":       strProp("目标盘内相对文件路径"),
		}, "drive_id", "local_path", "path"),
		Annotations: rwAnno(),
	}, func(ctx context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
		if err := s.mcpRequireMode(ctx, mcpModeReadWrite, "create_upload"); err != nil {
			return mcp.ToolResult{}, err
		}
		in, err := decodeMCPArgs[struct {
			DriveID   string `json:"drive_id"`
			LocalPath string `json:"local_path"`
			Path      string `json:"path"`
		}](raw)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		ctx, cancel := mcpTimeoutCtx(ctx, 30*time.Second)
		defer cancel()
		localCanon, err := s.mcpCheckLocalPathAllowed(ctx, in.LocalPath)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		_, fullVFS, err := s.mcpCheckCloudPathAllowed(ctx, in.DriveID, in.Path)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		status, rawResp, iErr := s.invokeInternalHandler(ctx, http.MethodPost, "/api/xfer/tasks", map[string]any{
			"account_id": in.DriveID,
			"direction":  "upload",
			"local_path": localCanon,
			"vfs_path":   fullVFS,
		}, s.handleCreateXferTask)
		if iErr != nil {
			return mcp.ToolError(iErr.Error()), nil
		}
		if status >= 200 && status < 300 {
			s.mcpRecordOp(ctx, "upload", localCanon, fullVFS, nil)
		}
		return mcpToolFromHTTPResult(status, rawResp)
	})

	eng.RegisterTool(mcp.ToolDef{
		Name:        "create_download",
		Description: "将网盘文件入队下载至本机白名单目录（需要 read_write 及以上权限）",
		InputSchema: objSchema(map[string]any{
			"drive_id":   strProp("源网盘 ID"),
			"path":       strProp("源盘内相对文件路径"),
			"local_path": strProp("本地目标文件路径（必须位于 allowed_local_dirs 内）"),
		}, "drive_id", "path", "local_path"),
		Annotations: rwAnno(),
	}, func(ctx context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
		if err := s.mcpRequireMode(ctx, mcpModeReadWrite, "create_download"); err != nil {
			return mcp.ToolResult{}, err
		}
		in, err := decodeMCPArgs[struct {
			DriveID   string `json:"drive_id"`
			Path      string `json:"path"`
			LocalPath string `json:"local_path"`
		}](raw)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		ctx, cancel := mcpTimeoutCtx(ctx, 30*time.Second)
		defer cancel()
		localCanon, err := s.mcpCheckLocalPathAllowed(ctx, in.LocalPath)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		_, fullVFS, err := s.mcpCheckCloudPathAllowed(ctx, in.DriveID, in.Path)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		status, rawResp, iErr := s.invokeInternalHandler(ctx, http.MethodPost, "/api/xfer/tasks", map[string]any{
			"account_id": in.DriveID,
			"direction":  "download",
			"local_path": localCanon,
			"vfs_path":   fullVFS,
		}, s.handleCreateXferTask)
		if iErr != nil {
			return mcp.ToolError(iErr.Error()), nil
		}
		if status >= 200 && status < 300 {
			s.mcpRecordOp(ctx, "download", fullVFS, localCanon, nil)
		}
		return mcpToolFromHTTPResult(status, rawResp)
	})

	eng.RegisterTool(mcp.ToolDef{
		Name:        "create_cloud_transfer",
		Description: "发起跨盘云端复制/移动传输任务（move 模式需 full 权限与全局删除保护开关）",
		InputSchema: objSchema(map[string]any{
			"src_drive_id": strProp("源网盘 ID"),
			"src_paths":    strArrProp("源盘内相对路径列表"),
			"dst_drive_id": strProp("目标网盘 ID"),
			"dst_dir":      strProp("目标盘内目录路径"),
			"mode":         strProp("copy 或 move，默认 copy"),
			"on_conflict":  strProp("skip / rename / overwrite"),
		}, "src_drive_id", "src_paths", "dst_drive_id", "dst_dir"),
		Annotations: rwAnno(),
	}, func(ctx context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
		if err := s.mcpRequireMode(ctx, mcpModeReadWrite, "create_cloud_transfer"); err != nil {
			return mcp.ToolResult{}, err
		}
		in, err := decodeMCPArgs[struct {
			SrcDriveID string   `json:"src_drive_id"`
			SrcPaths   []string `json:"src_paths"`
			DstDriveID string   `json:"dst_drive_id"`
			DstDir     string   `json:"dst_dir"`
			Mode       string   `json:"mode"`
			OnConflict string   `json:"on_conflict"`
		}](raw)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		mode := strings.ToLower(strings.TrimSpace(in.Mode))
		if mode == "" {
			mode = "copy"
		}
		if mode == "move" {
			if err := s.mcpRequireMode(ctx, mcpModeFull, "create_cloud_transfer(move)"); err != nil {
				return mcp.ToolResult{}, err
			}
			if err := s.mcpRequireDeleteGate(ctx, "create_cloud_transfer(move)"); err != nil {
				return mcp.ToolResult{}, err
			}
		}
		ctx, cancel := mcpTimeoutCtx(ctx, 30*time.Second)
		defer cancel()
		srcVFS := make([]string, 0, len(in.SrcPaths))
		for _, p := range in.SrcPaths {
			_, full, err := s.mcpCheckCloudPathAllowed(ctx, in.SrcDriveID, p)
			if err != nil {
				return mcp.ToolResult{}, err
			}
			srcVFS = append(srcVFS, full)
		}
		_, dstVFS, err := s.mcpCheckCloudPathAllowed(ctx, in.DstDriveID, in.DstDir)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		status, rawResp, iErr := s.invokeInternalHandler(ctx, http.MethodPost, "/api/xfer/cloud-batch", map[string]any{
			"mode":        mode,
			"src_paths":   srcVFS,
			"dst_dir":     dstVFS,
			"on_conflict": in.OnConflict,
		}, s.handleCreateCloudXferBatch)
		if iErr != nil {
			return mcp.ToolError(iErr.Error()), nil
		}
		if status >= 200 && status < 300 {
			s.mcpRecordOp(ctx, "cloud_"+mode, strings.Join(srcVFS, ","), dstVFS, nil)
		}
		return mcpToolFromHTTPResult(status, rawResp)
	})

	eng.RegisterTool(mcp.ToolDef{
		Name:        "pause_transfer",
		Description: "暂停指定传输任务",
		InputSchema: objSchema(map[string]any{"task_id": strProp("任务 ID")}, "task_id"),
		Annotations: rwAnno(),
	}, func(ctx context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
		if err := s.mcpRequireMode(ctx, mcpModeReadWrite, "pause_transfer"); err != nil {
			return mcp.ToolResult{}, err
		}
		in, err := decodeMCPArgs[struct {
			TaskID string `json:"task_id"`
		}](raw)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		status, rawResp, iErr := s.invokeInternalHandler(ctx, http.MethodPost, "/api/xfer/tasks/"+in.TaskID+"/pause", nil, func(w http.ResponseWriter, r *http.Request) {
			s.handlePauseXferTask(w, r, in.TaskID)
		})
		if iErr != nil {
			return mcp.ToolError(iErr.Error()), nil
		}
		return mcpToolFromHTTPResult(status, rawResp)
	})

	eng.RegisterTool(mcp.ToolDef{
		Name:        "resume_transfer",
		Description: "恢复指定已暂停传输任务",
		InputSchema: objSchema(map[string]any{"task_id": strProp("任务 ID")}, "task_id"),
		Annotations: rwAnno(),
	}, func(ctx context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
		if err := s.mcpRequireMode(ctx, mcpModeReadWrite, "resume_transfer"); err != nil {
			return mcp.ToolResult{}, err
		}
		in, err := decodeMCPArgs[struct {
			TaskID string `json:"task_id"`
		}](raw)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		status, rawResp, iErr := s.invokeInternalHandler(ctx, http.MethodPost, "/api/xfer/tasks/"+in.TaskID+"/resume", nil, func(w http.ResponseWriter, r *http.Request) {
			s.handleResumeXferTask(w, r, in.TaskID)
		})
		if iErr != nil {
			return mcp.ToolError(iErr.Error()), nil
		}
		return mcpToolFromHTTPResult(status, rawResp)
	})

	eng.RegisterTool(mcp.ToolDef{
		Name:        "delete_transfer",
		Description: "取消并移除传输队列中的任务记录（不删除云端或本地已存在文件）",
		InputSchema: objSchema(map[string]any{"task_id": strProp("任务 ID")}, "task_id"),
		Annotations: rwAnno(),
	}, func(ctx context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
		if err := s.mcpRequireMode(ctx, mcpModeReadWrite, "delete_transfer"); err != nil {
			return mcp.ToolResult{}, err
		}
		in, err := decodeMCPArgs[struct {
			TaskID string `json:"task_id"`
		}](raw)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		status, rawResp, iErr := s.invokeInternalHandler(ctx, http.MethodDelete, "/api/xfer/tasks/"+in.TaskID, nil, func(w http.ResponseWriter, r *http.Request) {
			s.handleDeleteXferTask(w, r, in.TaskID)
		})
		if iErr != nil {
			return mcp.ToolError(iErr.Error()), nil
		}
		return mcpToolFromHTTPResult(status, rawResp)
	})

	// ================= 3. 高级生产力工具 =================
	eng.RegisterTool(mcp.ToolDef{
		Name:        "batch_rename_preview",
		Description: "预览批量重命名方案（不修改云端文件）",
		InputSchema: objSchema(map[string]any{
			"drive_id": strProp("网盘 ID"),
			"paths":    strArrProp("盘内相对路径列表"),
			"rules":    map[string]any{"type": "array", "description": "重命名规则数组（透传 RockPan BatchRenameRule）"},
		}, "drive_id", "paths", "rules"),
		Annotations: roAnno(),
	}, func(ctx context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
		in, err := decodeMCPArgs[struct {
			DriveID string          `json:"drive_id"`
			Paths   []string        `json:"paths"`
			Rules   json.RawMessage `json:"rules"`
		}](raw)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		ctx, cancel := mcpTimeoutCtx(ctx, 25*time.Second)
		defer cancel()
		for _, p := range in.Paths {
			if _, _, err := s.mcpCheckCloudPathAllowed(ctx, in.DriveID, p); err != nil {
				return mcp.ToolResult{}, err
			}
		}
		status, rawResp, iErr := s.invokeInternalHandler(ctx, http.MethodPost, "/api/drives/"+in.DriveID+"/batch-rename/preview", map[string]any{
			"paths": in.Paths,
			"rules": in.Rules,
		}, func(w http.ResponseWriter, r *http.Request) {
			s.handleBatchRenamePreview(w, r, in.DriveID)
		})
		if iErr != nil {
			return mcp.ToolError(iErr.Error()), nil
		}
		return mcpToolFromHTTPResult(status, rawResp)
	})

	eng.RegisterTool(mcp.ToolDef{
		Name:        "batch_rename_execute",
		Description: "执行批量重命名并返回 batch_id 供回滚（需要 read_write 及以上权限）",
		InputSchema: objSchema(map[string]any{
			"drive_id": strProp("网盘 ID"),
			"paths":    strArrProp("盘内相对路径列表"),
			"rules":    map[string]any{"type": "array", "description": "重命名规则数组"},
		}, "drive_id", "paths", "rules"),
		Annotations: rwAnno(),
	}, func(ctx context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
		if err := s.mcpRequireMode(ctx, mcpModeReadWrite, "batch_rename_execute"); err != nil {
			return mcp.ToolResult{}, err
		}
		in, err := decodeMCPArgs[struct {
			DriveID string          `json:"drive_id"`
			Paths   []string        `json:"paths"`
			Rules   json.RawMessage `json:"rules"`
		}](raw)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		ctx, cancel := mcpTimeoutCtx(ctx, 45*time.Second)
		defer cancel()
		for _, p := range in.Paths {
			if _, _, err := s.mcpCheckCloudPathAllowed(ctx, in.DriveID, p); err != nil {
				return mcp.ToolResult{}, err
			}
		}
		status, rawResp, iErr := s.invokeInternalHandler(ctx, http.MethodPost, "/api/drives/"+in.DriveID+"/batch-rename/execute", map[string]any{
			"paths": in.Paths,
			"rules": in.Rules,
		}, func(w http.ResponseWriter, r *http.Request) {
			s.handleBatchRenameExecute(w, r, in.DriveID)
		})
		if iErr != nil {
			return mcp.ToolError(iErr.Error()), nil
		}
		if status >= 200 && status < 300 {
			s.mcpRecordOp(ctx, "batch_rename", in.DriveID, strings.Join(in.Paths, ","), nil)
		}
		return mcpToolFromHTTPResult(status, rawResp)
	})

	eng.RegisterTool(mcp.ToolDef{
		Name:        "batch_rename_rollback",
		Description: "按 batch_id 回滚上一次批量重命名（需要 read_write 及以上权限）",
		InputSchema: objSchema(map[string]any{
			"drive_id": strProp("网盘 ID"),
			"batch_id": strProp("batch_rename_execute 返回的 batch_id"),
		}, "drive_id", "batch_id"),
		Annotations: rwAnno(),
	}, func(ctx context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
		if err := s.mcpRequireMode(ctx, mcpModeReadWrite, "batch_rename_rollback"); err != nil {
			return mcp.ToolResult{}, err
		}
		in, err := decodeMCPArgs[struct {
			DriveID string `json:"drive_id"`
			BatchID string `json:"batch_id"`
		}](raw)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		ctx, cancel := mcpTimeoutCtx(ctx, 45*time.Second)
		defer cancel()
		if _, err := s.mcpCheckDriveAllowed(ctx, in.DriveID); err != nil {
			return mcp.ToolResult{}, err
		}
		status, rawResp, iErr := s.invokeInternalHandler(ctx, http.MethodPost, "/api/drives/"+in.DriveID+"/batch-rename/rollback", map[string]any{
			"batch_id": in.BatchID,
		}, func(w http.ResponseWriter, r *http.Request) {
			s.handleBatchRenameRollback(w, r, in.DriveID)
		})
		if iErr != nil {
			return mcp.ToolError(iErr.Error()), nil
		}
		if status >= 200 && status < 300 {
			s.mcpRecordOp(ctx, "batch_rename_rollback", in.DriveID, in.BatchID, nil)
		}
		return mcpToolFromHTTPResult(status, rawResp)
	})

	eng.RegisterTool(mcp.ToolDef{
		Name:        "diff_folders",
		Description: "对比两个目录的文件差异（支持 cloud/local，local 端强制受 allowed_local_dirs 白名单约束）",
		InputSchema: objSchema(map[string]any{
			"left_kind":    strProp("cloud 或 local"),
			"left_path":    strProp("左侧路径（cloud 为 /挂载名/路径，或传 left_drive_id + 相对路径）"),
			"left_drive_id": strProp("可选：左侧网盘 ID"),
			"right_kind":   strProp("cloud 或 local"),
			"right_path":   strProp("右侧路径"),
			"right_drive_id": strProp("可选：右侧网盘 ID"),
			"max_depth":    intProp("可选：递归深度"),
		}, "left_kind", "left_path", "right_kind", "right_path"),
		Annotations: roAnno(),
	}, func(ctx context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
		in, err := decodeMCPArgs[struct {
			LeftKind     string `json:"left_kind"`
			LeftPath     string `json:"left_path"`
			LeftDriveID  string `json:"left_drive_id"`
			RightKind    string `json:"right_kind"`
			RightPath    string `json:"right_path"`
			RightDriveID string `json:"right_drive_id"`
			MaxDepth     int    `json:"max_depth"`
		}](raw)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		ctx, cancel := mcpTimeoutCtx(ctx, 45*time.Second)
		defer cancel()
		resolveSide := func(kind, driveID, p string) (string, error) {
			switch strings.ToLower(strings.TrimSpace(kind)) {
			case "local":
				return s.mcpCheckLocalPathAllowed(ctx, p)
			case "cloud":
				if strings.TrimSpace(driveID) != "" {
					_, full, err := s.mcpCheckCloudPathAllowed(ctx, driveID, p)
					return full, err
				}
				_, full, err := s.mcpCheckVFSPathAllowed(ctx, p)
				return full, err
			default:
				return "", mcp.NewRPCError(mcp.CodeInvalidParams, "kind 仅支持 cloud 或 local", nil)
			}
		}
		lp, err := resolveSide(in.LeftKind, in.LeftDriveID, in.LeftPath)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		rp, err := resolveSide(in.RightKind, in.RightDriveID, in.RightPath)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		status, rawResp, iErr := s.invokeInternalHandler(ctx, http.MethodPost, "/api/vfs/diff", map[string]any{
			"left_kind":  in.LeftKind,
			"left_path":  lp,
			"right_kind": in.RightKind,
			"right_path": rp,
			"max_depth":  in.MaxDepth,
		}, s.handleVFSDiff)
		if iErr != nil {
			return mcp.ToolError(iErr.Error()), nil
		}
		return mcpToolFromHTTPResult(status, rawResp)
	})

	eng.RegisterTool(mcp.ToolDef{
		Name:        "dedupe_scan_start",
		Description: "启动非加密网盘重复文件扫描任务（强制 exclude_encrypted）",
		InputSchema: objSchema(map[string]any{
			"drive_ids": strArrProp("可选：限定扫描的网盘 ID 列表"),
		}),
		Annotations: roAnno(),
	}, func(ctx context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
		in, err := decodeMCPArgs[struct {
			DriveIDs []string `json:"drive_ids"`
		}](raw)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		ctx, cancel := mcpTimeoutCtx(ctx, 20*time.Second)
		defer cancel()
		ids, err := s.mcpResolveScanDriveIDs(ctx, in.DriveIDs)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		status, rawResp, iErr := s.invokeInternalHandler(ctx, http.MethodPost, "/api/dedupe/scans", map[string]any{
			"drive_ids":         ids,
			"include_encrypted": false,
		}, s.handleStartDedupeScan)
		if iErr != nil {
			return mcp.ToolError(iErr.Error()), nil
		}
		return mcpToolFromHTTPResult(status, rawResp)
	})

	eng.RegisterTool(mcp.ToolDef{
		Name:        "dedupe_scan_status",
		Description: "查询重复文件扫描进度与结果（不传 scan_id 时返回最新任务）",
		InputSchema: objSchema(map[string]any{"scan_id": strProp("可选：扫描任务 ID")}),
		Annotations: roAnno(),
	}, func(ctx context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
		in, err := decodeMCPArgs[struct {
			ScanID string `json:"scan_id"`
		}](raw)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		ctx, cancel := mcpTimeoutCtx(ctx, 10*time.Second)
		defer cancel()
		id := strings.TrimSpace(in.ScanID)
		var status int
		var rawResp []byte
		var iErr error
		if id == "" || id == "latest" {
			status, rawResp, iErr = s.invokeInternalHandler(ctx, http.MethodGet, "/api/dedupe/scans/latest", nil, s.handleGetLatestDedupeScan)
		} else {
			status, rawResp, iErr = s.invokeInternalHandler(ctx, http.MethodGet, "/api/dedupe/scans/"+id, nil, func(w http.ResponseWriter, r *http.Request) {
				s.handleGetDedupeScan(w, r, id)
			})
		}
		if iErr != nil {
			return mcp.ToolError(iErr.Error()), nil
		}
		if status >= 200 && status < 300 {
			rawResp = s.mcpFilterDedupeScanJSON(ctx, rawResp)
		}
		return mcpToolFromHTTPResult(status, rawResp)
	})

	eng.RegisterTool(mcp.ToolDef{
		Name:        "dedupe_clean",
		Description: "批量清理指定重复文件副本（高危：需 full 权限 + 全局删除开关开启 + confirm=true + confirm_text='DELETE'）",
		InputSchema: objSchema(map[string]any{
			"scan_id":      strProp("扫描任务 ID"),
			"items":        map[string]any{"type": "array", "description": "待清理条目数组，每项含 drive_id 与 path"},
			"confirm":      boolProp("必须为 true"),
			"confirm_text": strProp("必须为 DELETE"),
		}, "items", "confirm", "confirm_text"),
		Annotations: delAnno(),
	}, func(ctx context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
		if err := s.mcpRequireMode(ctx, mcpModeFull, "dedupe_clean"); err != nil {
			return mcp.ToolResult{}, err
		}
		if err := s.mcpRequireDeleteGate(ctx, "dedupe_clean"); err != nil {
			return mcp.ToolResult{}, err
		}
		in, err := decodeMCPArgs[struct {
			ScanID      string `json:"scan_id"`
			Items       []struct {
				DriveID string `json:"drive_id"`
				Path    string `json:"path"`
			} `json:"items"`
			Confirm     bool   `json:"confirm"`
			ConfirmText string `json:"confirm_text"`
		}](raw)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		if !in.Confirm || !strings.EqualFold(strings.TrimSpace(in.ConfirmText), "DELETE") {
			return mcp.ToolResult{}, mcp.NewRPCError(mcp.CodeInvalidParams, "dedupe_clean 必须同时传入 confirm=true 且 confirm_text='DELETE'", nil)
		}
		ctx, cancel := mcpTimeoutCtx(ctx, 2*time.Minute)
		defer cancel()
		for _, it := range in.Items {
			if _, _, err := s.mcpCheckCloudPathAllowed(ctx, it.DriveID, it.Path); err != nil {
				return mcp.ToolResult{}, err
			}
		}
		status, rawResp, iErr := s.invokeInternalHandler(ctx, http.MethodPost, "/api/dedupe/clean", map[string]any{
			"scan_id":       in.ScanID,
			"items":         in.Items,
			"confirm_count": len(in.Items),
			"confirm_text":  in.ConfirmText,
		}, s.handleDedupeClean)
		if iErr != nil {
			return mcp.ToolError(iErr.Error()), nil
		}
		if status >= 200 && status < 300 {
			s.mcpRecordOp(ctx, "dedupe_clean", fmt.Sprintf("count=%d", len(in.Items)), in.ScanID, nil)
		}
		return mcpToolFromHTTPResult(status, rawResp)
	})

	eng.RegisterTool(mcp.ToolDef{
		Name:        "empty_dirs_scan_start",
		Description: "启动非加密网盘空目录扫描任务",
		InputSchema: objSchema(map[string]any{
			"drive_ids": strArrProp("可选：限定扫描的网盘 ID 列表"),
			"max_depth": intProp("可选：最大扫描深度"),
		}),
		Annotations: roAnno(),
	}, func(ctx context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
		in, err := decodeMCPArgs[struct {
			DriveIDs []string `json:"drive_ids"`
			MaxDepth int      `json:"max_depth"`
		}](raw)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		ctx, cancel := mcpTimeoutCtx(ctx, 20*time.Second)
		defer cancel()
		ids, err := s.mcpResolveScanDriveIDs(ctx, in.DriveIDs)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		status, rawResp, iErr := s.invokeInternalHandler(ctx, http.MethodPost, "/api/storage/empty-dirs/scans", map[string]any{
			"drive_ids": ids,
			"max_depth": in.MaxDepth,
		}, s.handleStartEmptyDirScan)
		if iErr != nil {
			return mcp.ToolError(iErr.Error()), nil
		}
		return mcpToolFromHTTPResult(status, rawResp)
	})

	eng.RegisterTool(mcp.ToolDef{
		Name:        "empty_dirs_scan_status",
		Description: "查询空目录扫描进度与结果（不传 scan_id 时返回最新任务）",
		InputSchema: objSchema(map[string]any{"scan_id": strProp("可选：扫描任务 ID")}),
		Annotations: roAnno(),
	}, func(ctx context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
		in, err := decodeMCPArgs[struct {
			ScanID string `json:"scan_id"`
		}](raw)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		ctx, cancel := mcpTimeoutCtx(ctx, 10*time.Second)
		defer cancel()
		id := strings.TrimSpace(in.ScanID)
		var status int
		var rawResp []byte
		var iErr error
		if id == "" || id == "latest" {
			status, rawResp, iErr = s.invokeInternalHandler(ctx, http.MethodGet, "/api/storage/empty-dirs/scans/latest", nil, s.handleGetLatestEmptyDirScan)
		} else {
			status, rawResp, iErr = s.invokeInternalHandler(ctx, http.MethodGet, "/api/storage/empty-dirs/scans/"+id, nil, func(w http.ResponseWriter, r *http.Request) {
				s.handleGetEmptyDirScan(w, r, id)
			})
		}
		if iErr != nil {
			return mcp.ToolError(iErr.Error()), nil
		}
		if status >= 200 && status < 300 {
			rawResp = s.mcpFilterEmptyDirScanJSON(ctx, rawResp)
		}
		return mcpToolFromHTTPResult(status, rawResp)
	})

	eng.RegisterTool(mcp.ToolDef{
		Name:        "empty_dirs_clean",
		Description: "清理指定空目录列表（需 full 权限 + 全局删除开关开启 + confirm=true）",
		InputSchema: objSchema(map[string]any{
			"vfs_paths": strArrProp("待清理空目录的 VFS 路径列表"),
			"confirm":   boolProp("必须为 true"),
		}, "vfs_paths", "confirm"),
		Annotations: delAnno(),
	}, func(ctx context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
		if err := s.mcpRequireMode(ctx, mcpModeFull, "empty_dirs_clean"); err != nil {
			return mcp.ToolResult{}, err
		}
		if err := s.mcpRequireDeleteGate(ctx, "empty_dirs_clean"); err != nil {
			return mcp.ToolResult{}, err
		}
		in, err := decodeMCPArgs[struct {
			VFSPaths []string `json:"vfs_paths"`
			Confirm  bool     `json:"confirm"`
		}](raw)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		if !in.Confirm {
			return mcp.ToolResult{}, mcp.NewRPCError(mcp.CodeInvalidParams, "empty_dirs_clean 必须显式传入 confirm=true", nil)
		}
		ctx, cancel := mcpTimeoutCtx(ctx, 2*time.Minute)
		defer cancel()
		for _, vp := range in.VFSPaths {
			if _, _, err := s.mcpCheckVFSPathAllowed(ctx, vp); err != nil {
				return mcp.ToolResult{}, err
			}
		}
		status, rawResp, iErr := s.invokeInternalHandler(ctx, http.MethodPost, "/api/storage/clean-empty-dirs", map[string]any{
			"vfs_paths": in.VFSPaths,
		}, s.handleCleanEmptyDirs)
		if iErr != nil {
			return mcp.ToolError(iErr.Error()), nil
		}
		if status >= 200 && status < 300 {
			s.mcpRecordOp(ctx, "empty_dirs_clean", fmt.Sprintf("count=%d", len(in.VFSPaths)), "", nil)
		}
		return mcpToolFromHTTPResult(status, rawResp)
	})

	// ================= 4. 回收站（仅软删/还原，永久禁止 purge_trash）、分享与自动化 =================
	eng.RegisterTool(mcp.ToolDef{
		Name:        "delete_to_trash",
		Description: "将文件或目录软删除移入 .rockpan_trash 回收站（MCP 永久禁止彻底清空回收站；需 full 权限 + 全局删除开关开启）",
		InputSchema: objSchema(map[string]any{
			"drive_id":       strProp("网盘 ID"),
			"path":           strProp("盘内相对路径"),
			"retention_days": intProp("可选：回收站保留天数（默认 30）"),
		}, "drive_id", "path"),
		Annotations: delAnno(),
	}, func(ctx context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
		if err := s.mcpRequireMode(ctx, mcpModeFull, "delete_to_trash"); err != nil {
			return mcp.ToolResult{}, err
		}
		if err := s.mcpRequireDeleteGate(ctx, "delete_to_trash"); err != nil {
			return mcp.ToolResult{}, err
		}
		in, err := decodeMCPArgs[struct {
			DriveID       string `json:"drive_id"`
			Path          string `json:"path"`
			RetentionDays int    `json:"retention_days"`
		}](raw)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		ctx, cancel := mcpTimeoutCtx(ctx, 30*time.Second)
		defer cancel()
		binding, fullVFS, err := s.mcpCheckCloudPathAllowed(ctx, in.DriveID, in.Path)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		if fullVFS == binding.Mount.VFSPath {
			return mcp.ToolResult{}, mcp.NewRPCError(mcp.CodeNotAllowed, "禁止删除网盘挂载根目录", nil)
		}
		days := in.RetentionDays
		if days <= 0 {
			days = 30
		}
		view, sErr := s.trashManager().SoftDelete(ctx, fullVFS, days)
		s.mcpRecordOp(ctx, "delete_to_trash", fullVFS, view.TrashVFSPath, sErr)
		if sErr != nil {
			return mcp.ToolError(sErr.Error()), nil
		}
		return mcp.JSONResult(toTrashItemDTO(view))
	})

	eng.RegisterTool(mcp.ToolDef{
		Name:        "list_trash",
		Description: "列出非加密回收站条目（已自动过滤加密回收站条目）",
		InputSchema: objSchema(map[string]any{"drive_id": strProp("可选：按网盘 ID 筛选")}),
		Annotations: roAnno(),
	}, func(ctx context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
		in, err := decodeMCPArgs[struct {
			DriveID string `json:"drive_id"`
		}](raw)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		ctx, cancel := mcpTimeoutCtx(ctx, 20*time.Second)
		defer cancel()
		if strings.TrimSpace(in.DriveID) != "" {
			if _, err := s.mcpCheckDriveAllowed(ctx, in.DriveID); err != nil {
				return mcp.ToolResult{}, err
			}
		}
		views, lErr := s.trashManager().ListAll(ctx, strings.TrimSpace(in.DriveID))
		if lErr != nil {
			return mcp.ToolError(lErr.Error()), nil
		}
		env := s.mcpEffectiveSettings(ctx)
		items := make([]TrashItemDTO, 0, len(views))
		for _, v := range views {
			if v.IsEncrypted || v.Locked {
				continue
			}
			if s.mcpIsDriveCrypt(ctx, v.AccountID) {
				continue
			}
			if env.RestrictDrives && !stringSliceContains(env.AllowedDriveIDs, v.AccountID) {
				continue
			}
			items = append(items, toTrashItemDTO(v))
		}
		return mcp.JSONResult(map[string]any{"items": items, "count": len(items)})
	})

	eng.RegisterTool(mcp.ToolDef{
		Name:        "restore_trash",
		Description: "从回收站还原指定非加密条目（需要 read_write 及以上权限）",
		InputSchema: objSchema(map[string]any{
			"ids":         strArrProp("回收站条目 ID 列表"),
			"on_conflict": strProp("冲突策略：skip / rename / overwrite，默认 rename"),
		}, "ids"),
		Annotations: rwAnno(),
	}, func(ctx context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
		if err := s.mcpRequireMode(ctx, mcpModeReadWrite, "restore_trash"); err != nil {
			return mcp.ToolResult{}, err
		}
		in, err := decodeMCPArgs[struct {
			IDs        []string `json:"ids"`
			OnConflict string   `json:"on_conflict"`
		}](raw)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		ctx, cancel := mcpTimeoutCtx(ctx, 30*time.Second)
		defer cancel()
		for _, id := range in.IDs {
			item, gErr := s.cfg.Store.GetTrashItem(ctx, strings.TrimSpace(id))
			if gErr != nil {
				return mcp.ToolError("未找到回收站条目: " + id), nil
			}
			if item.IsEncrypted || s.mcpIsDriveCrypt(ctx, item.AccountID) {
				return mcp.ToolResult{}, mcp.NewRPCError(mcp.CodeCryptForbidden, "加密回收站条目永久禁止通过 MCP 还原", nil)
			}
			if _, err := s.mcpCheckDriveAllowed(ctx, item.AccountID); err != nil {
				return mcp.ToolResult{}, err
			}
		}
		status, rawResp, iErr := s.invokeInternalHandler(ctx, http.MethodPost, "/api/trash/restore", map[string]any{
			"ids":         in.IDs,
			"on_conflict": in.OnConflict,
		}, s.handleRestoreTrash)
		if iErr != nil {
			return mcp.ToolError(iErr.Error()), nil
		}
		if status >= 200 && status < 300 {
			s.mcpRecordOp(ctx, "restore_trash", strings.Join(in.IDs, ","), "", nil)
		}
		return mcpToolFromHTTPResult(status, rawResp)
	})

	eng.RegisterTool(mcp.ToolDef{
		Name:        "parse_share",
		Description: "解析网盘分享链接并返回会话 session_id 与文件列表",
		InputSchema: objSchema(map[string]any{
			"raw_text":   strProp("分享链接或含提取码口令文本"),
			"passcode":   strProp("可选：提取码"),
			"account_id": strProp("可选：用于解析的网盘 ID"),
			"session_id": strProp("可选：已解析会话 ID（用于下钻子目录）"),
			"parent_fid": strProp("可选：子目录 FID"),
			"parent_dir": strProp("可选：子目录路径"),
		}),
		Annotations: roAnno(),
	}, func(ctx context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
		in, err := decodeMCPArgs[map[string]any](raw)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		ctx, cancel := mcpTimeoutCtx(ctx, 45*time.Second)
		defer cancel()
		if aid, ok := in["account_id"].(string); ok && strings.TrimSpace(aid) != "" {
			if _, err := s.mcpCheckDriveAllowed(ctx, aid); err != nil {
				return mcp.ToolResult{}, err
			}
		}
		status, rawResp, iErr := s.invokeInternalHandler(ctx, http.MethodPost, "/api/share/parse", in, s.handleParseShare)
		if iErr != nil {
			return mcp.ToolError(iErr.Error()), nil
		}
		return mcpToolFromHTTPResult(status, rawResp)
	})

	eng.RegisterTool(mcp.ToolDef{
		Name:        "save_share",
		Description: "将已解析的分享文件转存至允许的非加密网盘（需要 read_write 及以上权限）",
		InputSchema: objSchema(map[string]any{
			"session_id":  strProp("parse_share 返回的 session_id"),
			"drive_id":    strProp("目标网盘 ID"),
			"to_pdir_fid": strProp("可选：目标父目录 FID"),
			"fids":        strArrProp("待转存条目 FID 列表"),
		}, "session_id", "drive_id", "fids"),
		Annotations: rwAnno(),
	}, func(ctx context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
		if err := s.mcpRequireMode(ctx, mcpModeReadWrite, "save_share"); err != nil {
			return mcp.ToolResult{}, err
		}
		in, err := decodeMCPArgs[struct {
			SessionID string   `json:"session_id"`
			DriveID   string   `json:"drive_id"`
			ToPdirFID string   `json:"to_pdir_fid"`
			FIDs      []string `json:"fids"`
		}](raw)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		ctx, cancel := mcpTimeoutCtx(ctx, 45*time.Second)
		defer cancel()
		if _, err := s.mcpCheckDriveAllowed(ctx, in.DriveID); err != nil {
			return mcp.ToolResult{}, err
		}
		status, rawResp, iErr := s.invokeInternalHandler(ctx, http.MethodPost, "/api/share/save", map[string]any{
			"session_id":  in.SessionID,
			"account_id":  in.DriveID,
			"to_pdir_fid": in.ToPdirFID,
			"fids":        in.FIDs,
		}, s.handleSaveShareToCloud)
		if iErr != nil {
			return mcp.ToolError(iErr.Error()), nil
		}
		if status >= 200 && status < 300 {
			s.mcpRecordOp(ctx, "save_share", in.SessionID, in.DriveID, nil)
		}
		return mcpToolFromHTTPResult(status, rawResp)
	})

	eng.RegisterTool(mcp.ToolDef{
		Name:        "list_backups",
		Description: "列出当前配置的备份任务",
		InputSchema: objSchema(map[string]any{}),
		Annotations: roAnno(),
	}, func(ctx context.Context, _ json.RawMessage) (mcp.ToolResult, error) {
		ctx, cancel := mcpTimeoutCtx(ctx, 10*time.Second)
		defer cancel()
		jobs, err := s.cfg.Store.ListBackupJobs(ctx)
		if err != nil {
			return mcp.ToolError(err.Error()), nil
		}
		env := s.mcpEffectiveSettings(ctx)
		out := make([]store.BackupJob, 0, len(jobs))
		for _, j := range jobs {
			if s.mcpIsDriveCrypt(ctx, j.AccountID) || (j.SourceAccountID != "" && s.mcpIsDriveCrypt(ctx, j.SourceAccountID)) {
				continue
			}
			if env.RestrictDrives && (!stringSliceContains(env.AllowedDriveIDs, j.AccountID) || (j.SourceAccountID != "" && !stringSliceContains(env.AllowedDriveIDs, j.SourceAccountID))) {
				continue
			}
			if (j.RemoteVFSDir != "" && s.mcpIsVFSPathCrypt(ctx, j.RemoteVFSDir)) || (j.SourceVFSDir != "" && s.mcpIsVFSPathCrypt(ctx, j.SourceVFSDir)) {
				continue
			}
			out = append(out, j)
		}
		return mcp.JSONResult(map[string]any{"backups": out})
	})

	eng.RegisterTool(mcp.ToolDef{
		Name:        "run_backup",
		Description: "触发指定备份任务（需 full 权限；永久拒绝 mirror 删除策略，并校验网盘与本地目录白名单）",
		InputSchema: objSchema(map[string]any{"job_id": strProp("备份任务 ID")}, "job_id"),
		Annotations: delAnno(),
	}, func(ctx context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
		if err := s.mcpRequireMode(ctx, mcpModeFull, "run_backup"); err != nil {
			return mcp.ToolResult{}, err
		}
		in, err := decodeMCPArgs[struct {
			JobID string `json:"job_id"`
		}](raw)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		ctx, cancel := mcpTimeoutCtx(ctx, 2*time.Minute)
		defer cancel()
		job, gErr := s.cfg.Store.GetBackupJob(ctx, in.JobID)
		if gErr != nil {
			return mcp.ToolError(gErr.Error()), nil
		}
		if strings.EqualFold(job.DeletePolicy, "mirror") {
			return mcp.ToolResult{}, mcp.NewRPCError(mcp.CodeNotAllowed, "MCP 永久禁止执行 mirror 镜像删除策略的备份任务", nil)
		}
		if _, err := s.mcpCheckDriveAllowed(ctx, job.AccountID); err != nil {
			return mcp.ToolResult{}, err
		}
		if job.RemoteVFSDir != "" && s.mcpIsVFSPathCrypt(ctx, job.RemoteVFSDir) {
			return mcp.ToolResult{}, mcp.NewRPCError(mcp.CodeCryptForbidden, "加密目录（Crypt）永久禁止通过 MCP 执行备份", nil)
		}
		if strings.EqualFold(job.SourceKind, "cloud") && job.SourceAccountID != "" {
			if _, err := s.mcpCheckDriveAllowed(ctx, job.SourceAccountID); err != nil {
				return mcp.ToolResult{}, err
			}
			if job.SourceVFSDir != "" && s.mcpIsVFSPathCrypt(ctx, job.SourceVFSDir) {
				return mcp.ToolResult{}, mcp.NewRPCError(mcp.CodeCryptForbidden, "加密源目录（Crypt）永久禁止通过 MCP 执行备份", nil)
			}
		} else if strings.TrimSpace(job.LocalDir) != "" {
			if _, err := s.mcpCheckLocalPathAllowed(ctx, job.LocalDir); err != nil {
				return mcp.ToolResult{}, err
			}
		}
		status, rawResp, iErr := s.invokeInternalHandler(ctx, http.MethodPost, "/api/backups/"+in.JobID+"/run", nil, func(w http.ResponseWriter, r *http.Request) {
			s.handleRunBackupJob(w, r, in.JobID)
		})
		if iErr != nil {
			return mcp.ToolError(iErr.Error()), nil
		}
		if status >= 200 && status < 300 {
			s.mcpRecordOp(ctx, "run_backup", in.JobID, job.RemoteVFSDir, nil)
		}
		return mcpToolFromHTTPResult(status, rawResp)
	})

	eng.RegisterTool(mcp.ToolDef{
		Name:        "list_sync_pairs",
		Description: "列出当前配置的双向同步目录对",
		InputSchema: objSchema(map[string]any{}),
		Annotations: roAnno(),
	}, func(ctx context.Context, _ json.RawMessage) (mcp.ToolResult, error) {
		ctx, cancel := mcpTimeoutCtx(ctx, 10*time.Second)
		defer cancel()
		pairs, err := s.cfg.Store.ListSyncPairs(ctx)
		if err != nil {
			return mcp.ToolError(err.Error()), nil
		}
		env := s.mcpEffectiveSettings(ctx)
		out := make([]store.SyncPair, 0, len(pairs))
		for _, p := range pairs {
			if s.mcpIsDriveCrypt(ctx, p.AccountID) {
				continue
			}
			if env.RestrictDrives && !stringSliceContains(env.AllowedDriveIDs, p.AccountID) {
				continue
			}
			if p.RemoteDir != "" && s.mcpIsVFSPathCrypt(ctx, p.RemoteDir) {
				continue
			}
			out = append(out, p)
		}
		return mcp.JSONResult(map[string]any{"sync_pairs": out})
	})

	eng.RegisterTool(mcp.ToolDef{
		Name:        "run_sync_pair",
		Description: "触发指定双向同步对执行（需 full 权限，并校验网盘与本地目录白名单）",
		InputSchema: objSchema(map[string]any{"pair_id": strProp("同步对 ID")}, "pair_id"),
		Annotations: delAnno(),
	}, func(ctx context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
		if err := s.mcpRequireMode(ctx, mcpModeFull, "run_sync_pair"); err != nil {
			return mcp.ToolResult{}, err
		}
		in, err := decodeMCPArgs[struct {
			PairID string `json:"pair_id"`
		}](raw)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		ctx, cancel := mcpTimeoutCtx(ctx, 2*time.Minute)
		defer cancel()
		pair, gErr := s.cfg.Store.GetSyncPair(ctx, in.PairID)
		if gErr != nil {
			return mcp.ToolError(gErr.Error()), nil
		}
		if _, err := s.mcpCheckDriveAllowed(ctx, pair.AccountID); err != nil {
			return mcp.ToolResult{}, err
		}
		if pair.RemoteDir != "" && s.mcpIsVFSPathCrypt(ctx, pair.RemoteDir) {
			return mcp.ToolResult{}, mcp.NewRPCError(mcp.CodeCryptForbidden, "加密目录（Crypt）永久禁止通过 MCP 执行双向同步", nil)
		}
		if _, err := s.mcpCheckLocalPathAllowed(ctx, pair.LocalDir); err != nil {
			return mcp.ToolResult{}, err
		}
		status, rawResp, iErr := s.invokeInternalHandler(ctx, http.MethodPost, "/api/sync/pairs/"+in.PairID+"/run", nil, func(w http.ResponseWriter, r *http.Request) {
			s.handleRunSyncPair(w, r, in.PairID)
		})
		if iErr != nil {
			return mcp.ToolError(iErr.Error()), nil
		}
		if status >= 200 && status < 300 {
			s.mcpRecordOp(ctx, "run_sync_pair", in.PairID, pair.RemoteDir, nil)
		}
		return mcpToolFromHTTPResult(status, rawResp)
	})

	eng.RegisterTool(mcp.ToolDef{
		Name:        "list_auto_rules",
		Description: "列出当前配置的自动化整理规则（自动过滤 encrypt_in 加密规则）",
		InputSchema: objSchema(map[string]any{}),
		Annotations: roAnno(),
	}, func(ctx context.Context, _ json.RawMessage) (mcp.ToolResult, error) {
		ctx, cancel := mcpTimeoutCtx(ctx, 10*time.Second)
		defer cancel()
		rules, err := s.cfg.Store.ListAutoRules(ctx)
		if err != nil {
			return mcp.ToolError(err.Error()), nil
		}
		env := s.mcpEffectiveSettings(ctx)
		out := make([]store.AutoRule, 0, len(rules))
		for _, r := range rules {
			if strings.EqualFold(r.Action, "encrypt_in") {
				continue
			}
			if s.mcpIsDriveCrypt(ctx, r.TargetAccountID) || (r.SourceAccountID != "" && s.mcpIsDriveCrypt(ctx, r.SourceAccountID)) {
				continue
			}
			if env.RestrictDrives && (!stringSliceContains(env.AllowedDriveIDs, r.TargetAccountID) || (r.SourceAccountID != "" && !stringSliceContains(env.AllowedDriveIDs, r.SourceAccountID))) {
				continue
			}
			if (r.TargetDir != "" && s.mcpIsVFSPathCrypt(ctx, r.TargetDir)) || (strings.EqualFold(r.SourceKind, store.AutoRuleSourceCloud) && r.SourceDir != "" && s.mcpIsVFSPathCrypt(ctx, r.SourceDir)) {
				continue
			}
			out = append(out, r)
		}
		return mcp.JSONResult(map[string]any{"auto_rules": out})
	})

	eng.RegisterTool(mcp.ToolDef{
		Name:        "run_auto_rule",
		Description: "触发指定自动化整理规则（需 full 权限；永久拒绝 encrypt_in 动作，并校验网盘与本地目录白名单）",
		InputSchema: objSchema(map[string]any{"rule_id": strProp("规则 ID")}, "rule_id"),
		Annotations: delAnno(),
	}, func(ctx context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
		if err := s.mcpRequireMode(ctx, mcpModeFull, "run_auto_rule"); err != nil {
			return mcp.ToolResult{}, err
		}
		in, err := decodeMCPArgs[struct {
			RuleID string `json:"rule_id"`
		}](raw)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		ctx, cancel := mcpTimeoutCtx(ctx, 2*time.Minute)
		defer cancel()
		rule, gErr := s.cfg.Store.GetAutoRule(ctx, in.RuleID)
		if gErr != nil {
			return mcp.ToolError(gErr.Error()), nil
		}
		if strings.EqualFold(rule.Action, "encrypt_in") {
			return mcp.ToolResult{}, mcp.NewRPCError(mcp.CodeCryptForbidden, "MCP 永久禁止执行 encrypt_in 加密入库规则", nil)
		}
		if _, err := s.mcpCheckDriveAllowed(ctx, rule.TargetAccountID); err != nil {
			return mcp.ToolResult{}, err
		}
		if rule.TargetDir != "" && s.mcpIsVFSPathCrypt(ctx, rule.TargetDir) {
			return mcp.ToolResult{}, mcp.NewRPCError(mcp.CodeCryptForbidden, "加密目标目录（Crypt）永久禁止通过 MCP 执行自动规则", nil)
		}
		if strings.EqualFold(rule.SourceKind, store.AutoRuleSourceCloud) && rule.SourceAccountID != "" {
			if _, err := s.mcpCheckDriveAllowed(ctx, rule.SourceAccountID); err != nil {
				return mcp.ToolResult{}, err
			}
			if rule.SourceDir != "" && s.mcpIsVFSPathCrypt(ctx, rule.SourceDir) {
				return mcp.ToolResult{}, mcp.NewRPCError(mcp.CodeCryptForbidden, "加密源目录（Crypt）永久禁止通过 MCP 执行自动规则", nil)
			}
		} else if strings.TrimSpace(rule.SourceDir) != "" {
			if _, err := s.mcpCheckLocalPathAllowed(ctx, rule.SourceDir); err != nil {
				return mcp.ToolResult{}, err
			}
		}
		status, rawResp, iErr := s.invokeInternalHandler(ctx, http.MethodPost, "/api/auto-rules/"+in.RuleID+"/run", nil, func(w http.ResponseWriter, r *http.Request) {
			s.handleRunAutoRule(w, r, in.RuleID)
		})
		if iErr != nil {
			return mcp.ToolError(iErr.Error()), nil
		}
		if status >= 200 && status < 300 {
			s.mcpRecordOp(ctx, "run_auto_rule", in.RuleID, rule.TargetDir, nil)
		}
		return mcpToolFromHTTPResult(status, rawResp)
	})

	eng.RegisterTool(mcp.ToolDef{
		Name:        "list_op_logs",
		Description: "查询最近的操作审计日志（含 MCP 调用记录 mcp-*，已过滤加密区相关记录）",
		InputSchema: objSchema(map[string]any{
			"limit":   intProp("返回条数，默认 50，最大 200"),
			"op_type": strProp("可选：按操作类型筛选，例如 mcp-mkdir"),
			"status":  strProp("可选：按状态筛选"),
		}),
		Annotations: roAnno(),
	}, func(ctx context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
		in, err := decodeMCPArgs[struct {
			Limit  int    `json:"limit"`
			OpType string `json:"op_type"`
			Status string `json:"status"`
		}](raw)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		ctx, cancel := mcpTimeoutCtx(ctx, 10*time.Second)
		defer cancel()
		items, total, lErr := s.mcpListFilteredOpLogs(ctx, in.Limit, in.OpType, in.Status)
		if lErr != nil {
			return mcp.ToolError(lErr.Error()), nil
		}
		return mcp.JSONResult(map[string]any{"items": items, "total": total})
	})
}

func (s *Server) mcpListAllowedDrives(ctx context.Context) ([]map[string]any, error) {
	if s.cfg.Store == nil {
		return nil, errors.New("存储服务未初始化")
	}
	accounts, err := s.cfg.Store.ListAccounts(ctx)
	if err != nil {
		return nil, err
	}
	env := s.mcpEffectiveSettings(ctx)
	out := make([]map[string]any, 0, len(accounts))
	for _, acc := range accounts {
		if s.mcpIsDriveCrypt(ctx, acc.ID) {
			continue
		}
		if env.RestrictDrives && !stringSliceContains(env.AllowedDriveIDs, acc.ID) {
			continue
		}
		out = append(out, map[string]any{
			"id":     acc.ID,
			"name":   acc.Label,
			"driver": acc.Driver,
			"status": acc.Status,
		})
	}
	return out, nil
}

func (s *Server) mcpResolveScanDriveIDs(ctx context.Context, requested []string) ([]string, error) {
	if len(requested) == 0 {
		drives, err := s.mcpListAllowedDrives(ctx)
		if err != nil {
			return nil, err
		}
		ids := make([]string, 0, len(drives))
		for _, d := range drives {
			if id, ok := d["id"].(string); ok && id != "" {
				ids = append(ids, id)
			}
		}
		return ids, nil
	}
	out := make([]string, 0, len(requested))
	for _, id := range requested {
		if _, err := s.mcpCheckDriveAllowed(ctx, id); err != nil {
			return nil, err
		}
		out = append(out, strings.TrimSpace(id))
	}
	return out, nil
}

func (s *Server) mcpListFilteredOpLogs(ctx context.Context, limit int, opType, status string) ([]store.OpLog, int, error) {
	if s.cfg.Store == nil {
		return nil, 0, errors.New("存储服务未初始化")
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	items, total, err := s.cfg.Store.ListOpLogs(ctx, store.OpLogFilter{
		Limit:  limit,
		OpType: strings.TrimSpace(opType),
		Status: strings.TrimSpace(status),
	})
	if err != nil {
		return nil, 0, err
	}
	filtered := make([]store.OpLog, 0, len(items))
	for _, it := range items {
		if mcpContainsAnyCryptWord(it.SrcPath) || mcpContainsAnyCryptWord(it.DstPath) {
			continue
		}
		if strings.Contains(strings.ToLower(it.OpType), "crypt") {
			continue
		}
		filtered = append(filtered, it)
	}
	return filtered, total, nil
}

func (s *Server) mcpFilteredTransfersPayload(ctx context.Context) (int, []byte, error) {
	status, rawResp, err := s.invokeInternalHandler(ctx, http.MethodGet, "/api/xfer/tasks", nil, s.handleListXferTasks)
	if err != nil || status < 200 || status >= 300 {
		return status, rawResp, err
	}
	var payload map[string]any
	if json.Unmarshal(rawResp, &payload) != nil {
		return status, rawResp, nil
	}
	rawTasks, ok := payload["tasks"].([]any)
	if !ok {
		return status, rawResp, nil
	}
	env := s.mcpEffectiveSettings(ctx)
	kept := make([]any, 0, len(rawTasks))
	for _, rt := range rawTasks {
		m, ok := rt.(map[string]any)
		if !ok {
			continue
		}
		accID, _ := m["account_id"].(string)
		vp, _ := m["vfs_path"].(string)
		if accID != "" && s.mcpIsDriveCrypt(ctx, accID) {
			continue
		}
		if env.RestrictDrives && accID != "" && !stringSliceContains(env.AllowedDriveIDs, accID) {
			continue
		}
		if vp != "" && (s.mcpIsVFSPathCrypt(ctx, vp) || containsTrashPathSegment(vp)) {
			continue
		}
		kept = append(kept, m)
	}
	payload["tasks"] = kept
	out, mErr := json.Marshal(payload)
	if mErr != nil {
		return status, rawResp, nil
	}
	return status, out, nil
}

func (s *Server) mcpFilterDedupeScanJSON(ctx context.Context, raw []byte) []byte {
	var dto DedupeScanDTO
	if json.Unmarshal(raw, &dto) != nil {
		return raw
	}
	env := s.mcpEffectiveSettings(ctx)
	keptGroups := make([]DedupeGroupDTO, 0, len(dto.Groups))
	for _, grp := range dto.Groups {
		keptFiles := make([]DedupeFileDTO, 0, len(grp.Files))
		for _, f := range grp.Files {
			if f.InCryptScope || s.mcpIsDriveCrypt(ctx, f.DriveID) {
				continue
			}
			if env.RestrictDrives && !stringSliceContains(env.AllowedDriveIDs, f.DriveID) {
				continue
			}
			if s.cfg.VFS != nil && f.DriveID != "" {
				if b, _, _, bErr := s.ensureDriveVFSBinding(ctx, f.DriveID); bErr == nil {
					fullVFS := stdpath.Join(b.Mount.VFSPath, strings.TrimPrefix(normalizeBrowserVFSPath(f.Path), "/"))
					if s.mcpIsVFSPathCrypt(ctx, fullVFS) || containsTrashPathSegment(fullVFS) {
						continue
					}
				}
			}
			keptFiles = append(keptFiles, f)
		}
		if len(keptFiles) < 2 {
			continue
		}
		grp.Files = keptFiles
		keptGroups = append(keptGroups, grp)
	}
	dto.Groups = keptGroups
	dto.IncludeEncrypted = false
	recalcDedupeScanSummary(&dto)
	out, err := json.Marshal(dto)
	if err != nil {
		return raw
	}
	return out
}

func (s *Server) mcpFilterEmptyDirScanJSON(ctx context.Context, raw []byte) []byte {
	var dto EmptyDirScanDTO
	if json.Unmarshal(raw, &dto) != nil {
		return raw
	}
	env := s.mcpEffectiveSettings(ctx)
	kept := make([]EmptyDirItemDTO, 0, len(dto.Items))
	for _, it := range dto.Items {
		did := it.DriveID
		if did == "" {
			did = it.AccountID
		}
		if did != "" && s.mcpIsDriveCrypt(ctx, did) {
			continue
		}
		if env.RestrictDrives && did != "" && !stringSliceContains(env.AllowedDriveIDs, did) {
			continue
		}
		if it.VFSPath != "" && (s.mcpIsVFSPathCrypt(ctx, it.VFSPath) || containsTrashPathSegment(it.VFSPath)) {
			continue
		}
		kept = append(kept, it)
	}
	dto.Items = kept
	recalcEmptyDirScanSummary(&dto)
	out, err := json.Marshal(dto)
	if err != nil {
		return raw
	}
	return out
}
