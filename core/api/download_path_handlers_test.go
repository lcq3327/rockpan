package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
	"github.com/lcq3327/rockpan/core/xfer"
)

func TestDownloadPathSettingsAndEffectiveResolution(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	dbDir := filepath.Join(tmp, "rockpan-data")
	if err := os.MkdirAll(dbDir, 0o700); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(dbDir, "rockpan.db")
	st, err := store.Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	accID := "acc-dlpath-1"
	if err := st.SaveAccountWithCredential(ctx, store.Account{
		ID:            accID,
		Driver:        "Quark",
		Label:         "下载路径测试盘",
		PrimaryDriver: "Quark",
	}, store.Credential{
		AccountID: accID,
		Cipher:    []byte{1},
		Nonce:     []byte("123456789012"),
	}); err != nil {
		t.Fatal(err)
	}

	fake := fakedriver.New(accID, "Quark", nil)
	payload := []byte("hello-download-path-content")
	_ = fake.Put(ctx, "/", "doc.txt", bytes.NewReader(payload), int64(len(payload)), time.Now())
	_ = fake.Put(ctx, "/", "clip.mp4", bytes.NewReader(payload), int64(len(payload)), time.Now())

	v := vfs.New(vfs.Config{StagingDir: filepath.Join(tmp, "stage")})
	if err := v.Mount(store.Mount{ID: "mnt-dl", AccountID: accID, VFSPath: "/quark", Profile: "docs"}, fake); err != nil {
		t.Fatal(err)
	}

	eng := xfer.NewEngine(xfer.Config{
		Store:               st,
		VFS:                 v,
		MaxConcurrent:       2,
		IdleTimeout:         5 * time.Second,
		ChunkSize:           64 * 1024,
		MultiChunkThreshold: 100 * 1024 * 1024,
		Watchdog:            xfer.WatchdogConfig{Disabled: true},
	})
	if err := eng.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer eng.Close()

	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		VFS:        v,
		Xfer:       eng,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close(ctx)

	cli := &http.Client{}

	// 1. 未授权访问必须返回 401。
	unauthResp, err := cli.Get(srv.BaseURL() + "/api/settings/download-path")
	if err != nil {
		t.Fatal(err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("未授权 GET /api/settings/download-path 期望 401，实际=%d", unauthResp.StatusCode)
	}

	// 2. 初始状态为空且未开启「下载到上一次路径」。
	code, raw := doAuthedAPI(t, cli, srv, http.MethodGet, "/api/settings/download-path", nil)
	if code != http.StatusOK {
		t.Fatalf("初始 GET 失败: %d %s", code, string(raw))
	}
	var got DownloadPathSettingsDTO
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.DefaultDownloadDir != "" || got.UseLastDownloadDir || got.LastDownloadDir != "" || got.EffectiveDir != "" {
		t.Fatalf("初始下载路径配置应全空且关闭: %+v", got)
	}

	// 3. 非法路径必须被拦截。
	badFile := filepath.Join(tmp, "existing-file.txt")
	if err := os.WriteFile(badFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	badCases := []struct {
		name string
		dir  string
		want int
	}{
		{"traversal", tmp + string(os.PathSeparator) + ".." + string(os.PathSeparator) + "escape", http.StatusBadRequest},
		{"unc", `\\server\share\dl`, http.StatusForbidden},
		{"file", badFile, http.StatusBadRequest},
	}
	if runtime.GOOS == "windows" {
		badCases = append(badCases, struct {
			name string
			dir  string
			want int
		}{"relative", `downloads\sub`, http.StatusBadRequest})
	}
	for _, tc := range badCases {
		c, r := doAuthedAPI(t, cli, srv, http.MethodPost, "/api/settings/download-path", map[string]any{
			"default_download_dir": tc.dir,
		})
		if c != tc.want {
			t.Fatalf("非法路径 %s 期望 %d，实际 %d (%s)", tc.name, tc.want, c, string(r))
		}
	}

	// RockPan 自身数据目录必须拒绝 (403)。
	t.Setenv("LOCALAPPDATA", tmp)
	t.Setenv("XDG_CONFIG_HOME", tmp)
	protectedDir := filepath.Join(tmp, "RockPan")
	if runtime.GOOS != "windows" {
		protectedDir = filepath.Join(tmp, "rockpan")
	}
	if c, r := doAuthedAPI(t, cli, srv, http.MethodPost, "/api/settings/download-path", map[string]any{
		"default_download_dir": protectedDir,
	}); c != http.StatusForbidden {
		t.Fatalf("RockPan 内部目录 %q 应返回 403，实际 %d (%s)", protectedDir, c, string(r))
	}

	defaultDir := filepath.Join(tmp, "default-downloads")
	lastDir := filepath.Join(tmp, "last-downloads")
	_ = os.MkdirAll(defaultDir, 0o755)
	_ = os.MkdirAll(lastDir, 0o755)

	// 4. 规则组合测试：关闭 use_last -> 固定走 default。
	code, raw = doAuthedAPI(t, cli, srv, http.MethodPost, "/api/settings/download-path", map[string]any{
		"default_download_dir":  defaultDir,
		"use_last_download_dir": false,
	})
	if code != http.StatusOK {
		t.Fatalf("保存默认下载路径失败: %d %s", code, string(raw))
	}
	_ = json.Unmarshal(raw, &got)
	if got.EffectiveDir != defaultDir {
		t.Fatalf("期望 EffectiveDir=%q，实际=%q", defaultDir, got.EffectiveDir)
	}

	// 开启 use_last 但无 last_download_dir -> 回退到 defaultDir。
	code, raw = doAuthedAPI(t, cli, srv, http.MethodPost, "/api/settings/download-path", map[string]any{
		"use_last_download_dir": true,
	})
	if code != http.StatusOK {
		t.Fatalf("切换 use_last=true 失败: %d %s", code, string(raw))
	}
	_ = json.Unmarshal(raw, &got)
	if !got.UseLastDownloadDir || got.EffectiveDir != defaultDir {
		t.Fatalf("无上一次路径时应回退到默认路径 %q，实际=%+v", defaultDir, got)
	}

	// 5. 批量下载省略 target_local_dir -> 自动使用默认路径。
	code, raw = doAuthedAPI(t, cli, srv, http.MethodPost, "/api/xfer/batch", map[string]any{
		"account_id": accID,
		"direction":  "download",
		"vfs_paths":  []string{"/quark/doc.txt"},
	})
	if code != http.StatusOK {
		t.Fatalf("省略 target_local_dir 批量下载失败: %d %s", code, string(raw))
	}
	var batchResp struct {
		TargetLocalDir string           `json:"target_local_dir"`
		Tasks          []store.XferTask `json:"tasks"`
	}
	if err := json.Unmarshal(raw, &batchResp); err != nil {
		t.Fatal(err)
	}
	if batchResp.TargetLocalDir != defaultDir || len(batchResp.Tasks) != 1 || filepath.Dir(batchResp.Tasks[0].LocalPath) != defaultDir {
		t.Fatalf("期望批量下载落入默认目录 %q，实际=%+v", defaultDir, batchResp)
	}

	// 显式指定另一目录下载 -> 自动记录 last_download_dir。
	code, raw = doAuthedAPI(t, cli, srv, http.MethodPost, "/api/xfer/batch", map[string]any{
		"account_id":       accID,
		"direction":        "download",
		"vfs_paths":        []string{"/quark/doc.txt"},
		"target_local_dir": lastDir,
	})
	if code != http.StatusOK {
		t.Fatalf("显式指定目录下载失败: %d %s", code, string(raw))
	}

	code, raw = doAuthedAPI(t, cli, srv, http.MethodGet, "/api/settings/download-path", nil)
	if code != http.StatusOK {
		t.Fatal(code, string(raw))
	}
	_ = json.Unmarshal(raw, &got)
	if got.LastDownloadDir != lastDir || got.EffectiveDir != lastDir {
		t.Fatalf("开启 use_last 后应生效上一次目录 %q，实际=%+v", lastDir, got)
	}

	// use_last=true 且有 last_download_dir -> 省略 local_path 的 /api/xfer/tasks（含 sequential_play）走 lastDir。
	code, raw = doAuthedAPI(t, cli, srv, http.MethodPost, "/api/xfer/tasks", map[string]any{
		"account_id":      accID,
		"direction":       "download",
		"vfs_path":        "/quark/clip.mp4",
		"sequential_play": true,
	})
	if code != http.StatusOK {
		t.Fatalf("省略 local_path 边下边播失败: %d %s", code, string(raw))
	}
	var taskDTO XferTaskDTO
	if err := json.Unmarshal(raw, &taskDTO); err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(taskDTO.LocalPath) != lastDir || !taskDTO.SequentialPlay {
		t.Fatalf("期望边下边播落入上一次目录 %q，实际=%+v", lastDir, taskDTO)
	}

	// 关闭 use_last_download_dir -> 不受 lastDir 覆盖，重新固定使用 defaultDir。
	code, raw = doAuthedAPI(t, cli, srv, http.MethodPost, "/api/settings/download-path", map[string]any{
		"use_last_download_dir": false,
	})
	if code != http.StatusOK {
		t.Fatal(code, string(raw))
	}
	_ = json.Unmarshal(raw, &got)
	if got.EffectiveDir != defaultDir || got.LastDownloadDir != lastDir {
		t.Fatalf("关闭 use_last 应固定使用默认目录 %q 且保留 last=%q，实际=%+v", defaultDir, lastDir, got)
	}
	code, raw = doAuthedAPI(t, cli, srv, http.MethodPost, "/api/xfer/batch", map[string]any{
		"account_id": accID,
		"direction":  "download",
		"vfs_paths":  []string{"/quark/doc.txt"},
	})
	if code != http.StatusOK {
		t.Fatal(code, string(raw))
	}
	_ = json.Unmarshal(raw, &batchResp)
	if batchResp.TargetLocalDir != defaultDir {
		t.Fatalf("关闭 use_last 时批量下载应落入默认目录 %q，实际=%q", defaultDir, batchResp.TargetLocalDir)
	}

	// clear_last_download_dir -> 清空上一次路径记录并维持 defaultDir。
	code, raw = doAuthedAPI(t, cli, srv, http.MethodPost, "/api/settings/download-path", map[string]any{
		"use_last_download_dir":   true,
		"clear_last_download_dir": true,
	})
	if code != http.StatusOK {
		t.Fatal(code, string(raw))
	}
	_ = json.Unmarshal(raw, &got)
	if got.LastDownloadDir != "" || got.EffectiveDir != defaultDir {
		t.Fatalf("清除上次路径后应回退默认目录 %q，实际=%+v", defaultDir, got)
	}

	// 验证 PrefDownloadPathSettings 已持久化。
	prefRaw, pErr := st.GetPref(ctx, PrefDownloadPathSettings)
	if pErr != nil || prefRaw == "" {
		t.Fatalf("未持久化 PrefDownloadPathSettings: err=%v raw=%q", pErr, prefRaw)
	}
}
