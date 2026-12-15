package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/platform"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/vfs"
)

type browserTestPlatform struct {
	mu     sync.Mutex
	active []platform.ActiveMount
}

func (p *browserTestPlatform) PreflightCheck(context.Context) (platform.PreflightReport, error) {
	return platform.PreflightReport{OS: runtime.GOOS, Ready: true}, nil
}

func (p *browserTestPlatform) AvailableDriveLetters() ([]string, error) {
	return []string{"Z:"}, nil
}

func (p *browserTestPlatform) Mount(_ context.Context, req platform.MountRequest) (platform.ActiveMount, error) {
	return platform.ActiveMount{MountID: req.MountID, Letter: req.Letter, VFSPath: req.VFSPath}, nil
}

func (p *browserTestPlatform) Unmount(context.Context, string) error { return nil }
func (p *browserTestPlatform) UnmountAll(context.Context) error        { return nil }

func (p *browserTestPlatform) ListActiveMounts() []platform.ActiveMount {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]platform.ActiveMount, len(p.active))
	copy(out, p.active)
	return out
}

func (p *browserTestPlatform) setActive(list []platform.ActiveMount) {
	p.mu.Lock()
	p.active = append([]platform.ActiveMount(nil), list...)
	p.mu.Unlock()
}

func TestLocalFSListLargeDirFastFilterAndIncludeRoots(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()

	st, err := store.Open(ctx, filepath.Join(tmp, "fast_browser.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	v := vault.New(nil)
	env, err := v.InitNew("")
	if err != nil {
		t.Fatal(err)
	}
	_ = st.SaveVaultMeta(ctx, store.VaultMeta{
		HasMasterPwd: env.HasMasterPwd,
		WrappedDEK:   env.WrappedDEK,
		Nonce:        env.Nonce,
		Salt:         env.Salt,
	})

	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      v,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(ctx) })

	workDir := filepath.Join(tmp, "large_dir")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 25; i++ {
		if err := os.Mkdir(filepath.Join(workDir, fmt.Sprintf("folder_%02d", i)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 1000; i++ {
		if err := os.WriteFile(filepath.Join(workDir, fmt.Sprintf("file_%04d.bin", i)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// 敏感文件名和受保护目录的软链接测试。
	_ = os.WriteFile(filepath.Join(workDir, "vault.key"), []byte("k"), 0o600)
	_ = os.WriteFile(filepath.Join(workDir, "rockpan.db"), []byte("db"), 0o600)

	secretDir := filepath.Join(tmp, "custom_secret_target")
	_ = os.MkdirAll(secretDir, 0o755)
	secretKeyFile := filepath.Join(secretDir, "vault.key")
	_ = os.WriteFile(secretKeyFile, []byte("secret"), 0o600)
	t.Setenv("ROCKPAN_VAULT_KEY_FILE", secretDir)

	symlinkCreated := false
	if err := os.Symlink(secretDir, filepath.Join(workDir, "escaped_secret_dir")); err == nil {
		symlinkCreated = true
	}

	cli := &http.Client{}
	getLocal := func(rawQuery string) map[string]any {
		req, _ := http.NewRequest(http.MethodGet, srv.BaseURL()+"/api/fs/local-list?"+rawQuery, nil)
		req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
		req.Header.Set("X-RockPan-Client", "webview")
		resp, reqErr := cli.Do(req)
		if reqErr != nil {
			t.Fatal(reqErr)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("请求失败 %s: status=%d body=%s", rawQuery, resp.StatusCode, string(raw))
		}
		var doc map[string]any
		if uErr := json.Unmarshal(raw, &doc); uErr != nil {
			t.Fatal(uErr)
		}
		return doc
	}

	// 1. include_files=0&include_roots=0 精确仅返回 25 个目录，roots 为空，且拦截敏感软链与敏感文件。
	doc := getLocal("path=" + url.QueryEscape(workDir) + "&include_files=0&include_roots=0")
	rootsAny, _ := doc["roots"].([]any)
	if len(rootsAny) != 0 {
		t.Fatalf("include_roots=0 期望 roots 为空，实际=%d", len(rootsAny))
	}
	entriesAny, _ := doc["entries"].([]any)
	if len(entriesAny) != 25 {
		t.Fatalf("include_files=0 期望精确返回 25 个普通文件夹（symlinkCreated=%v），实际=%d", symlinkCreated, len(entriesAny))
	}
	for _, item := range entriesAny {
		m := item.(map[string]any)
		if isDir, _ := m["is_dir"].(bool); !isDir {
			t.Fatalf("include_files=0 不应返回非文件夹条目: %+v", m)
		}
	}

	// 2. include_files=1 应返回 25 个目录 + 1000 个文件 = 1025 项（排除 vault.key / rockpan.db / 受保护软链）。
	docFull := getLocal("path=" + url.QueryEscape(workDir) + "&include_files=1&include_roots=0")
	entriesFull, _ := docFull["entries"].([]any)
	if len(entriesFull) != 1025 {
		t.Fatalf("include_files=1 期望返回 1025 条有效记录，实际=%d", len(entriesFull))
	}
}

func TestLocalRootsActiveMountExclusionCacheAndRace(t *testing.T) {
	tmp := t.TempDir()

	vfsInst := vfs.New(vfs.Config{StagingDir: tmp})
	fk := fakedriver.New("acc-local-roots", "BaiduNetdisk", nil)
	if err := vfsInst.Mount(store.Mount{
		ID:        "mnt-z",
		AccountID: "acc-local-roots",
		VFSPath:   "/bd",
		Letter:    "Z:",
	}, fk); err != nil {
		t.Fatal(err)
	}

	plat := &browserTestPlatform{}
	plat.setActive([]platform.ActiveMount{
		{MountID: "mnt-r", Letter: "R:\\", VFSPath: "/c189"},
	})

	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		VFS:        vfsInst,
		Platform:   plat,
	})
	if err != nil {
		t.Fatal(err)
	}

	letters := srv.activeMountedDriveLetters()
	if !letters['R'] || !letters['Z'] {
		t.Fatalf("期望提取活动挂载盘符 R 与 Z，实际=%+v", letters)
	}

	// 并发验证缓存读取与强制刷新在 -race 下无数据竞争，且返回的是隔离拷贝。
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			res := srv.discoverLocalRootsCached(idx%4 == 0)
			for _, rt := range res {
				if runtime.GOOS == "windows" && strings.EqualFold(rt.Path, `R:\`) {
					t.Errorf("活动云盘挂载盘符 R:\\ 不应出现在本地快捷根列表中")
				}
				if runtime.GOOS == "windows" && strings.EqualFold(rt.Path, `Z:\`) {
					t.Errorf("VFS 活动云盘挂载盘符 Z:\\ 不应出现在本地快捷根列表中")
				}
			}
			if len(res) > 0 {
				res[0].Label = "mutated_by_caller"
			}
		}(g)
	}
	wg.Wait()

	cachedAgain := srv.discoverLocalRootsCached(false)
	if len(cachedAgain) > 0 && cachedAgain[0].Label == "mutated_by_caller" {
		t.Fatalf("discoverLocalRootsCached 必须返回浅拷贝而非共享底层切片")
	}

	// 验证刷新时间戳已记录且指纹匹配。
	srv.localRootsMu.Lock()
	at := srv.localRootsAt
	key := srv.localRootsKey
	srv.localRootsMu.Unlock()
	if at.IsZero() || key != "RZ" {
		t.Fatalf("期望缓存指纹为 RZ 且时间戳有效，实际 key=%q at=%v", key, at)
	}
	_ = time.Now()
}

func TestDiscoverAndroidQuickRoots(t *testing.T) {
	storageRoot := t.TempDir()
	appDL := filepath.Join(t.TempDir(), "rockpan-dl")

	mustDirs := []string{
		filepath.Join(storageRoot, "DCIM", "Camera"),
		filepath.Join(storageRoot, "Pictures"),
		filepath.Join(storageRoot, "Download"),
		filepath.Join(storageRoot, "Documents"),
		appDL,
	}
	for _, d := range mustDirs {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	roots := discoverAndroidQuickRoots(storageRoot, appDL)
	if len(roots) != 7 {
		t.Fatalf("期望发现 7 个去重目录（含 DCIM 与共享存储根），实际=%+v", roots)
	}
	if roots[0].Label != "手机相册 (DCIM/Camera)" || roots[0].Category != "image" {
		t.Fatalf("首项应为手机相册且分类为 image，实际=%+v", roots[0])
	}
	if roots[len(roots)-1].Label != "RockPan 应用下载目录" || roots[len(roots)-1].Category != "downloads" {
		t.Fatalf("末项应为 RockPan 应用下载目录，实际=%+v", roots[len(roots)-1])
	}

	// 验证缺失目录不会被加入，且与 storageRoot 重复的 appDownloadsDir 会被去重。
	partialRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(partialRoot, "Download"), 0o755); err != nil {
		t.Fatal(err)
	}
	partialRoots := discoverAndroidQuickRoots(partialRoot, partialRoot)
	if len(partialRoots) != 2 {
		t.Fatalf("缺失 DCIM/Pictures/Documents 时应仅返回 Download 与共享存储根（去重后 2 项），实际=%+v", partialRoots)
	}
	if partialRoots[0].Label != "系统下载 (Download)" || partialRoots[1].Label != "共享存储 (/storage/emulated/0)" {
		t.Fatalf("顺序与去重结果不符合预期: %+v", partialRoots)
	}
}
