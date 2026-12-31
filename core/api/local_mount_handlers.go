package api

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	stdpath "path"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/guard"
	"github.com/lcq3327/rockpan/core/gw"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/xfer"
)

const (
	prefLocalMountCfg       = "android.local_mount.cfg.v1"
	localMountVaultPurpose  = "local_mount:webdav"
	defaultSAFAuthority     = "io.rockpan.documents"
	defaultFuseRootDir      = "/storage/emulated/0/RockPan"
	defaultFuseWriteCacheMB = 1024
	minFuseWriteCacheMB     = 128
	maxFuseWriteCacheMB     = 8192
	defaultFuseSyncThreshMB = 16
	minFuseSyncThreshMB     = 1
	maxFuseSyncThreshMB     = 128
)

type persistedLocalMountConfig struct {
	WebDAVEnabled       bool   `json:"webdav_enabled"`
	WebDAVPort          int    `json:"webdav_port"`
	WebDAVUser          string `json:"webdav_user"`
	WebDAVSealedBlob    string `json:"webdav_sealed_blob"`
	WebDAVSealedNonce   string `json:"webdav_sealed_nonce"`
	FuseRootDir         string `json:"fuse_root_dir"`
	FuseNoMedia         bool   `json:"fuse_nomedia"`
	FuseWriteCacheMB    int    `json:"fuse_write_cache_mb"`
	FuseSyncThresholdMB int    `json:"fuse_sync_threshold_mb"`
}

// LocalWebDAVStatusDTO 描述免 Root 本机固定回环 WebDAV 通道状态与接入账密（仅限受保护本机 API 返回）。
type LocalWebDAVStatusDTO struct {
	Enabled    bool   `json:"enabled"`
	ListenAddr string `json:"listen_addr"`
	Port       int    `json:"port"`
	BaseURL    string `json:"base_url"`
	DAVRootURL string `json:"dav_root_url"`
	BasicUser  string `json:"basic_user"`
	BasicKey   string `json:"basic_key"`
}

// LocalFuseConfigDTO 描述 Root FUSE 守护进程的可持久化参数配置。
type LocalFuseConfigDTO struct {
	RootDir         string `json:"root_dir"`
	NoMedia         bool   `json:"nomedia"`
	WriteCacheMB    int    `json:"write_cache_mb"`
	SyncThresholdMB int    `json:"sync_threshold_mb"`
}

// LocalLANWebDAVStatusDTO 描述受保护本机挂载中心视图中的局域网 WebDAV 共享状态与接入账密。
type LocalLANWebDAVStatusDTO struct {
	Enabled          bool     `json:"enabled"`
	Active           bool     `json:"active"`
	BindIP           string   `json:"bind_ip"`
	Port             int      `json:"port"`
	ListenAddr       string   `json:"listen_addr"`
	BaseURL          string   `json:"base_url"`
	BasicUser        string   `json:"basic_user"`
	BasicKey         string   `json:"basic_key"`
	HasCredential    bool     `json:"has_credential"`
	CandidateIPs     []string `json:"candidate_ips"`
	SourceCodePath   string   `json:"source_code_path"`
	SourceCodeNotice string   `json:"source_code_notice"`
	LANNotice        string   `json:"lan_notice"`
}

// LocalMountDriveItemDTO 描述单盘在本地挂载中心的挂载状态、权限与三通道访问地址。
type LocalMountDriveItemDTO struct {
	DriveID      string `json:"drive_id"`
	Name         string `json:"name"`
	Driver       string `json:"driver"`
	DriverTitle  string `json:"driver_title"`
	Mounted      bool   `json:"mounted"`
	ReadOnly     bool   `json:"read_only"`
	IsCrypt      bool   `json:"is_crypt"`
	IsTempShare  bool   `json:"is_temp_share"`
	VFSPath      string `json:"vfs_path"`
	WebDAVURL    string `json:"webdav_url"`
	LANWebDAVURL string `json:"lan_webdav_url,omitempty"`
	SAFURI       string `json:"saf_uri"`
	FuseSubdir   string `json:"fuse_subdir"`
}

// LocalMountStatusDTO 汇总三通道本地挂载中心状态。
type LocalMountStatusDTO struct {
	WebDAV       LocalWebDAVStatusDTO     `json:"webdav"`
	LAN          LocalLANWebDAVStatusDTO  `json:"lan"`
	Fuse         LocalFuseConfigDTO       `json:"fuse"`
	SAFAuthority string                   `json:"saf_authority"`
	MountedCount int                      `json:"mounted_count"`
	TotalCount   int                      `json:"total_count"`
	Drives       []LocalMountDriveItemDTO `json:"drives"`
}

func defaultLocalMountConfig() persistedLocalMountConfig {
	return persistedLocalMountConfig{
		WebDAVEnabled:       false,
		WebDAVPort:          gw.DefaultLocalDAVPort,
		WebDAVUser:          "rockpan",
		FuseRootDir:         defaultFuseRootDir,
		FuseNoMedia:         true,
		FuseWriteCacheMB:    defaultFuseWriteCacheMB,
		FuseSyncThresholdMB: defaultFuseSyncThreshMB,
	}
}

func normalizeLocalMountConfig(cfg persistedLocalMountConfig) persistedLocalMountConfig {
	if cfg.WebDAVPort < 1024 || cfg.WebDAVPort > 65535 {
		cfg.WebDAVPort = gw.DefaultLocalDAVPort
	}
	if strings.TrimSpace(cfg.WebDAVUser) == "" {
		cfg.WebDAVUser = "rockpan"
	}
	if strings.TrimSpace(cfg.FuseRootDir) == "" {
		cfg.FuseRootDir = defaultFuseRootDir
	}
	if cfg.FuseWriteCacheMB < minFuseWriteCacheMB {
		cfg.FuseWriteCacheMB = defaultFuseWriteCacheMB
	} else if cfg.FuseWriteCacheMB > maxFuseWriteCacheMB {
		cfg.FuseWriteCacheMB = maxFuseWriteCacheMB
	}
	if cfg.FuseSyncThresholdMB < minFuseSyncThreshMB {
		cfg.FuseSyncThresholdMB = defaultFuseSyncThreshMB
	} else if cfg.FuseSyncThresholdMB > maxFuseSyncThreshMB {
		cfg.FuseSyncThresholdMB = maxFuseSyncThreshMB
	}
	return cfg
}

func validateFuseRootDir(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", &apiStatusError{http.StatusBadRequest, "挂载根目录不能为空"}
	}
	if strings.ContainsAny(trimmed, "\r\n\t\x00'\"`$;|&<>") {
		return "", &apiStatusError{http.StatusBadRequest, "挂载根目录包含非法字符"}
	}
	if !strings.HasPrefix(trimmed, "/") {
		return "", &apiStatusError{http.StatusBadRequest, "挂载根目录必须为绝对路径（如 /storage/emulated/0/RockPan）"}
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == ".." {
			return "", &apiStatusError{http.StatusBadRequest, "挂载根目录禁止包含 .. 上级路径"}
		}
	}
	clean := stdpath.Clean(trimmed)
	blocked := []string{"/", "/system", "/vendor", "/proc", "/sys", "/dev", "/data/system", "/product", "/odm", "/apex"}
	for _, b := range blocked {
		if clean == b || (b != "/" && strings.HasPrefix(clean, b+"/")) {
			return "", &apiStatusError{http.StatusBadRequest, fmt.Sprintf("禁止将系统敏感目录 %s 用作挂载根目录", b)}
		}
	}
	return clean, nil
}

func validateMountSubdirName(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", &apiStatusError{http.StatusBadRequest, "挂载子目录名不能为空"}
	}
	if trimmed == "." || trimmed == ".." {
		return "", &apiStatusError{http.StatusBadRequest, "挂载子目录名不能为 . 或 .."}
	}
	if utf8.RuneCountInString(trimmed) > 64 {
		return "", &apiStatusError{http.StatusBadRequest, "挂载子目录名长度不能超过 64 个字符"}
	}
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`/\:*?"<>|`, r) {
			return "", &apiStatusError{http.StatusBadRequest, `挂载子目录名不能包含 / \ : * ? " < > | 或控制字符`}
		}
	}
	if strings.EqualFold(trimmed, ".nomedia") || strings.EqualFold(trimmed, "SOURCE-CODE.txt") {
		return "", &apiStatusError{http.StatusBadRequest, "该目录名为系统保留名称，请换一个名称"}
	}
	return trimmed, nil
}

func (s *Server) sealWebDAVKey(plain string) (blobB64, nonceB64 string, err error) {
	if s.cfg.Vault == nil {
		return "", "", errors.New("保险箱尚未就绪")
	}
	b := []byte(plain)
	defer vault.WipeBytes(b)
	blob, nonce, err := s.cfg.Vault.SealCredential(localMountVaultPurpose, b)
	if err != nil {
		return "", "", err
	}
	return base64.StdEncoding.EncodeToString(blob), base64.StdEncoding.EncodeToString(nonce), nil
}

func (s *Server) openWebDAVKey(cfg persistedLocalMountConfig) (string, error) {
	if cfg.WebDAVSealedBlob == "" || cfg.WebDAVSealedNonce == "" || s.cfg.Vault == nil {
		return "", errs.ErrNotFound
	}
	blob, err := base64.StdEncoding.DecodeString(cfg.WebDAVSealedBlob)
	if err != nil {
		return "", err
	}
	nonce, err := base64.StdEncoding.DecodeString(cfg.WebDAVSealedNonce)
	if err != nil {
		return "", err
	}
	plain, err := s.cfg.Vault.OpenCredential(localMountVaultPurpose, blob, nonce)
	if err != nil {
		return "", err
	}
	defer vault.WipeBytes(plain)
	return string(plain), nil
}

func generateLocalMountPass() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func (s *Server) loadOrInitLocalMountConfig(ctx context.Context) (persistedLocalMountConfig, string, error) {
	cfg := defaultLocalMountConfig()
	if s.cfg.Store == nil {
		return cfg, "", nil
	}
	if raw, err := s.cfg.Store.GetPref(ctx, prefLocalMountCfg); err == nil && strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &cfg)
	}
	cfg = normalizeLocalMountConfig(cfg)

	plainKey, err := s.openWebDAVKey(cfg)
	if err != nil && s.cfg.Vault != nil && s.cfg.Vault.IsUnlocked() {
		gen, gErr := generateLocalMountPass()
		if gErr != nil {
			return cfg, "", gErr
		}
		blobB64, nonceB64, sErr := s.sealWebDAVKey(gen)
		if sErr != nil {
			return cfg, "", sErr
		}
		cfg.WebDAVSealedBlob = blobB64
		cfg.WebDAVSealedNonce = nonceB64
		plainKey = gen
		_ = s.saveLocalMountConfig(ctx, cfg)
	}
	return cfg, plainKey, nil
}

func (s *Server) saveLocalMountConfig(ctx context.Context, cfg persistedLocalMountConfig) error {
	if s.cfg.Store == nil {
		return nil
	}
	raw, err := json.Marshal(normalizeLocalMountConfig(cfg))
	if err != nil {
		return err
	}
	return s.cfg.Store.SetPref(ctx, prefLocalMountCfg, string(raw))
}

func (s *Server) buildLocalMountStatus(ctx context.Context) (LocalMountStatusDTO, error) {
	cfg, plainKey, err := s.loadOrInitLocalMountConfig(ctx)
	if err != nil {
		return LocalMountStatusDTO{}, err
	}

	var davStatus gw.LocalDAVStatus
	if s.cfg.Gateway != nil {
		davStatus = s.cfg.Gateway.LocalDAVStatus()
	}
	lanDTO := s.buildLANGatewayDTO(ctx)
	lanStatusDTO := LocalLANWebDAVStatusDTO{
		Enabled:          lanDTO.Enabled,
		Active:           lanDTO.Active,
		BindIP:           lanDTO.BindIP,
		Port:             lanDTO.Port,
		ListenAddr:       lanDTO.ListenAddr,
		BaseURL:          lanDTO.BaseURL,
		BasicUser:        lanDTO.BasicUser,
		BasicKey:         s.openLANGatewayPassphrase(ctx),
		HasCredential:    lanDTO.HasCredential,
		CandidateIPs:     lanDTO.CandidateIPs,
		SourceCodePath:   lanDTO.SourceCodePath,
		SourceCodeNotice: lanDTO.SourceCodeNotice,
		LANNotice:        lanDTO.LANNotice,
	}
	lanBaseTrimmed := strings.TrimRight(lanDTO.BaseURL, "/")
	effPort := cfg.WebDAVPort
	effUser := cfg.WebDAVUser
	davRootURL := fmt.Sprintf("http://127.0.0.1:%d/", effPort)
	listenAddr := ""
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", effPort)
	if davStatus.Enabled {
		effPort = davStatus.Port
		effUser = davStatus.BasicUser
		listenAddr = davStatus.ListenAddr
		baseURL = davStatus.BaseURL
		davRootURL = davStatus.DAVRootURL
	}

	safAuth := defaultSAFAuthority
	if ap, ok := s.cfg.Platform.(interface{ SAFAuthority() string }); ok && ap != nil {
		if a := strings.TrimSpace(ap.SAFAuthority()); a != "" {
			safAuth = a
		}
	}

	items := make([]LocalMountDriveItemDTO, 0)
	mountedCount := 0
	if s.cfg.Store != nil {
		accs, _ := s.cfg.Store.ListAccounts(ctx)
		mounts, _ := s.cfg.Store.ListMounts(ctx)
		for _, acc := range accs {
			if strings.EqualFold(acc.Status, "disabled") {
				continue
			}
			m, hasM := s.findAccountPrimaryMount(mounts, acc.ID)
			vfsPath := defaultDriveVFSPath(acc.ID)
			readOnly := false
			isCrypt := false
			mounted := false
			mountID := ""
			if hasM {
				mountID = m.ID
				vfsPath = m.VFSPath
				readOnly = m.ReadOnly
				mounted = s.isDriveMounted(m)
				if env, ok := s.loadCryptMountEnvelope(ctx, m.ID); ok && env.Enabled {
					isCrypt = true
				}
			}
			if mounted {
				mountedCount++
			}
			subdir := strings.TrimPrefix(vfsPath, "/")
			name := strings.TrimSpace(acc.Label)
			if name == "" {
				name = acc.Driver
			}
			safURI := ""
			if mountID != "" {
				safURI = "content://" + safAuth + "/root/" + mountID
			}
			lanWebDAVURL := ""
			if lanDTO.Active && lanBaseTrimmed != "" {
				lanWebDAVURL = lanBaseTrimmed + vfsPath
			}
			items = append(items, LocalMountDriveItemDTO{
				DriveID:      acc.ID,
				Name:         name,
				Driver:       acc.Driver,
				DriverTitle:  friendlyDriverTitle(acc.Driver),
				Mounted:      mounted,
				ReadOnly:     readOnly,
				IsCrypt:      isCrypt,
				IsTempShare:  false,
				VFSPath:      vfsPath,
				WebDAVURL:    strings.TrimRight(davRootURL, "/") + vfsPath,
				LANWebDAVURL: lanWebDAVURL,
				SAFURI:       safURI,
				FuseSubdir:   subdir,
			})
		}

		tempList, _ := s.loadAndSweepTempShareMounts(ctx)
		for _, tm := range tempList {
			pseudo := store.Mount{ID: tm.ID, VFSPath: tm.VFSPath, Letter: tm.Letter}
			mounted := s.isDriveMounted(pseudo)
			if mounted {
				mountedCount++
			}
			lanWebDAVURL := ""
			if lanDTO.Active && lanBaseTrimmed != "" {
				lanWebDAVURL = lanBaseTrimmed + tm.VFSPath
			}
			items = append(items, LocalMountDriveItemDTO{
				DriveID:      tm.ID,
				Name:         tm.Title,
				Driver:       tm.Provider,
				DriverTitle:  friendlyDriverTitle(tm.Provider),
				Mounted:      mounted,
				ReadOnly:     true,
				IsCrypt:      false,
				IsTempShare:  true,
				VFSPath:      tm.VFSPath,
				WebDAVURL:    strings.TrimRight(davRootURL, "/") + tm.VFSPath,
				LANWebDAVURL: lanWebDAVURL,
				SAFURI:       "content://" + safAuth + "/root/" + tm.ID,
				FuseSubdir:   strings.TrimPrefix(tm.VFSPath, "/"),
			})
		}
	}

	return LocalMountStatusDTO{
		WebDAV: LocalWebDAVStatusDTO{
			Enabled:    davStatus.Enabled,
			ListenAddr: listenAddr,
			Port:       effPort,
			BaseURL:    baseURL,
			DAVRootURL: davRootURL,
			BasicUser:  effUser,
			BasicKey:   plainKey,
		},
		LAN: lanStatusDTO,
		Fuse: LocalFuseConfigDTO{
			RootDir:         cfg.FuseRootDir,
			NoMedia:         cfg.FuseNoMedia,
			WriteCacheMB:    cfg.FuseWriteCacheMB,
			SyncThresholdMB: cfg.FuseSyncThresholdMB,
		},
		SAFAuthority: safAuth,
		MountedCount: mountedCount,
		TotalCount:   len(items),
		Drives:       items,
	}, nil
}

func (s *Server) handleGetLocalMountStatus(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	dto, err := s.buildLocalMountStatus(ctx)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto)
}

func (s *Server) handleUpdateLocalMountConfig(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	var req struct {
		WebDAVEnabled       *bool   `json:"webdav_enabled"`
		WebDAVPort          *int    `json:"webdav_port"`
		WebDAVUser          *string `json:"webdav_user"`
		RotateWebDAVKey     bool    `json:"rotate_webdav_key"`
		FuseRootDir         *string `json:"fuse_root_dir"`
		FuseNoMedia         *bool   `json:"fuse_nomedia"`
		FuseWriteCacheMB    *int    `json:"fuse_write_cache_mb"`
		FuseSyncThresholdMB *int    `json:"fuse_sync_threshold_mb"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "本地挂载配置参数非法")
		return
	}

	cfg, plainKey, err := s.loadOrInitLocalMountConfig(ctx)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}

	if req.WebDAVPort != nil {
		p := *req.WebDAVPort
		if p < 1024 || p > 65535 {
			writeJSONError(w, http.StatusBadRequest, "本机 WebDAV 端口必须在 1024～65535 之间")
			return
		}
		cfg.WebDAVPort = p
	}
	if req.WebDAVUser != nil {
		u := strings.TrimSpace(*req.WebDAVUser)
		if u == "" || strings.ContainsAny(u, ":\r\n\t ") {
			writeJSONError(w, http.StatusBadRequest, "WebDAV 用户名不能为空且不能包含冒号或空白")
			return
		}
		cfg.WebDAVUser = u
	}
	if req.RotateWebDAVKey || plainKey == "" {
		gen, gErr := generateLocalMountPass()
		if gErr != nil {
			writeJSONError(w, http.StatusInternalServerError, "生成固定口令失败")
			return
		}
		blobB64, nonceB64, sErr := s.sealWebDAVKey(gen)
		if sErr != nil {
			writeJSONError(w, http.StatusInternalServerError, "加密保存固定口令失败")
			return
		}
		cfg.WebDAVSealedBlob = blobB64
		cfg.WebDAVSealedNonce = nonceB64
		plainKey = gen
	}
	if req.FuseRootDir != nil {
		cleanDir, vErr := validateFuseRootDir(*req.FuseRootDir)
		if vErr != nil {
			writeAPIStatusError(w, vErr)
			return
		}
		cfg.FuseRootDir = cleanDir
	}
	if req.FuseNoMedia != nil {
		cfg.FuseNoMedia = *req.FuseNoMedia
	}
	if req.FuseWriteCacheMB != nil {
		mb := *req.FuseWriteCacheMB
		if mb < minFuseWriteCacheMB || mb > maxFuseWriteCacheMB {
			writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("写入缓存上限必须在 %d～%d MB 之间", minFuseWriteCacheMB, maxFuseWriteCacheMB))
			return
		}
		cfg.FuseWriteCacheMB = mb
	}
	if req.FuseSyncThresholdMB != nil {
		mb := *req.FuseSyncThresholdMB
		if mb < minFuseSyncThreshMB || mb > maxFuseSyncThreshMB {
			writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("小文件同步阈值必须在 %d～%d MB 之间", minFuseSyncThreshMB, maxFuseSyncThreshMB))
			return
		}
		cfg.FuseSyncThresholdMB = mb
	}

	wantEnable := s.cfg.Gateway != nil && s.cfg.Gateway.LocalDAVStatus().Enabled
	if req.WebDAVEnabled != nil {
		wantEnable = *req.WebDAVEnabled
	}
	cfg.WebDAVEnabled = wantEnable

	if s.cfg.Gateway != nil {
		if wantEnable {
			if _, err := s.cfg.Gateway.EnableLocalDAV(ctx, cfg.WebDAVPort, cfg.WebDAVUser, plainKey); err != nil {
				writeAPIStatusError(w, err)
				return
			}
		} else if err := s.cfg.Gateway.DisableLocalDAV(ctx); err != nil {
			writeAPIStatusError(w, err)
			return
		}
	}

	if err := s.saveLocalMountConfig(ctx, cfg); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.RecordAuditEvent("", "local_mount", "local_mount_config", cfg.FuseRootDir, 0, nil, fmt.Sprintf("webdav=%t port=%d", wantEnable, cfg.WebDAVPort))

	dto, err := s.buildLocalMountStatus(ctx)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto)
}

func (s *Server) handleSetLocalMountDriveMode(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()

	var req struct {
		DriveID     string  `json:"drive_id"`
		Mounted     *bool   `json:"mounted"`
		ReadOnly    *bool   `json:"read_only"`
		MountSubdir *string `json:"mount_subdir"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "单盘挂载参数非法")
		return
	}
	driveID := strings.TrimSpace(req.DriveID)
	if driveID == "" {
		writeJSONError(w, http.StatusBadRequest, "drive_id 不能为空")
		return
	}

	acc, tempMeta, err := s.resolveDriveTarget(ctx, driveID)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}

	if tempMeta != nil {
		if req.MountSubdir != nil {
			writeJSONError(w, http.StatusBadRequest, "临时分享挂载暂不支持自定义目录名")
			return
		}
		if req.ReadOnly != nil && !*req.ReadOnly {
			writeJSONError(w, http.StatusBadRequest, "临时分享挂载仅支持只读模式")
			return
		}
		if req.Mounted != nil {
			pseudo := store.Mount{ID: tempMeta.ID, VFSPath: tempMeta.VFSPath, Letter: tempMeta.Letter}
			if *req.Mounted {
				if err := s.activateTempShareMount(ctx, *tempMeta); err != nil {
					writeAPIStatusError(w, err)
					return
				}
			} else {
				if s.cfg.Platform != nil && pseudo.Letter != "" {
					_ = s.cfg.Platform.Unmount(ctx, pseudo.Letter)
				}
				if s.cfg.VFS != nil {
					s.cfg.VFS.Unmount(pseudo.VFSPath)
				}
			}
		}
		dto, err := s.buildLocalMountStatus(ctx)
		if err != nil {
			writeAPIStatusError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, dto)
		return
	}

	m, err := s.ensureDrivePrimaryMount(ctx, *acc)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}

	subdirChanged := false
	if req.MountSubdir != nil {
		cleanSubdir, vErr := validateMountSubdirName(*req.MountSubdir)
		if vErr != nil {
			writeAPIStatusError(w, vErr)
			return
		}
		newVFSPath := "/" + cleanSubdir
		if newVFSPath != m.VFSPath {
			allMounts, _ := s.cfg.Store.ListMounts(ctx)
			for _, other := range allMounts {
				if other.ID != m.ID && strings.EqualFold(strings.TrimRight(other.VFSPath, "/"), newVFSPath) {
					writeJSONError(w, http.StatusConflict, fmt.Sprintf("挂载目录名「%s」已被其他网盘占用，请换一个名称", cleanSubdir))
					return
				}
			}
			tempList, _ := s.loadAndSweepTempShareMounts(ctx)
			for _, tm := range tempList {
				if strings.EqualFold(strings.TrimRight(tm.VFSPath, "/"), newVFSPath) {
					writeJSONError(w, http.StatusConflict, fmt.Sprintf("挂载目录名「%s」已被其他网盘占用，请换一个名称", cleanSubdir))
					return
				}
			}
			for _, p := range s.loadPairedPeers(ctx) {
				if strings.EqualFold(strings.TrimRight(peerVFSPath(p), "/"), newVFSPath) {
					writeJSONError(w, http.StatusConflict, fmt.Sprintf("挂载目录名「%s」已被其他网盘占用，请换一个名称", cleanSubdir))
					return
				}
			}

			oldVFSPath := m.VFSPath
			wasPlatform := s.isMountActiveInPlatform(m)
			wasVFS := s.isMountActiveInVFS(oldVFSPath)
			if wasPlatform && s.cfg.Platform != nil && m.Letter != "" {
				_ = s.cfg.Platform.Unmount(ctx, m.Letter)
			}
			if s.cfg.VFS != nil {
				s.cfg.VFS.Unmount(oldVFSPath)
			}

			m.VFSPath = newVFSPath
			if req.ReadOnly != nil {
				m.ReadOnly = *req.ReadOnly
			}
			if err := s.cfg.Store.SaveMount(ctx, m); err != nil {
				writeJSONError(w, http.StatusInternalServerError, err.Error())
				return
			}
			s.RecordAuditEvent(acc.ID, acc.Driver, "local_mount_rename_subdir", newVFSPath, 0, nil, "old="+oldVFSPath)
			subdirChanged = true

			if req.Mounted == nil {
				if wasPlatform {
					if err := s.ActivateMount(ctx, m); err != nil {
						writeAPIStatusError(w, err)
						return
					}
				} else if wasVFS {
					if err := s.activateVFSOnly(ctx, m); err != nil {
						writeAPIStatusError(w, err)
						return
					}
				}
			}
		}
	}

	if !subdirChanged && req.ReadOnly != nil && m.ReadOnly != *req.ReadOnly {
		m.ReadOnly = *req.ReadOnly
		if err := s.cfg.Store.SaveMount(ctx, m); err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if req.Mounted == nil {
			if err := s.reloadMountBindingIfActive(ctx, m); err != nil {
				writeAPIStatusError(w, err)
				return
			}
		}
	}

	if req.Mounted != nil {
		if *req.Mounted {
			if strings.TrimSpace(m.Letter) == "" {
				if chosen, lErr := s.pickDriveLetterForMount(ctx, "", m.Letter); lErr == nil && chosen != "" {
					m.Letter = chosen
					_ = s.cfg.Store.SaveMount(ctx, m)
				}
			}
			if s.isDriveMounted(m) {
				if err := s.reloadMountBindingIfActive(ctx, m); err != nil {
					writeAPIStatusError(w, err)
					return
				}
			} else if err := s.ActivateMount(ctx, m); err != nil {
				writeAPIStatusError(w, err)
				return
			}
		} else {
			if s.cfg.Platform != nil && m.Letter != "" {
				_ = s.cfg.Platform.Unmount(ctx, m.Letter)
			}
			if s.cfg.VFS != nil {
				s.cfg.VFS.Unmount(m.VFSPath)
			}
		}
	}

	dto, err := s.buildLocalMountStatus(ctx)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto)
}

func (s *Server) handleLocalMountBatch(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	var req struct {
		Action       string `json:"action"`
		IncludeCrypt bool   `json:"include_crypt"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "批量挂载参数非法")
		return
	}

	act := strings.ToLower(strings.TrimSpace(req.Action))
	if act != "mount_all" && act != "unmount_all" {
		writeJSONError(w, http.StatusBadRequest, "action 仅支持 mount_all 或 unmount_all")
		return
	}

	succeeded := 0
	skipped := 0
	skippedCrypt := 0
	failed := 0
	errsList := make([]string, 0)

	if act == "unmount_all" {
		res, _ := s.BatchMountDrives(ctx, "unmount_all", false)
		succeeded = res.Succeeded
		if s.cfg.VFS != nil {
			for _, b := range s.cfg.VFS.ListMounts() {
				s.cfg.VFS.Unmount(b.Mount.VFSPath)
			}
		}
		if s.cfg.Gateway != nil {
			_ = s.cfg.Gateway.DisableLocalDAV(ctx)
			_ = s.cfg.Gateway.DisableLAN(ctx)
		}
		if pref, ok := s.loadLANGatewayPref(ctx); ok && pref.Enabled {
			pref.Enabled = false
			pref.UpdatedAt = time.Now().Unix()
			_ = s.saveLANGatewayPref(ctx, pref)
		}
		status, _ := s.buildLocalMountStatus(ctx)
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":            true,
			"action":        act,
			"succeeded":     succeeded,
			"skipped":       skipped,
			"skipped_crypt": skippedCrypt,
			"failed":        failed,
			"errors":        errsList,
			"status":        status,
		})
		return
	}

	accs, err := s.cfg.Store.ListAccounts(ctx)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	for _, acc := range accs {
		if strings.EqualFold(acc.Status, "disabled") {
			skipped++
			continue
		}
		m, mErr := s.ensureDrivePrimaryMount(ctx, acc)
		if mErr != nil {
			failed++
			errsList = append(errsList, fmt.Sprintf("%s: %v", acc.Label, mErr))
			continue
		}
		if env, ok := s.loadCryptMountEnvelope(ctx, m.ID); ok && env.Enabled && !req.IncludeCrypt {
			skippedCrypt++
			continue
		}
		if s.isDriveMounted(m) {
			skipped++
			continue
		}
		if strings.TrimSpace(m.Letter) == "" {
			if chosen, lErr := s.pickDriveLetterForMount(ctx, "", m.Letter); lErr == nil && chosen != "" {
				m.Letter = chosen
				_ = s.cfg.Store.SaveMount(ctx, m)
			}
		}
		if err := s.ActivateMount(ctx, m); err != nil {
			failed++
			errsList = append(errsList, fmt.Sprintf("%s: %v", acc.Label, err))
			continue
		}
		succeeded++
	}

	status, _ := s.buildLocalMountStatus(ctx)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"action":        act,
		"succeeded":     succeeded,
		"skipped":       skipped,
		"skipped_crypt": skippedCrypt,
		"failed":        failed,
		"errors":        errsList,
		"status":        status,
	})
}

func (s *Server) handleLocalMountCommitStage(w http.ResponseWriter, r *http.Request) {
	var req struct {
		VFSPath     string `json:"vfs_path"`
		StageFile   string `json:"stage_file"`
		Async       bool   `json:"async"`
		DeleteStage *bool  `json:"delete_stage"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "提交暂存参数非法")
		return
	}
	vfsPath := normalizeBrowserVFSPath(req.VFSPath)
	if vfsPath == "/" {
		writeJSONError(w, http.StatusBadRequest, "目标网盘路径不能为根目录")
		return
	}
	stageFile := strings.TrimSpace(req.StageFile)
	if stageFile == "" || !filepath.IsAbs(stageFile) {
		writeJSONError(w, http.StatusBadRequest, "stage_file 必须为绝对路径")
		return
	}
	fi, err := os.Stat(stageFile)
	if err != nil || fi.IsDir() {
		writeJSONError(w, http.StatusBadRequest, "暂存文件不存在或为目录")
		return
	}
	if s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "虚拟文件系统未就绪")
		return
	}
	binding, _, err := s.cfg.VFS.Resolve(vfsPath)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}
	if binding.Mount.ReadOnly {
		writeJSONError(w, http.StatusForbidden, "目标网盘当前为只读模式，拒绝写入")
		return
	}

	deleteStage := true
	if req.DeleteStage != nil {
		deleteStage = *req.DeleteStage
	}

	if req.Async {
		if s.cfg.Xfer == nil {
			writeJSONError(w, http.StatusServiceUnavailable, "后台传输队列未就绪")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		task, err := s.cfg.Xfer.EnqueueWithOptions(ctx, xfer.EnqueueOptions{
			AccountID: binding.Mount.AccountID,
			Direction: "upload",
			LocalPath: stageFile,
			VFSPath:   vfsPath,
		})
		if err != nil {
			writeAPIStatusError(w, err)
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]any{
			"ok":       true,
			"mode":     "async",
			"task_id":  task.ID,
			"vfs_path": vfsPath,
		})
		return
	}

	f, err := os.Open(stageFile)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "无法读取暂存文件")
		return
	}
	streamCtx, cancel := context.WithCancel(r.Context())
	defer cancel()

	wh, err := s.cfg.VFS.OpenWrite(streamCtx, vfsPath)
	if err != nil {
		_ = f.Close()
		writeAPIStatusError(w, err)
		return
	}
	idleR := guard.NewIdleTimeoutReadCloser(io.NopCloser(f), cancel, "local_mount_sync", 30*time.Second)
	buf := make([]byte, 256*1024)
	_, cpErr := io.CopyBuffer(wh, idleR, buf)
	_ = idleR.Close()
	_ = f.Close()
	if cpErr != nil {
		_ = wh.Close()
		writeAPIStatusError(w, cpErr)
		return
	}
	if err := wh.Close(); err != nil {
		writeAPIStatusError(w, err)
		return
	}
	if deleteStage {
		_ = os.Remove(stageFile)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"mode":     "sync",
		"vfs_path": vfsPath,
		"size":     fi.Size(),
	})
}
