package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/baidu"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/driver/gdrive"
	"github.com/lcq3327/rockpan/core/driver/quarkuc"
	"github.com/lcq3327/rockpan/core/gw"
	"github.com/lcq3327/rockpan/core/platform"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/vfs"
)

type renameRecord struct {
	letter string
	label  string
}

type fakeVolumeMountPlatform struct {
	*fakeMountPlatform
	unmountCount atomic.Int32
	mountCount   atomic.Int32
	renamesMu    sync.Mutex
	renames      []renameRecord
}

func newFakeVolumeMountPlatform() *fakeVolumeMountPlatform {
	return &fakeVolumeMountPlatform{
		fakeMountPlatform: newFakeMountPlatform(),
	}
}

func (p *fakeVolumeMountPlatform) Mount(ctx context.Context, req platform.MountRequest) (platform.ActiveMount, error) {
	p.mountCount.Add(1)
	return p.fakeMountPlatform.Mount(ctx, req)
}

func (p *fakeVolumeMountPlatform) Unmount(ctx context.Context, letter string) error {
	p.unmountCount.Add(1)
	return p.fakeMountPlatform.Unmount(ctx, letter)
}

func (p *fakeVolumeMountPlatform) RenameVolume(_ context.Context, letter, newLabel string) error {
	p.renamesMu.Lock()
	p.renames = append(p.renames, renameRecord{letter: letter, label: newLabel})
	p.renamesMu.Unlock()
	return nil
}

func (p *fakeVolumeMountPlatform) RenameRecords() []renameRecord {
	p.renamesMu.Lock()
	defer p.renamesMu.Unlock()
	out := make([]renameRecord, len(p.renames))
	copy(out, p.renames)
	return out
}

func setupProxyTestEnv(t *testing.T) (
	ctx context.Context,
	tmp string,
	dbPath string,
	st *store.Store,
	vl *vault.Vault,
	mgr *driver.Manager,
	v *vfs.VFS,
	plat *fakeVolumeMountPlatform,
	srv *Server,
) {
	t.Helper()
	baidu.Register()
	gdrive.Register()
	quarkuc.Register()

	ctx = context.Background()
	tmp = t.TempDir()
	dbPath = filepath.Join(tmp, "proxy_api.db")

	var err error
	st, err = store.Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	sealer, _ := vault.NewMemorySealer()
	vl = vault.New(sealer)
	env, err := vl.InitNew("")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveVaultMeta(ctx, store.VaultMeta{
		HasMasterPwd: env.HasMasterPwd,
		WrappedDEK:   env.WrappedDEK,
		Nonce:        env.Nonce,
		Salt:         env.Salt,
	}); err != nil {
		t.Fatal(err)
	}

	mgr, err = driver.NewManager(driver.ManagerConfig{
		DataDir: tmp,
		TempDir: tmp,
		Store:   st,
		Vault:   vl,
	})
	if err != nil {
		t.Fatal(err)
	}

	v = vfs.New(vfs.Config{StagingDir: filepath.Join(tmp, "staging")})
	gwSrv, err := gw.NewServer(gw.Config{ListenAddr: "127.0.0.1:0", VFS: v})
	if err != nil {
		t.Fatal(err)
	}
	if err := gwSrv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = gwSrv.Close(ctx) })

	plat = newFakeVolumeMountPlatform()
	srv, err = NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      vl,
		DriverMgr:  mgr,
		VFS:        v,
		Gateway:    gwSrv,
		Platform:   plat,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(ctx) })
	return ctx, tmp, dbPath, st, vl, mgr, v, plat, srv
}

func seedTestAccount(t *testing.T, ctx context.Context, st *store.Store, vl *vault.Vault, id, drvName, label, proxy string) {
	t.Helper()
	c, n, err := vl.SealCredential(id, []byte(`{"refresh_token":"1//test-token"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveAccountWithCredential(ctx, store.Account{
		ID:            id,
		Driver:        drvName,
		Label:         label,
		Proxy:         proxy,
		PrimaryDriver: drvName,
		Status:        "ok",
	}, store.Credential{
		AccountID: id,
		Cipher:    c,
		Nonce:     n,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestProxySettingsAuthVaultSealAndRoutingIsolation(t *testing.T) {
	ctx, _, dbPath, st, vl, mgr, v, _, srv := setupProxyTestEnv(t)

	var (
		globalHits atomic.Int32
		customHits atomic.Int32
		directHits atomic.Int32
		lastAuth   atomic.Value
	)
	globalProxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		globalHits.Add(1)
		lastAuth.Store(r.Header.Get("Proxy-Authorization"))
		w.WriteHeader(http.StatusNoContent)
	}))
	defer globalProxySrv.Close()

	customProxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		customHits.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer customProxySrv.Close()

	directTargetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		directHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer directTargetSrv.Close()

	seedTestAccount(t, ctx, st, vl, "acc-gd", "GoogleDrive", "我的谷歌盘", "")
	seedTestAccount(t, ctx, st, vl, "acc-bd", "BaiduNetdisk", "我的百度盘", "")
	seedTestAccount(t, ctx, st, vl, "acc-cust", "Quark", "独立代理夸克", customProxySrv.URL)

	// 预先激活 acc-gd 挂入 VFS，验证保存全局代理后不断开挂载即可生效；acc-bd 留空测试缓存清理。
	fakeGD := fakedriver.New("acc-gd", "GoogleDrive", nil)
	mgr.RegisterCustomDriver("acc-gd", fakeGD)
	if err := v.Mount(store.Mount{
		ID:        "mnt-gd",
		AccountID: "acc-gd",
		VFSPath:   "/gd",
		Profile:   vfs.ProfileStream,
	}, fakeGD); err != nil {
		t.Fatal(err)
	}

	cli := &http.Client{Timeout: 10 * time.Second}

	// 1. 未鉴权请求必须 401。
	unauthResp, err := cli.Get(srv.BaseURL() + "/api/settings/proxy")
	if err != nil {
		t.Fatal(err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("未鉴权访问 /api/settings/proxy 期望 401，实际=%d", unauthResp.StatusCode)
	}

	// 2. 初始态配置校验。
	code, raw := doAuthedAPI(t, cli, srv, http.MethodGet, "/api/settings/proxy", nil)
	if code != http.StatusOK {
		t.Fatalf("GET /api/settings/proxy 失败: %d %s", code, string(raw))
	}
	var initDTO GlobalProxySettingsDTO
	_ = json.Unmarshal(raw, &initDTO)
	if initDTO.Enabled || initDTO.Type != "http" || len(initDTO.Drives) != 3 {
		t.Fatalf("初始全局代理配置异常: %+v", initDTO)
	}

	// 3. 参数校验拦截。
	for _, badBody := range []map[string]any{
		{"enabled": true, "type": "ftp", "host": "127.0.0.1", "port": 7890},
		{"enabled": true, "type": "http", "host": "", "port": 7890},
		{"enabled": true, "type": "http", "host": "127.0.0.1", "port": 70000},
		{"enabled": true, "type": "http", "host": "127.0.0.1", "port": 7890, "drive_modes": map[string]string{"acc-bd": "custom"}},
	} {
		bCode, _ := doAuthedAPI(t, cli, srv, http.MethodPost, "/api/settings/proxy", badBody)
		if bCode != http.StatusBadRequest {
			t.Fatalf("非法参数期望 400，实际=%d body=%v", bCode, badBody)
		}
	}

	// 4. 开启全局代理并加密封存可选认证口令，仅指定 acc-gd 走全局代理。
	gu, _ := url.Parse(globalProxySrv.URL)
	gPort, _ := strconv.Atoi(gu.Port())
	authPassPlain := "s802-super-proxy-passphrase"

	code, raw = doAuthedAPI(t, cli, srv, http.MethodPost, "/api/settings/proxy", map[string]any{
		"enabled":           true,
		"type":              "http",
		"host":              gu.Hostname(),
		"port":              gPort,
		"username":          "alice",
		"auth_pass":         authPassPlain,
		"proxied_drive_ids": []string{"acc-gd"},
	})
	if code != http.StatusOK {
		t.Fatalf("POST /api/settings/proxy 失败: %d %s", code, string(raw))
	}
	if strings.Contains(string(raw), authPassPlain) {
		t.Fatalf("代理设置响应泄漏明文认证口令: %s", string(raw))
	}
	var savedDTO GlobalProxySettingsDTO
	_ = json.Unmarshal(raw, &savedDTO)
	if !savedDTO.Enabled || !savedDTO.HasAuthPass || !strings.Contains(savedDTO.EffectiveURL, "alice:xxxxx@") {
		t.Fatalf("保存后返回 DTO 脱敏或字段异常: %+v", savedDTO)
	}

	// 验证 SQLite pref 零明文且 Vault AAD="proxy:global" 可解密还原口令。
	dbBytes, _ := os.ReadFile(dbPath)
	if bytes.Contains(dbBytes, []byte(authPassPlain)) {
		t.Fatal("严重安全事故：SQLite 数据库文件中检出明文代理认证口令！")
	}
	prefRaw, err := st.GetPref(ctx, PrefNetworkProxy)
	if err != nil || strings.Contains(prefRaw, authPassPlain) {
		t.Fatalf("pref 读取失败或含明文口令: err=%v raw=%s", err, prefRaw)
	}
	env, err := driver.LoadNetworkProxyEnvelope(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	unsealedURL, _, err := driver.UnsealGlobalProxyURL(env, vl)
	if err != nil || !strings.Contains(unsealedURL, authPassPlain) {
		t.Fatalf("Vault 解封全局代理口令失败: err=%v url=%q", err, unsealedURL)
	}

	// 验证 domainFallbacks 已同步注册 googleapis.com。
	pt := mgr.Transport()
	if !strings.Contains(pt.DomainFallbacks()["googleapis.com"], authPassPlain) {
		t.Fatalf("保存后 domainFallbacks 未生效: %v", pt.DomainFallbacks())
	}

	// 5. 并发验证流量隔离：acc-gd 走全局代理（带 Basic 头），acc-bd 直连，acc-cust 走独立代理。
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 5; j++ {
				rGD := driver.WithAccountRoute(ctx, driver.AccountRoute{AccountID: "acc-gd", DriverName: "GoogleDrive"})
				reqGD, _ := http.NewRequestWithContext(rGD, http.MethodGet, "http://www.googleapis.com/drive/v3/files", nil)
				resp1, err := pt.RoundTrip(reqGD)
				if err != nil {
					t.Errorf("acc-gd 请求失败: %v", err)
					return
				}
				_ = resp1.Body.Close()

				rBD := driver.WithAccountRoute(ctx, driver.AccountRoute{AccountID: "acc-bd", DriverName: "BaiduNetdisk"})
				reqBD, _ := http.NewRequestWithContext(rBD, http.MethodGet, directTargetSrv.URL+"/bd", nil)
				resp2, err := pt.RoundTrip(reqBD)
				if err != nil {
					t.Errorf("acc-bd 直连失败: %v", err)
					return
				}
				_ = resp2.Body.Close()

				rCust := driver.WithAccountRoute(ctx, driver.AccountRoute{AccountID: "acc-cust", DriverName: "Quark"})
				reqCust, _ := http.NewRequestWithContext(rCust, http.MethodGet, "http://example.com/quark", nil)
				resp3, err := pt.RoundTrip(reqCust)
				if err != nil {
					t.Errorf("acc-cust 代理失败: %v", err)
					return
				}
				_ = resp3.Body.Close()
			}
		}()
	}
	wg.Wait()

	if globalHits.Load() != 20 || directHits.Load() != 20 || customHits.Load() != 20 {
		t.Fatalf("并发分流计数异常: global=%d direct=%d custom=%d", globalHits.Load(), directHits.Load(), customHits.Load())
	}
	wantBasic := "Basic " + base64.StdEncoding.EncodeToString([]byte("alice:"+authPassPlain))
	if gotAuth, _ := lastAuth.Load().(string); gotAuth != wantBasic {
		t.Fatalf("全局代理认证头不匹配: want=%q got=%q", wantBasic, gotAuth)
	}

	// 6. 留空 auth_pass 重新保存，验证原密文口令沿用不丢失。
	code, raw = doAuthedAPI(t, cli, srv, http.MethodPost, "/api/settings/proxy", map[string]any{
		"enabled":           true,
		"type":              "http",
		"host":              gu.Hostname(),
		"port":              gPort,
		"username":          "alice",
		"proxied_drive_ids": []string{"acc-gd"},
	})
	if code != http.StatusOK {
		t.Fatalf("留空 auth_pass 保存失败: %d %s", code, string(raw))
	}
	var keptDTO GlobalProxySettingsDTO
	_ = json.Unmarshal(raw, &keptDTO)
	if !keptDTO.HasAuthPass {
		t.Fatalf("留空 auth_pass 时应保留已加密口令")
	}

	// 7. 关停全局代理 + clear_auth_pass -> domainFallbacks 即刻清空，acc-gd 直连且不命中旧代理，acc-cust 仍走自定义代理。
	code, raw = doAuthedAPI(t, cli, srv, http.MethodPost, "/api/settings/proxy", map[string]any{
		"enabled":         false,
		"type":            "http",
		"host":            gu.Hostname(),
		"port":            gPort,
		"username":        "",
		"clear_auth_pass": true,
	})
	if code != http.StatusOK {
		t.Fatalf("关停全局代理失败: %d %s", code, string(raw))
	}
	var offDTO GlobalProxySettingsDTO
	_ = json.Unmarshal(raw, &offDTO)
	if offDTO.Enabled || offDTO.HasAuthPass || offDTO.EffectiveURL != "" {
		t.Fatalf("关停并清空口令后响应状态异常: %+v", offDTO)
	}
	if len(pt.DomainFallbacks()) != 0 {
		t.Fatalf("关停全局代理后 googleapis.com 兜底代理未清空: %v", pt.DomainFallbacks())
	}

	afterGD := driver.WithAccountRoute(ctx, driver.AccountRoute{AccountID: "acc-gd", DriverName: "GoogleDrive"})
	reqAfter, _ := http.NewRequestWithContext(afterGD, http.MethodGet, directTargetSrv.URL+"/gd-direct", nil)
	if resp, err := pt.RoundTrip(reqAfter); err != nil {
		t.Fatalf("关停代理后 acc-gd 直连失败: %v", err)
	} else {
		_ = resp.Body.Close()
	}
	if globalHits.Load() != 20 || directHits.Load() != 21 {
		t.Fatalf("关停代理后 acc-gd 未即时切回直连: global=%d direct=%d", globalHits.Load(), directHits.Load())
	}
}

func TestDriveSettingsProxyModeAndLiveVolumeName(t *testing.T) {
	ctx, _, _, st, vl, mgr, _, plat, srv := setupProxyTestEnv(t)

	seedTestAccount(t, ctx, st, vl, "acc-gd", "GoogleDrive", "我的谷歌盘", "")
	seedTestAccount(t, ctx, st, vl, "acc-bd", "BaiduNetdisk", "我的百度盘", "")
	mgr.RegisterCustomDriver("acc-gd", fakedriver.New("acc-gd", "GoogleDrive", nil))
	mgr.RegisterCustomDriver("acc-bd", fakedriver.New("acc-bd", "BaiduNetdisk", nil))

	cli := &http.Client{Timeout: 10 * time.Second}

	// 保存带认证的全局代理，初始两盘均直连。
	code, _ := doAuthedAPI(t, cli, srv, http.MethodPost, "/api/settings/proxy", map[string]any{
		"enabled":   true,
		"type":      "http",
		"host":      "127.0.0.1",
		"port":      7897,
		"username":  "bob",
		"auth_pass": "secret-drive-pass",
	})
	if code != http.StatusOK {
		t.Fatalf("保存全局代理失败: %d", code)
	}

	// 挂载 acc-gd 至盘符 Z:。
	mCode, mRaw := doAuthedAPI(t, cli, srv, http.MethodPost, "/api/drives/acc-gd/mount", map[string]any{"enable": true})
	if mCode != http.StatusOK || !strings.Contains(string(mRaw), `"letter":"Z:"`) {
		t.Fatalf("挂载 acc-gd 失败: %d %s", mCode, string(mRaw))
	}
	beforeUnmounts := plat.unmountCount.Load()
	beforeMounts := plat.mountCount.Load()

	// 1. 仅修改本地挂载盘显示名称 -> 触发 VolumeRenamer.RenameVolume 且零卸载/零重挂。
	vCode, vRaw := doAuthedAPI(t, cli, srv, http.MethodPatch, "/api/drives/acc-gd/settings", map[string]any{
		"volume_name": "谷歌工作盘",
	})
	if vCode != http.StatusOK || !strings.Contains(string(vRaw), `"volume_name":"谷歌工作盘"`) {
		t.Fatalf("修改 volume_name 失败: %d %s", vCode, string(vRaw))
	}
	if plat.unmountCount.Load() != beforeUnmounts || plat.mountCount.Load() != beforeMounts {
		t.Fatalf("修改 volume_name 不应触发卸载重挂: unmounts=%d->%d mounts=%d->%d",
			beforeUnmounts, plat.unmountCount.Load(), beforeMounts, plat.mountCount.Load())
	}
	recs := plat.RenameRecords()
	if len(recs) != 1 || recs[0].letter != "Z:" || recs[0].label != "谷歌工作盘" {
		t.Fatalf("VolumeRenamer 调用记录异常: %+v", recs)
	}

	// 2. 使用未挂载盘 acc-bd 验证单盘代理路由校验与三态切换（保持纯离线单测，不触发真实网盘 Init 请求）。
	// 无自定义代理地址切入 custom 模式应拦截 400。
	badCode, _ := doAuthedAPI(t, cli, srv, http.MethodPatch, "/api/drives/acc-bd/settings", map[string]any{
		"proxy_mode": "custom",
	})
	if badCode != http.StatusBadRequest {
		t.Fatalf("无自定义代理地址切换 custom 期望 400，实际=%d", badCode)
	}

	// 3. 单盘三态切换：direct -> global -> custom -> direct。
	gCode, gRaw := doAuthedAPI(t, cli, srv, http.MethodPatch, "/api/drives/acc-bd/settings", map[string]any{
		"proxy_mode": "global",
	})
	if gCode != http.StatusOK {
		t.Fatalf("切换 global 模式失败: %d %s", gCode, string(gRaw))
	}
	var gPatchRes struct {
		OK    bool           `json:"ok"`
		Drive DriveEntityDTO `json:"drive"`
	}
	_ = json.Unmarshal(gRaw, &gPatchRes)
	if gPatchRes.Drive.ProxyMode != ProxyModeGlobal || !strings.Contains(gPatchRes.Drive.EffectiveProxy, "http://bob:xxxxx@127.0.0.1:7897") {
		t.Fatalf("切换 global 模式后 DTO 异常: %+v", gPatchRes.Drive)
	}

	cCode, cRaw := doAuthedAPI(t, cli, srv, http.MethodPatch, "/api/drives/acc-bd/settings", map[string]any{
		"proxy_mode": "custom",
		"proxy":      "socks5://127.0.0.1:10808",
	})
	if cCode != http.StatusOK {
		t.Fatalf("切换 custom 模式失败: %d %s", cCode, string(cRaw))
	}
	var cPatchRes struct {
		OK    bool           `json:"ok"`
		Drive DriveEntityDTO `json:"drive"`
	}
	_ = json.Unmarshal(cRaw, &cPatchRes)
	if cPatchRes.Drive.ProxyMode != ProxyModeCustom || cPatchRes.Drive.EffectiveProxy != "socks5://127.0.0.1:10808" {
		t.Fatalf("切换 custom 模式后 DTO 异常: %+v", cPatchRes.Drive)
	}

	dCode, dRaw := doAuthedAPI(t, cli, srv, http.MethodPatch, "/api/drives/acc-bd/settings", map[string]any{
		"proxy_mode": "direct",
	})
	if dCode != http.StatusOK {
		t.Fatalf("切回 direct 模式失败: %d %s", dCode, string(dRaw))
	}
	var dPatchRes struct {
		OK    bool           `json:"ok"`
		Drive DriveEntityDTO `json:"drive"`
	}
	_ = json.Unmarshal(dRaw, &dPatchRes)
	if dPatchRes.Drive.ProxyMode != ProxyModeDirect || dPatchRes.Drive.EffectiveProxy != "" {
		t.Fatalf("切回 direct 模式后 DTO 异常: %+v", dPatchRes.Drive)
	}
}

func TestResolveEffectiveLoginProxy(t *testing.T) {
	ctx, _, _, st, vl, _, _, _, srv := setupProxyTestEnv(t)
	cli := &http.Client{Timeout: 10 * time.Second}

	// 保存带认证口令的全局代理。
	code, _ := doAuthedAPI(t, cli, srv, http.MethodPost, "/api/settings/proxy", map[string]any{
		"enabled":   true,
		"type":      "socks5h",
		"host":      "127.0.0.1",
		"port":      10808,
		"username":  "loginu",
		"auth_pass": "loginpass-123",
	})
	if code != http.StatusOK {
		t.Fatalf("保存全局代理失败: %d", code)
	}

	boolPtr := func(b bool) *bool { return &b }

	// 1. use_proxy=false 强制直连（即使填了 explicitProxy）。
	if p, d := srv.resolveEffectiveLoginProxy(ctx, "GoogleDrive", "http://127.0.0.1:7890", boolPtr(false)); p != "" || !d {
		t.Fatalf("use_proxy=false 期望 (\"\", true)，实际=(%q, %v)", p, d)
	}

	// 2. 显式代理优先。
	if p, d := srv.resolveEffectiveLoginProxy(ctx, "GoogleDrive", "http://127.0.0.1:7890", boolPtr(true)); p != "http://127.0.0.1:7890" || d {
		t.Fatalf("显式代理期望保留，实际=(%q, %v)", p, d)
	}

	// 3. use_proxy=true 且未填显式代理 -> 继承全局代理（含解封口令）。
	p, d := srv.resolveEffectiveLoginProxy(ctx, "BaiduNetdisk", "", boolPtr(true))
	if d || !strings.Contains(p, "socks5h://loginu:loginpass-123@127.0.0.1:10808") {
		t.Fatalf("use_proxy=true 期望继承全局代理，实际=(%q, %v)", p, d)
	}

	// 4. use_proxy=nil 时：GoogleDrive 自动借用全局代理，国内盘保持直连。
	pGD, dGD := srv.resolveEffectiveLoginProxy(ctx, "GoogleDrive", "", nil)
	if dGD || !strings.Contains(pGD, "127.0.0.1:10808") {
		t.Fatalf("GoogleDrive use_proxy=nil 期望命中全局代理，实际=(%q, %v)", pGD, dGD)
	}
	pBD, dBD := srv.resolveEffectiveLoginProxy(ctx, "BaiduNetdisk", "", nil)
	if pBD != "" || !dBD {
		t.Fatalf("BaiduNetdisk use_proxy=nil 期望强制直连，实际=(%q, %v)", pBD, dBD)
	}

	// 5. 关停全局代理后回退无代理。
	_ = st.SetPref(ctx, PrefNetworkProxy, `{"enabled":false,"type":"http","host":"127.0.0.1","port":7890}`)
	if pOff, dOff := srv.resolveEffectiveLoginProxy(ctx, "GoogleDrive", "", nil); pOff != "" || dOff {
		t.Fatalf("关闭全局代理后期望 (\"\", false)，实际=(%q, %v)", pOff, dOff)
	}
	_ = vl
}

func TestProxyTestEndpointOffline(t *testing.T) {
	_, _, _, _, _, _, _, _, srv := setupProxyTestEnv(t)
	cli := &http.Client{Timeout: 15 * time.Second}

	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer targetSrv.Close()

	var (
		requireAuth atomic.Bool
		sawAuth     atomic.Value
	)
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawAuth.Store(r.Header.Get("Proxy-Authorization"))
		if requireAuth.Load() && r.Header.Get("Proxy-Authorization") == "" {
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer proxySrv.Close()

	pu, _ := url.Parse(proxySrv.URL)
	pPort, _ := strconv.Atoi(pu.Port())

	// 1. 先保存带认证口令的全局代理，再在测试接口省略 auth_pass 自动复用 Vault 口令。
	saveCode, _ := doAuthedAPI(t, cli, srv, http.MethodPost, "/api/settings/proxy", map[string]any{
		"enabled":   false,
		"type":      "http",
		"host":      pu.Hostname(),
		"port":      pPort,
		"username":  "probeuser",
		"auth_pass": "vault-sealed-probe-pass",
	})
	if saveCode != http.StatusOK {
		t.Fatalf("保存待测全局代理失败: %d", saveCode)
	}

	code, raw := doAuthedAPI(t, cli, srv, http.MethodPost, "/api/settings/proxy/test", map[string]any{
		"type":       "http",
		"host":       pu.Hostname(),
		"port":       pPort,
		"username":   "probeuser",
		"target_url": targetSrv.URL + "/generate_204",
	})
	if code != http.StatusOK {
		t.Fatalf("代理连通测试接口返回错误码: %d %s", code, string(raw))
	}
	var testRes ProxyTestResponse
	_ = json.Unmarshal(raw, &testRes)
	if !testRes.Reachable || testRes.StatusCode != http.StatusNoContent {
		t.Fatalf("期望代理测试可达，实际=%+v", testRes)
	}
	wantHdr := "Basic " + base64.StdEncoding.EncodeToString([]byte("probeuser:vault-sealed-probe-pass"))
	if gotHdr, _ := sawAuth.Load().(string); gotHdr != wantHdr {
		t.Fatalf("探测请求未复用 Vault 封存口令: want=%q got=%q", wantHdr, gotHdr)
	}

	// 2. 代理返回 407 -> 返回 Reachable=false, StatusCode=407。
	requireAuth.Store(true)
	code, raw = doAuthedAPI(t, cli, srv, http.MethodPost, "/api/settings/proxy/test", map[string]any{
		"proxy_url":  proxySrv.URL,
		"target_url": targetSrv.URL,
	})
	if code != http.StatusOK {
		t.Fatalf("407 场景接口应返回 200 JSON 结果: %d %s", code, string(raw))
	}
	_ = json.Unmarshal(raw, &testRes)
	if testRes.Reachable || testRes.StatusCode != http.StatusProxyAuthRequired {
		t.Fatalf("407 响应解析异常: %+v", testRes)
	}

	// 3. 连接失败场景（空监听后立即关闭的死端口 + 内联密码），校验 Reachable=false 且零明文口令泄漏。
	deadLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	deadAddr := deadLn.Addr().String()
	_ = deadLn.Close()

	inlineSecret := "inline-dead-port-secret-999"
	code, raw = doAuthedAPI(t, cli, srv, http.MethodPost, "/api/settings/proxy/test", map[string]any{
		"proxy_url":  "http://tester:" + inlineSecret + "@" + deadAddr,
		"target_url": targetSrv.URL,
	})
	if code != http.StatusOK {
		t.Fatalf("不可达代理测试接口异常: %d %s", code, string(raw))
	}
	if strings.Contains(string(raw), inlineSecret) {
		t.Fatalf("代理失败响应泄漏明文认证口令: %s", string(raw))
	}
	_ = json.Unmarshal(raw, &testRes)
	if testRes.Reachable {
		t.Fatalf("死端口代理不应报告可达: %+v", testRes)
	}

	// 4. SSRF 云元数据探测必须被 PolicyTransport 拦截为 403，非法协议返回 400。
	ssrfCode, _ := doAuthedAPI(t, cli, srv, http.MethodPost, "/api/settings/proxy/test", map[string]any{
		"proxy_url":  proxySrv.URL,
		"target_url": "http://169.254.169.254/latest/meta-data/",
	})
	if ssrfCode != http.StatusForbidden {
		t.Fatalf("SSRF 元数据探测期望 403，实际=%d", ssrfCode)
	}

	badProtoCode, _ := doAuthedAPI(t, cli, srv, http.MethodPost, "/api/settings/proxy/test", map[string]any{
		"proxy_url":  "ftp://127.0.0.1:21",
		"target_url": targetSrv.URL,
	})
	if badProtoCode != http.StatusBadRequest {
		t.Fatalf("非法代理协议期望 400，实际=%d", badProtoCode)
	}
}
