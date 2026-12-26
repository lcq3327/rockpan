//go:build windows

package windows

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/gw"
	"github.com/lcq3327/rockpan/core/platform"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
	"golang.org/x/sys/windows/registry"
)

func TestPreflightAndDriveLetters(t *testing.T) {
	mgr := New()
	rep, err := mgr.PreflightCheck(context.Background())
	if err != nil {
		t.Fatalf("PreflightCheck 失败: %v", err)
	}
	if rep.OS != "windows" || len(rep.Items) < 5 {
		t.Fatalf("预检报告异常: %+v", rep)
	}
	t.Logf("Preflight Ready=%v Elevated=%v WinFsp=%v Items=%d", rep.Ready, rep.IsElevated, rep.WinFspInstalled, len(rep.Items))

	free, err := mgr.AvailableDriveLetters()
	if err != nil || len(free) == 0 {
		t.Fatalf("AvailableDriveLetters 异常: free=%v err=%v", free, err)
	}
	if _, err := platform.NormalizeDriveLetter("C:"); err == nil {
		t.Fatalf("系统盘 C: 应被拒绝作为挂载目标")
	}
}

// TestLiveDriveMountReadAndUnmount 在宿主机真实挂载空闲盘符，读取虚拟网盘文件并干净卸载。
func TestLiveDriveMountReadAndUnmount(t *testing.T) {
	ctx := context.Background()
	mgr := New()
	rep, err := mgr.PreflightCheck(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Ready {
		t.Skipf("当前宿主机 WebClient 预检未就绪，跳过实盘挂载测试: %+v", rep)
	}
	free, err := mgr.AvailableDriveLetters()
	if err != nil || len(free) == 0 {
		t.Skip("无空闲盘符可供测试")
	}
	letter := free[0]

	v := vfs.New(vfs.Config{StagingDir: t.TempDir()})
	fake := fakedriver.New("acc-win", "139Yun", nil)
	now := time.Now()
	_ = fake.Put(ctx, "/", "hello_rockpan.txt", bytes.NewReader([]byte("mounted-ok")), 10, now)
	_ = fake.Put(ctx, "/", "文档:测试?.md", bytes.NewReader([]byte("# note")), 6, now)

	if err := v.Mount(store.Mount{
		ID:        "m-win",
		AccountID: "acc-win",
		VFSPath:   "/yun139",
		Letter:    letter,
		Profile:   "stream",
	}, fake); err != nil {
		t.Fatal(err)
	}

	srv, err := gw.NewServer(gw.Config{
		ListenAddr: "127.0.0.1:0",
		VFS:        v,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close(ctx)

	user, key := srv.Credentials()
	mountTok := srv.MountToken()
	const initialLabel = "实盘中文测试 - A1B2"
	act, err := mgr.Mount(ctx, platform.MountRequest{
		MountID:    "m-win",
		Letter:     letter,
		GatewayURL: srv.BaseURL(),
		VFSPath:    "/yun139",
		Username:   user,
		AuthKey:    key,
		MountToken: mountTok,
		VolumeName: initialLabel,
	})
	if err != nil {
		// 若宿主机 WebClient 服务尚未由管理员首次启动或被策略拦截，记录原因并跳过实机挂载断言。
		t.Skipf("宿主机 WNet 盘符映射未唤醒 WebClient 服务（%v）", err)
	}
	defer func() {
		_ = mgr.UnmountAll(ctx)
	}()
	if mountTok != "" && strings.Contains(act.RemoteUNC, mountTok) {
		t.Fatalf("ActiveMount.RemoteUNC 绝不应包含能力令牌: %q", act.RemoteUNC)
	}

	readShellDisplayName := func(drvLetter string) string {
		outFile := filepath.Join(t.TempDir(), "shell_name.txt")
		script := fmt.Sprintf(`$s = New-Object -ComObject Shell.Application; $n = $s.NameSpace('%s\'); $txt = if ($n) { $n.Self.Name } else { '' }; [System.IO.File]::WriteAllText('%s', $txt, (New-Object System.Text.UTF8Encoding($false)))`,
			drvLetter, strings.ReplaceAll(outFile, `'`, `''`))
		if out, pErr := exec.Command("powershell.exe", "-NoProfile", "-Command", script).CombinedOutput(); pErr != nil {
			t.Fatalf("读取 Shell.Application 盘符显示名失败: %v out=%s", pErr, string(out))
		}
		b, rErr := os.ReadFile(outFile)
		if rErr != nil {
			t.Fatalf("读取 Shell 显示名输出文件失败: %v", rErr)
		}
		return string(b)
	}

	mgr.mu.RLock()
	rawRemote := mgr.rawRemotes[act.Letter]
	mgr.mu.RUnlock()
	expandedKeys := expandMountPoints2Keys(rawRemote)
	if len(expandedKeys) < 2 {
		t.Fatalf("期望展开无 DavWWWRoot 主键与兼容键，实际=%v (raw=%q)", expandedKeys, rawRemote)
	}
	strippedKey := expandedKeys[0]
	if strings.Contains(strings.ToLower(strippedKey), "#davwwwroot#") {
		t.Fatalf("主键应已移除 #DavWWWRoot#: %q", strippedKey)
	}

	readRegLabel := func(keyName string) (string, error) {
		k, oErr := registry.OpenKey(registry.CURRENT_USER, mountPoints2BasePath+`\`+keyName, registry.QUERY_VALUE)
		if oErr != nil {
			return "", oErr
		}
		defer k.Close()
		v, _, qErr := k.GetStringValue(labelFromRegValueName)
		return v, qErr
	}

	if gotReg, rErr := readRegLabel(strippedKey); rErr != nil || gotReg != initialLabel {
		t.Fatalf("初始挂载无 DavWWWRoot 主键 %s 卷标异常: got=%q want=%q err=%v", strippedKey, gotReg, initialLabel, rErr)
	}
	shellInit := readShellDisplayName(act.Letter)
	t.Logf("初始挂载 Shell.Application 显示名: %s", shellInit)
	if !strings.Contains(shellInit, initialLabel) {
		t.Fatalf("Explorer 初始显示名未包含中文卷标 %q: actual=%q", initialLabel, shellInit)
	}

	const renamedLabel = "实时改名中文盘_📁"
	if err := mgr.RenameVolume(ctx, act.Letter, renamedLabel); err != nil {
		t.Fatalf("实时 RenameVolume 失败: %v", err)
	}
	if gotReg, rErr := readRegLabel(strippedKey); rErr != nil || gotReg != renamedLabel {
		t.Fatalf("实时改名后无 DavWWWRoot 主键 %s 卷标异常: got=%q want=%q err=%v", strippedKey, gotReg, renamedLabel, rErr)
	}
	shellRenamed := readShellDisplayName(act.Letter)
	t.Logf("实时改名 Shell.Application 显示名: %s", shellRenamed)
	if !strings.Contains(shellRenamed, renamedLabel) {
		t.Fatalf("Explorer 实时改名后显示名未包含 %q: actual=%q", renamedLabel, shellRenamed)
	}

	t.Logf("已成功挂载盘符 %s -> %s", act.Letter, act.RemoteUNC)

	entries, err := os.ReadDir(act.Letter + `\`)
	if err != nil {
		t.Fatalf("通过系统盘符 %s 读取目录失败: %v", act.Letter, err)
	}
	var names []string
	for _, e := range entries {
		n := e.Name()
		if n == "." || n == ".." {
			continue
		}
		names = append(names, n)
	}
	t.Logf("盘符 %s os.ReadDir 有效条目: %v", act.Letter, names)
	if len(names) != 2 {
		t.Fatalf("期望盘符下列出 2 个文件，实际=%d (%v)", len(names), names)
	}

	psOut, err := exec.Command("powershell.exe", "-NoProfile", "-Command", `Get-ChildItem -LiteralPath "`+act.Letter+`\" | Select-Object -ExpandProperty Name`).CombinedOutput()
	if err != nil {
		t.Fatalf("Get-ChildItem %s 失败: %v out=%s", act.Letter, err, string(psOut))
	}
	t.Logf("Get-ChildItem %s 输出:\n%s", act.Letter, strings.TrimSpace(string(psOut)))
	content, err := os.ReadFile(filepath.Join(act.Letter+`\`, "hello_rockpan.txt"))
	if err != nil || string(content) != "mounted-ok" {
		t.Fatalf("通过系统盘符读取文件内容异常: got=%q err=%v", string(content), err)
	}

	if err := mgr.Unmount(ctx, letter); err != nil {
		t.Fatalf("卸载盘符 %s 失败: %v", letter, err)
	}
	if _, statErr := os.Stat(act.Letter + `\`); statErr == nil {
		t.Fatalf("卸载后盘符 %s 仍可访问，未干净消失", act.Letter)
	}
	if mountTok != "" {
		for _, k := range expandedKeys {
			if isEphemeralTokenRemote(k) {
				if rk, oErr := registry.OpenKey(registry.CURRENT_USER, mountPoints2BasePath+`\`+k, registry.QUERY_VALUE); oErr == nil {
					_ = rk.Close()
					t.Fatalf("卸载后临时能力令牌注册表键未清理: %s", k)
				}
			}
		}
		t.Logf("已确认卸载后清理临时能力令牌注册表键: %v", expandedKeys)
	}
}

type huge5GiBMockDriver struct {
	*fakedriver.FakeDriver
	hugeSize int64
}

func (h *huge5GiBMockDriver) Stat(ctx context.Context, relPath string) (driver.Entry, error) {
	if relPath == "/movie_5gib.mkv" {
		return driver.Entry{
			ID:      "huge-1",
			Path:    "/movie_5gib.mkv",
			Name:    "movie_5gib.mkv",
			Size:    h.hugeSize,
			ModTime: time.Unix(1733500000, 0),
			IsDir:   false,
		}, nil
	}
	return h.FakeDriver.Stat(ctx, relPath)
}

func (h *huge5GiBMockDriver) ResolveLink(ctx context.Context, relPath string, hdr http.Header) (*driver.ResolvedLink, error) {
	if relPath == "/movie_5gib.mkv" {
		return &driver.ResolvedLink{
			Policy:        driver.LinkMustProxy,
			ContentLength: h.hugeSize,
			Header:        make(http.Header),
			OpenRange: func(_ context.Context, start, _ int64) (io.ReadCloser, error) {
				// 确定性生成从 64 位偏移 start 开始的数据字节（无需占用 5GiB 内存即可验证 >4GB 寻址）
				buf := make([]byte, 4096)
				for i := range buf {
					buf[i] = byte((start + int64(i)) % 251)
				}
				return io.NopCloser(bytes.NewReader(buf)), nil
			},
		}, nil
	}
	return h.FakeDriver.ResolveLink(ctx, relPath, hdr)
}

func TestWinFspFS64BitLargeOffsetAndWriteOps(t *testing.T) {
	ctx := context.Background()
	v := vfs.New(vfs.Config{StagingDir: t.TempDir()})
	const fiveGiB = int64(5) << 30 // 5,368,709,120 字节（突破 32 位 4GB 上限）

	mockDrv := &huge5GiBMockDriver{
		FakeDriver: fakedriver.New("acc-wf", "Quark", nil),
		hugeSize:   fiveGiB,
	}
	if err := v.Mount(store.Mount{
		ID:        "m-wf",
		AccountID: "acc-wf",
		VFSPath:   "/quark",
		Profile:   "docs",
	}, mockDrv); err != nil {
		t.Fatal(err)
	}

	fsBridge := NewVFSFileSystem(v, "/quark", false)

	// 1. 验证 >4GB (5GiB) 64 位 Getattr 与高偏移随机拖动读取（4.5 GiB 处）
	attr, rc := fsBridge.Getattr("/movie_5gib.mkv", 0)
	if rc != fuseOK || attr.Size != fiveGiB {
		t.Fatalf("期望 5GiB 大小 (%d)，实际 attr=%+v rc=%d", fiveGiB, attr, rc)
	}
	rFH, rc := fsBridge.Open("/movie_5gib.mkv")
	if rc != fuseOK {
		t.Fatalf("Open 5GiB 文件失败: rc=%d", rc)
	}
	seekOff := (int64(4) << 30) + 512*1024*1024 + 137 // ~4.5 GiB + 137B
	readBuf := make([]byte, 128)
	n := fsBridge.ReadAt(rFH, readBuf, seekOff)
	if n != len(readBuf) {
		t.Fatalf("4.5GiB 高偏移读取长度异常: got=%d want=%d", n, len(readBuf))
	}
	for i, b := range readBuf {
		wantB := byte((seekOff + int64(i)) % 251)
		if b != wantB {
			t.Fatalf("4.5GiB 偏移字节校验不匹配 idx=%d got=%d want=%d", i, b, wantB)
		}
	}
	_ = fsBridge.Release(rFH)

	// 2. 验证目录创建、顺序写入提交、乱序随机偏移写入、重命名与删除
	if rc := fsBridge.Mkdir("/docs"); rc != fuseOK {
		t.Fatalf("Mkdir 失败: rc=%d", rc)
	}
	wFH, rc := fsBridge.Create("/docs/report.txt")
	if rc != fuseOK {
		t.Fatalf("Create 失败: rc=%d", rc)
	}
	payload := []byte("winfsp-native-write-ok")
	if wn := fsBridge.WriteAt(wFH, payload, 0); wn != len(payload) {
		t.Fatalf("WriteAt 异常: wn=%d", wn)
	}
	if rc := fsBridge.Release(wFH); rc != fuseOK {
		t.Fatalf("Release 提交失败: rc=%d", rc)
	}

	// 乱序偏移写入验证（先写偏移 5，再写偏移 0）
	randFH, rc := fsBridge.Create("/docs/random.bin")
	if rc != fuseOK {
		t.Fatalf("Create random.bin 失败: rc=%d", rc)
	}
	_ = fsBridge.WriteAt(randFH, []byte("WORLD"), 5)
	_ = fsBridge.WriteAt(randFH, []byte("HELLO"), 0)
	if rc := fsBridge.Release(randFH); rc != fuseOK {
		t.Fatalf("Release random.bin 失败: rc=%d", rc)
	}

	if rc := fsBridge.Rename("/docs/report.txt", "/docs/renamed.txt"); rc != fuseOK {
		t.Fatalf("Rename 失败: rc=%d", rc)
	}
	listEntries, rc := fsBridge.ReadDir("/docs")
	if rc != fuseOK || len(listEntries) != 2 {
		t.Fatalf("ReadDir 期望 2 项，实际 rc=%d entries=%+v", rc, listEntries)
	}
	if rc := fsBridge.Remove("/docs/renamed.txt"); rc != fuseOK {
		t.Fatalf("Remove 失败: rc=%d", rc)
	}

	// 3. 验证显式要求 BackendWinFsp 且宿主机未装 WinFsp 时返回清晰的 ErrNotSupported（不触发进程退出）
	mgr := New()
	if installed, _ := detectWinFsp(); !installed {
		_, mErr := mgr.Mount(ctx, platform.MountRequest{
			MountID:          "m-force-wf",
			Letter:           "Z:",
			VFSPath:          "/quark",
			PreferredBackend: platform.BackendWinFsp,
			VFS:              v,
		})
		if !errors.Is(mErr, errs.ErrNotSupported) {
			t.Fatalf("未装 WinFsp 时显式指定 BackendWinFsp 应返回 ErrNotSupported，实际: %v", mErr)
		}
	}
}

func TestTokenWebDAVTargetsAndWNetDiagnosisBranches(t *testing.T) {
	uncRoot, httpRoot, err := buildTokenWebDAVTargets("http://127.0.0.1:8730", "tok0123456789", "/")
	if err != nil {
		t.Fatalf("buildTokenWebDAVTargets(root) failed: %v", err)
	}
	if httpRoot != "http://127.0.0.1:8730/dav/tok0123456789/" || uncRoot != `\\127.0.0.1@8730\DavWWWRoot\dav\tok0123456789` {
		t.Fatalf("unexpected root token targets: http=%q unc=%q", httpRoot, uncRoot)
	}

	uncSub, httpSub, err := buildTokenWebDAVTargets("http://127.0.0.1:8730", "tok0123456789", "/yun139")
	if err != nil {
		t.Fatalf("buildTokenWebDAVTargets(sub) failed: %v", err)
	}
	if httpSub != "http://127.0.0.1:8730/dav/tok0123456789/yun139" || uncSub != `\\127.0.0.1@8730\DavWWWRoot\dav\tok0123456789\yun139` {
		t.Fatalf("unexpected sub token targets: http=%q unc=%q", httpSub, uncSub)
	}

	if hasLoopbackProxyConflict(false, "127.0.0.1:7890", "") {
		t.Fatal("disabled proxy must not report conflict")
	}
	if hasLoopbackProxyConflict(true, "127.0.0.1:7890", "localhost;<local>") {
		t.Fatal("proxy override with <local> must not report conflict")
	}
	if hasLoopbackProxyConflict(true, "127.0.0.1:7890", "127.0.0.1;10.*") {
		t.Fatal("proxy override with 127.0.0.1 must not report conflict")
	}
	if !hasLoopbackProxyConflict(true, "127.0.0.1:7890", "*.internal") {
		t.Fatal("expected loopback proxy conflict when neither <local> nor 127.0.0.1 is bypassed")
	}

	err67 := syscall.Errno(errorBadNetName)
	err1203 := syscall.Errno(errorNoNetOrBadPath)
	cases := []struct {
		name    string
		httpErr error
		uncErr  error
		snap    wnetDiagSnapshot
		wantIs  error
		wantSub string
	}{
		{
			name:    "letter_in_use",
			httpErr: syscall.Errno(errorAlreadyAssigned),
			wantIs:  errs.ErrAlreadyExists,
			wantSub: "已被占用",
		},
		{
			name:    "webclient_missing",
			httpErr: err1203,
			uncErr:  err67,
			snap:    wnetDiagSnapshot{WebClientExists: false},
			wantIs:  errs.ErrNetwork,
			wantSub: "未检测到 WebClient 服务",
		},
		{
			name:    "webclient_disabled",
			httpErr: err1203,
			uncErr:  err67,
			snap:    wnetDiagSnapshot{WebClientExists: true, WebClientStartType: 4},
			wantIs:  errs.ErrNetwork,
			wantSub: "Set-Service -Name WebClient -StartupType Manual",
		},
		{
			name:    "mrxdav_disabled",
			httpErr: err1203,
			uncErr:  err67,
			snap:    wnetDiagSnapshot{WebClientExists: true, WebClientStartType: 3, MRxDAVExists: true, MRxDAVStartType: 4},
			wantIs:  errs.ErrNetwork,
			wantSub: "MRxDAV",
		},
		{
			name:    "webclient_stopped",
			httpErr: err67,
			uncErr:  err67,
			snap:    wnetDiagSnapshot{WebClientExists: true, WebClientStartType: 3, WebClientRunning: false},
			wantIs:  errs.ErrNetwork,
			wantSub: "Start-Service -Name WebClient",
		},
		{
			name:    "proxy_conflict",
			httpErr: err67,
			uncErr:  err67,
			snap:    wnetDiagSnapshot{WebClientExists: true, WebClientRunning: true, ProxyLoopbackConflict: true, ProxyServer: "127.0.0.1:7890"},
			wantIs:  errs.ErrNetwork,
			wantSub: "系统代理",
		},
		{
			name:    "basic_auth_level_without_cap_token",
			httpErr: err67,
			uncErr:  err67,
			snap:    wnetDiagSnapshot{WebClientExists: true, WebClientRunning: true, BasicAuthOK: true, BasicAuthLevel: 1, UsedCapabilityToken: false},
			wantIs:  errs.ErrNetwork,
			wantSub: "Restart-Service -Name WebClient -Force",
		},
		{
			name:    "running_with_cap_token_restart_or_winfsp",
			httpErr: err1203,
			uncErr:  err67,
			snap:    wnetDiagSnapshot{WebClientExists: true, WebClientRunning: true, BasicAuthOK: true, BasicAuthLevel: 1, UsedCapabilityToken: true},
			wantIs:  errs.ErrNetwork,
			wantSub: "Restart-Service -Name WebClient -Force",
		},
	}

	for _, tc := range cases {
		got := diagnoseWNetError("R:", tc.httpErr, tc.uncErr, tc.snap)
		if !errors.Is(got, tc.wantIs) {
			t.Fatalf("%s: expected errors.Is(%v), got %v", tc.name, tc.wantIs, got)
		}
		if !strings.Contains(got.Error(), tc.wantSub) {
			t.Fatalf("%s: expected error to contain %q, got %q", tc.name, tc.wantSub, got.Error())
		}
	}
}

func TestPreflightReportWinFspHonestyAndBasicAuthInfo(t *testing.T) {
	// 1. 本机装有 DLL 但未带 -tags winfsp 编译时，WinFspInstalled 必须为 false，且给出诚实警告。
	repStub := buildPreflightReport(false, true, `C:\Program Files (x86)\WinFsp\bin\winfsp-x64.dll`, false, preflightEnvSnapshot{
		WebClientExists:    true,
		WebClientRunning:   true,
		WebClientStartType: 3,
		BasicAuthOK:        true,
		BasicAuthLevel:     1,
	})
	if repStub.WinFspInstalled || repStub.WinFspCompiled {
		t.Fatalf("未编入 WinFsp 时绝不可宣称 WinFspInstalled=true: %+v", repStub)
	}
	if !repStub.Ready {
		t.Fatalf("能力令牌已免除 BasicAuthLevel=2 硬门槛，WebClient 正常时应 Ready=true: %+v", repStub)
	}
	var foundBasic, foundWinFsp bool
	for _, it := range repStub.Items {
		if it.Key == "basic_auth_level" {
			foundBasic = true
			if it.Status != platform.StatusInfo || !strings.Contains(it.FixPowerShell, "Restart-Service -Name WebClient -Force") {
				t.Fatalf("basic_auth_level 预期 StatusInfo 且含 Restart-Service，实际=%+v", it)
			}
		}
		if it.Key == "winfsp_optional" {
			foundWinFsp = true
			if it.Status != platform.StatusWarn {
				t.Fatalf("未编译 WinFsp 但检测到 DLL 时应 Warn，实际=%+v", it)
			}
		}
	}
	if !foundBasic || !foundWinFsp {
		t.Fatalf("预检项缺少 basic_auth_level 或 winfsp_optional: %+v", repStub.Items)
	}

	// 2. 真实编入 WinFsp 且装有 DLL 时，即使系统缺失 WebClient，整体也应 Ready=true。
	repWF := buildPreflightReport(false, true, `C:\Program Files (x86)\WinFsp\bin\winfsp-x64.dll`, true, preflightEnvSnapshot{
		WebClientExists: false,
	})
	if !repWF.WinFspInstalled || !repWF.WinFspCompiled || !repWF.Ready || repWF.Backend != "winfsp+webdav" {
		t.Fatalf("WinFsp 就绪报告异常: %+v", repWF)
	}

	// 3. 系统缺失 WebClient 且未编入 WinFsp 时，Ready=false。
	repMiss := buildPreflightReport(false, false, "", false, preflightEnvSnapshot{
		WebClientExists:       false,
		MRxDAVExists:          true,
		MRxDAVStartType:       4,
		ProxyLoopbackConflict: true,
		ProxyServer:           "127.0.0.1:7890",
	})
	if repMiss.Ready {
		t.Fatalf("缺失 WebClient 与 WinFsp 时 Ready 必须为 false: %+v", repMiss)
	}
}

func TestDetectWinFspFromRegistryAndArch(t *testing.T) {
	wantArm := filepath.Join(`D:\Custom\WinFsp`, "bin", "winfsp-a64.dll")
	ok, got := detectWinFspFrom([]string{`D:\Custom\WinFsp\`, `C:\Program Files (x86)\WinFsp`}, "arm64", func(p string) (os.FileInfo, error) {
		if p == wantArm {
			return nil, nil
		}
		return nil, os.ErrNotExist
	})
	if !ok || got != wantArm {
		t.Fatalf("arm64 custom InstallDir detection failed: ok=%v got=%q want=%q", ok, got, wantArm)
	}

	wantAmd := filepath.Join(`C:\Program Files (x86)\WinFsp`, "bin", "winfsp-x64.dll")
	ok, got = detectWinFspFrom([]string{`C:\Program Files (x86)\WinFsp`}, "amd64", func(p string) (os.FileInfo, error) {
		if p == wantAmd {
			return nil, nil
		}
		return nil, os.ErrNotExist
	})
	if !ok || got != wantAmd {
		t.Fatalf("amd64 fallback detection failed: ok=%v got=%q want=%q", ok, got, wantAmd)
	}
}

func TestWinFspOpenWithFlagsSafetyAndHeaderPatch(t *testing.T) {
	ctx := context.Background()
	var putCount int
	drv := fakedriver.New("acc-wf-rw", "Fake", nil)
	_ = drv.Put(ctx, "/", "doc.bin", bytes.NewReader([]byte("0123456789")), 10, time.Now())
	drv.SetFaultHook(func(op, _ string) error {
		if op == "put" {
			putCount++
		}
		return nil
	})

	v := vfs.New(vfs.Config{StagingDir: t.TempDir()})
	if err := v.Mount(store.Mount{ID: "m-wfrw", AccountID: "acc-wf-rw", VFSPath: "/wf", Profile: vfs.ProfileDocs}, drv); err != nil {
		t.Fatal(err)
	}
	fs := NewVFSFileSystem(v, "/wf", false)

	// O_RDWR 无 O_TRUNC 只读关闭不得破坏原文件或上传。
	fh, rc := fs.OpenWithFlags("/doc.bin", true, false, false, false)
	if rc != fuseOK {
		t.Fatalf("OpenWithFlags failed: %d", rc)
	}
	buf := make([]byte, 10)
	if n := fs.ReadAt(fh, buf, 0); n != 10 || string(buf) != "0123456789" {
		t.Fatalf("O_RDWR read mismatch: n=%d got=%q", n, string(buf))
	}
	_ = fs.Release(fh)
	if putCount != 0 {
		t.Fatalf("untouched O_RDWR must not upload, putCount=%d", putCount)
	}

	// 顺序写 curSize > 0 后回写偏移 0 修补头部必须成功。
	zfh, rc := fs.Create("/office.docx")
	if rc != fuseOK {
		t.Fatalf("Create office.docx failed: %d", rc)
	}
	_ = fs.WriteAt(zfh, []byte("____BODY"), 0)
	if n := fs.WriteAt(zfh, []byte("PK03"), 0); n != 4 {
		t.Fatalf("header patch after seq write failed: %d", n)
	}
	if rc := fs.Release(zfh); rc != fuseOK {
		t.Fatalf("Release office.docx failed: %d", rc)
	}
	rfh, _ := fs.Open("/office.docx")
	out := make([]byte, 8)
	if n := fs.ReadAt(rfh, out, 0); n != 8 || string(out) != "PK03BODY" {
		t.Fatalf("office.docx content mismatch: n=%d got=%q", n, string(out))
	}
	_ = fs.Release(rfh)
}
