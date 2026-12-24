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
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/gw"
	"github.com/lcq3327/rockpan/core/platform"
	"github.com/lcq3327/rockpan/core/share"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/vfs"
)

type s801MockPlatform struct {
	mu            sync.Mutex
	active        map[string]platform.ActiveMount
	renamedLabels map[string]string
	mountCalls    atomic.Int32
	unmountCalls  atomic.Int32
	renameCalls   atomic.Int32
	renameErr     error
}

func newS801MockPlatform() *s801MockPlatform {
	return &s801MockPlatform{
		active:        make(map[string]platform.ActiveMount),
		renamedLabels: make(map[string]string),
	}
}

func (p *s801MockPlatform) PreflightCheck(_ context.Context) (platform.PreflightReport, error) {
	return platform.PreflightReport{OS: "windows", Ready: true, Backend: "webdav-wnet"}, nil
}

func (p *s801MockPlatform) AvailableDriveLetters() ([]string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []string
	for ch := byte('Z'); ch >= 'D'; ch-- {
		l := string(ch) + ":"
		if _, ok := p.active[l]; !ok {
			out = append(out, l)
		}
	}
	return out, nil
}

func (p *s801MockPlatform) Mount(_ context.Context, req platform.MountRequest) (platform.ActiveMount, error) {
	p.mountCalls.Add(1)
	l, err := platform.NormalizeDriveLetter(req.Letter)
	if err != nil {
		return platform.ActiveMount{}, err
	}
	act := platform.ActiveMount{
		MountID:   req.MountID,
		Letter:    l,
		Backend:   platform.BackendWebDAV,
		RemoteUNC: `\\127.0.0.1@8730\DavWWWRoot` + strings.ReplaceAll(req.VFSPath, "/", `\`),
		VFSPath:   req.VFSPath,
		MountedAt: time.Now().Unix(),
	}
	p.mu.Lock()
	p.active[l] = act
	if strings.TrimSpace(req.VolumeName) != "" {
		p.renamedLabels[l] = strings.TrimSpace(req.VolumeName)
	}
	p.mu.Unlock()
	return act, nil
}

func (p *s801MockPlatform) Unmount(_ context.Context, letter string) error {
	p.unmountCalls.Add(1)
	l, err := platform.NormalizeDriveLetter(letter)
	if err != nil {
		return err
	}
	p.mu.Lock()
	delete(p.active, l)
	p.mu.Unlock()
	return nil
}

func (p *s801MockPlatform) UnmountAll(_ context.Context) error {
	p.mu.Lock()
	clear(p.active)
	p.mu.Unlock()
	return nil
}

func (p *s801MockPlatform) ListActiveMounts() []platform.ActiveMount {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]platform.ActiveMount, 0, len(p.active))
	for _, a := range p.active {
		out = append(out, a)
	}
	return out
}

func (p *s801MockPlatform) RenameVolume(_ context.Context, letter, newLabel string) error {
	p.renameCalls.Add(1)
	if p.renameErr != nil {
		return p.renameErr
	}
	l, err := platform.NormalizeDriveLetter(letter)
	if err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.active[l]; !ok {
		return errs.ErrNotFound
	}
	p.renamedLabels[l] = newLabel
	return nil
}

type s801NativeCopyDriver struct {
	*fakedriver.FakeDriver
	copyCalls atomic.Int32
}

func (d *s801NativeCopyDriver) Copy(ctx context.Context, srcPath, dstDirPath string) error {
	d.copyCalls.Add(1)
	return s801CopyNodeTree(ctx, d.FakeDriver, srcPath, dstDirPath)
}

func s801CopyNodeTree(ctx context.Context, f *fakedriver.FakeDriver, srcPath, dstDirPath string) error {
	ent, err := f.Stat(ctx, srcPath)
	if err != nil {
		return err
	}
	dstPath := stdpath.Join(dstDirPath, ent.Name)
	if !ent.IsDir {
		lk, err := f.ResolveLink(ctx, srcPath, nil)
		if err != nil {
			return err
		}
		rc, err := lk.OpenRange(ctx, 0, -1)
		if err != nil {
			return err
		}
		blob, rErr := io.ReadAll(rc)
		_ = rc.Close()
		if rErr != nil {
			return rErr
		}
		return f.Put(ctx, dstDirPath, ent.Name, bytes.NewReader(blob), int64(len(blob)), ent.ModTime)
	}
	if err := f.MakeDir(ctx, dstDirPath, ent.Name); err != nil && !errors.Is(err, errs.ErrAlreadyExists) {
		return err
	}
	children, err := f.List(ctx, srcPath)
	if err != nil {
		return err
	}
	for _, ch := range children {
		if err := s801CopyNodeTree(ctx, f, ch.Path, dstPath); err != nil {
			return err
		}
	}
	return nil
}

type s801ZeroByteRejectDriver struct {
	*fakedriver.FakeDriver
}

func (z *s801ZeroByteRejectDriver) Put(ctx context.Context, dstDirPath, name string, r io.Reader, size int64, modTime time.Time) error {
	if size == 0 {
		return errs.WrapWithDetail(errs.ErrNotSupported, "BaiduNetdisk", "put", "empty_file_not_allowed", "禁止上传 0 字节文件", nil)
	}
	return z.FakeDriver.Put(ctx, dstDirPath, name, r, size, modTime)
}

func setupS801TestEnv(t *testing.T) (*Server, *store.Store, *vfs.VFS, *vault.Vault, *s801MockPlatform, func(method, path string, body any) (int, []byte)) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	memSeal, err := vault.NewMemorySealer()
	if err != nil {
		t.Fatal(err)
	}
	vl := vault.New(memSeal)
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

	v := vfs.New(vfs.Config{StagingDir: t.TempDir()})
	plat := newS801MockPlatform()

	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      vl,
		VFS:        v,
		Platform:   plat,
		CryptKDF:   &vfs.CryptKDFParams{Time: 1, MemoryKiB: 1024, Threads: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(ctx) })

	cli := &http.Client{Timeout: 10 * time.Second}
	doJSON := func(method, path string, body any) (int, []byte) {
		var rdr io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, srv.BaseURL()+path, rdr)
		req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
		req.Header.Set("X-RockPan-Client", "webview")
		req.Header.Set("Origin", srv.BaseURL())
		resp, reqErr := cli.Do(req)
		if reqErr != nil {
			t.Fatal(reqErr)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode, raw
	}

	return srv, st, v, vl, plat, doJSON
}

func s801SeedAccountAndMount(
	t *testing.T,
	st *store.Store,
	vl *vault.Vault,
	v *vfs.VFS,
	acc store.Account,
	mnt store.Mount,
	drv driver.FSDriver,
) {
	t.Helper()
	ctx := context.Background()
	c, n, err := vl.SealCredential(acc.ID, []byte(`{"token":"mock"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveAccountWithCredential(ctx, acc, store.Credential{
		AccountID: acc.ID,
		Cipher:    c,
		Nonce:     n,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveMount(ctx, mnt); err != nil {
		t.Fatal(err)
	}
	if drv != nil {
		if err := v.Mount(mnt, drv); err != nil {
			t.Fatal(err)
		}
	}
}

func TestS801CreateFileStatAndPermissionsAPI(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	srv, st, v, vl, _, doJSON := setupS801TestEnv(t)

	// 1. 正常可写盘（含局部私密保险箱加密域 + 嵌套目录）。
	raw139 := fakedriver.New("acc-139", "139Yun", nil)
	_ = raw139.MakeDir(ctx, "/", "docs")
	_ = raw139.MakeDir(ctx, "/docs", "sub")
	_ = raw139.Put(ctx, "/docs", "a.txt", bytes.NewReader([]byte("alpha-123")), 9, now)
	_ = raw139.Put(ctx, "/docs/sub", "b.mp4", bytes.NewReader([]byte("video-bytes-000")), 15, now)

	salt, _ := vfs.GenerateCryptSalt()
	cd139, err := vfs.NewCryptDriver(raw139, vfs.CryptOptions{
		Passphrase:   "pass-s801-box",
		Salt:         salt,
		EncryptNames: true,
		ScopePrefix:  "/私密保险箱",
		KDF:          vfs.CryptKDFParams{Time: 1, MemoryKiB: 1024, Threads: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = cd139.Put(ctx, "/私密保险箱", "secret.md", bytes.NewReader([]byte("# secret")), 8, now)

	s801SeedAccountAndMount(t, st, vl, v,
		store.Account{ID: "acc-139", Driver: "139Yun", Label: "移动工作盘", Status: "ok"},
		store.Mount{ID: "mnt-139", AccountID: "acc-139", VFSPath: "/d139", Profile: vfs.ProfileDocs, VolumeName: "移动云盘 - A1B2"},
		cd139,
	)

	// 2. 百度 0B 拒绝驱动。
	bdDrv := &s801ZeroByteRejectDriver{FakeDriver: fakedriver.New("acc-bd", "BaiduNetdisk", nil)}
	s801SeedAccountAndMount(t, st, vl, v,
		store.Account{ID: "acc-bd", Driver: "BaiduNetdisk", Label: "百度盘", Status: "ok"},
		store.Mount{ID: "mnt-bd", AccountID: "acc-bd", VFSPath: "/baidu", Profile: vfs.ProfileDocs},
		bdDrv,
	)

	// 3. 阿里云盘 NoOverwriteUpload=true 驱动。
	aliDrv := fakedriver.New("acc-ali", "AliyundriveOpen", nil)
	aliDrv.SetFaultHook(func(op, p string) error {
		if op == "put" {
			if _, err := aliDrv.Stat(ctx, p); err == nil {
				return errs.Wrap(errs.ErrAlreadyExists, "AliyundriveOpen", "put", nil)
			}
		}
		return nil
	})
	_ = aliDrv.Put(ctx, "/", "existing.txt", bytes.NewReader([]byte("old")), 3, now)
	s801SeedAccountAndMount(t, st, vl, v,
		store.Account{ID: "acc-ali", Driver: "AliyundriveOpen", Label: "阿里盘", Status: "ok"},
		store.Mount{ID: "mnt-ali", AccountID: "acc-ali", VFSPath: "/ali", Profile: vfs.ProfileStream},
		aliDrv,
	)

	// 4. 只读盘 + need_relogin 盘 + 临时分享盘。
	roDrv := fakedriver.New("acc-ro", "Quark", nil)
	s801SeedAccountAndMount(t, st, vl, v,
		store.Account{ID: "acc-ro", Driver: "Quark", Label: "只读夸克", Status: "ok"},
		store.Mount{ID: "mnt-ro", AccountID: "acc-ro", VFSPath: "/ro", Profile: vfs.ProfileStream, ReadOnly: true},
		roDrv,
	)
	reloginDrv := fakedriver.New("acc-rel", "WoPan", nil)
	s801SeedAccountAndMount(t, st, vl, v,
		store.Account{ID: "acc-rel", Driver: "WoPan", Label: "过期联通", Status: "need_relogin"},
		store.Mount{ID: "mnt-rel", AccountID: "acc-rel", VFSPath: "/rel", Profile: vfs.ProfileStream},
		reloginDrv,
	)

	shDrv := fakedriver.New("acc-ro", "QuarkShare", nil)
	_ = shDrv.Put(ctx, "/", "shared.txt", bytes.NewReader([]byte("share-data")), 10, now)
	_ = v.Mount(store.Mount{ID: "shmnt-s801", AccountID: "acc-ro", VFSPath: "/share-s801", Profile: vfs.ProfileTransfer, ReadOnly: true}, shDrv)
	_ = srv.saveTempShareMountList(ctx, []share.TempShareMountMeta{{
		ID:        "shmnt-s801",
		AccountID: "acc-ro",
		Provider:  "Quark",
		ShareID:   "s-801",
		Title:     "临时分享测试",
		VFSPath:   "/share-s801",
		CreatedAt: now.Unix(),
		ExpiresAt: now.Add(24 * time.Hour).Unix(),
	}})

	// 验证 GET /api/drives 权限 DTO 与 VolumeName。
	code, raw := doJSON(http.MethodGet, "/api/drives", nil)
	if code != http.StatusOK {
		t.Fatalf("GET /api/drives 失败: %d %s", code, string(raw))
	}
	var listRes struct {
		Drives []DriveEntityDTO `json:"drives"`
	}
	if err := json.Unmarshal(raw, &listRes); err != nil {
		t.Fatal(err)
	}
	byID := make(map[string]DriveEntityDTO)
	for _, d := range listRes.Drives {
		byID[d.ID] = d
	}
	if d := byID["acc-139"]; d.VolumeName != "移动云盘 - A1B2" || !d.Permissions.CanCreateFile || d.Permissions.CanDelete || d.Permissions.DeleteGateEnabled || d.Permissions.ReadOnlyReason != "" {
		t.Fatalf("正常盘权限/卷名异常: %+v", d)
	}
	if d := byID["acc-ro"]; d.Permissions.CanCreateFile || d.Permissions.CanMkdir || !strings.Contains(d.Permissions.ReadOnlyReason, "只读") {
		t.Fatalf("只读盘权限异常: %+v", d.Permissions)
	}
	if d := byID["acc-rel"]; d.Permissions.CanCreateFile || !strings.Contains(d.Permissions.ReadOnlyReason, "失效") {
		t.Fatalf("need_relogin 盘权限异常: %+v", d.Permissions)
	}
	if d := byID["shmnt-s801"]; d.Permissions.CanCreateFile || !strings.Contains(d.Permissions.ReadOnlyReason, "临时分享") {
		t.Fatalf("临时分享盘权限异常: %+v", d.Permissions)
	}

	// 测试 POST /api/vfs/create-file：正常、parent_path+name、百度 0B、阿里 overwrite、冲突、只读拦截与 op_log。
	if c, b := doJSON(http.MethodPost, "/api/vfs/create-file", map[string]any{
		"path":     "/d139/hello.txt",
		"batch_id": "b-cf-1",
	}); c != http.StatusOK || !strings.Contains(string(b), `"/d139/hello.txt"`) {
		t.Fatalf("create-file(path) 失败: %d %s", c, string(b))
	}
	if c, b := doJSON(http.MethodPost, "/api/vfs/create-file", map[string]any{
		"parent_path": "/d139/docs",
		"name":        "note.md",
	}); c != http.StatusOK || !strings.Contains(string(b), `"/d139/docs/note.md"`) {
		t.Fatalf("create-file(parent_path+name) 失败: %d %s", c, string(b))
	}
	if c, b := doJSON(http.MethodPost, "/api/vfs/create-file", map[string]any{
		"path": "/baidu/zero.docx",
	}); c != http.StatusOK {
		t.Fatalf("百度 0B 新建空白文件失败: %d %s", c, string(b))
	}
	if c, b := doJSON(http.MethodPost, "/api/vfs/create-file", map[string]any{
		"path":        "/ali/existing.txt",
		"on_conflict": "overwrite",
	}); c != http.StatusOK {
		t.Fatalf("阿里 NoOverwriteUpload overwrite 新建空白文件失败: %d %s", c, string(b))
	}
	if c, b := doJSON(http.MethodPost, "/api/vfs/create-file", map[string]any{
		"path":        "/d139/hello.txt",
		"on_conflict": "ask",
	}); c != http.StatusConflict || !strings.Contains(string(b), `"suggested_name":"hello (1).txt"`) {
		t.Fatalf("create-file ask 冲突期望 409，实际=%d %s", c, string(b))
	}
	if c, b := doJSON(http.MethodPost, "/api/vfs/create-file", map[string]any{
		"path":        "/d139/hello.txt",
		"on_conflict": "skip",
	}); c != http.StatusOK || !strings.Contains(string(b), `"skipped":true`) {
		t.Fatalf("create-file skip 异常: %d %s", c, string(b))
	}
	if c, b := doJSON(http.MethodPost, "/api/vfs/create-file", map[string]any{
		"path":        "/d139/hello.txt",
		"on_conflict": "rename",
	}); c != http.StatusOK || !strings.Contains(string(b), `"name":"hello (1).txt"`) {
		t.Fatalf("create-file rename 异常: %d %s", c, string(b))
	}
	if c, b := doJSON(http.MethodPost, "/api/vfs/create-file", map[string]any{
		"path": "/ro/blocked.txt",
	}); c != http.StatusForbidden || !strings.Contains(string(b), "只读") {
		t.Fatalf("只读盘新建文件应返回 403 中文原因，实际=%d %s", c, string(b))
	}
	if c, b := doJSON(http.MethodPost, "/api/vfs/create-file", map[string]any{
		"path": "/share-s801/blocked.txt",
	}); c != http.StatusForbidden || !strings.Contains(string(b), "临时分享") {
		t.Fatalf("临时分享新建文件应返回 403 中文原因，实际=%d %s", c, string(b))
	}
	if c, _ := doJSON(http.MethodPost, "/api/vfs/create-file", map[string]any{"path": "/d139/../ro/x.txt"}); c != http.StatusBadRequest {
		t.Fatalf(".. 越界路径应返回 400，实际=%d", c)
	}

	// 测试 GET /api/drives/{id}/stat（文件、加密域、浅层目录、?deep=1 深层目录、临时分享、..拦截）。
	if c, b := doJSON(http.MethodGet, "/api/drives/acc-139/stat?path=/docs/a.txt", nil); c != http.StatusOK {
		t.Fatalf("stat 文件失败: %d %s", c, string(b))
	} else {
		var dto DriveEntryStatDTO
		_ = json.Unmarshal(b, &dto)
		if dto.Size != 9 || dto.Category != "doc" || dto.InCryptScope || dto.IsDir || dto.TotalSize != 9 {
			t.Fatalf("文件 stat DTO 异常: %+v", dto)
		}
	}
	if c, b := doJSON(http.MethodGet, "/api/drives/acc-139/stat?path="+url.QueryEscape("/私密保险箱/secret.md"), nil); c != http.StatusOK {
		t.Fatalf("stat 加密域文件失败: %d %s", c, string(b))
	} else {
		var dto DriveEntryStatDTO
		_ = json.Unmarshal(b, &dto)
		if !dto.InCryptScope || dto.Size != 8 {
			t.Fatalf("加密域 stat DTO 异常: %+v", dto)
		}
	}
	if c, b := doJSON(http.MethodGet, "/api/drives/acc-139/stat?path=/docs", nil); c != http.StatusOK {
		t.Fatalf("浅层目录 stat 失败: %d %s", c, string(b))
	} else {
		var dto DriveEntryStatDTO
		_ = json.Unmarshal(b, &dto)
		// /docs 下有 sub 目录 + a.txt + 新建的 note.md（3 项：1 目录 + 2 文件，总大小 9）。
		if !dto.IsDir || dto.DeepComputed || dto.FolderCount != 1 || dto.FileCount != 2 || dto.ItemCount != 3 || dto.TotalSize != 9 {
			t.Fatalf("浅层目录 stat 异常: %+v", dto)
		}
	}
	if c, b := doJSON(http.MethodGet, "/api/drives/acc-139/stat?path=/docs&deep=1", nil); c != http.StatusOK {
		t.Fatalf("深层目录 stat 失败: %d %s", c, string(b))
	} else {
		var dto DriveEntryStatDTO
		_ = json.Unmarshal(b, &dto)
		// 深算额外包含 /docs/sub/b.mp4 (15B)，共 1 文件夹 + 3 文件 = 4 项，24 字节。
		if !dto.DeepComputed || dto.FolderCount != 1 || dto.FileCount != 3 || dto.ItemCount != 4 || dto.TotalSize != 24 {
			t.Fatalf("深层目录 stat 异常: %+v", dto)
		}
	}
	if c, b := doJSON(http.MethodGet, "/api/drives/shmnt-s801/stat?path=/shared.txt", nil); c != http.StatusOK {
		t.Fatalf("临时分享 stat 失败: %d %s", c, string(b))
	} else {
		var dto DriveEntryStatDTO
		_ = json.Unmarshal(b, &dto)
		if dto.Permissions.CanCreateFile || !strings.Contains(dto.Permissions.ReadOnlyReason, "临时分享") {
			t.Fatalf("临时分享 stat 权限异常: %+v", dto.Permissions)
		}
	}
	if c, _ := doJSON(http.MethodGet, "/api/drives/acc-139/stat?path=/docs/../secret", nil); c != http.StatusBadRequest {
		t.Fatalf("stat 越界 .. 应返回 400，实际=%d", c)
	}

	// 验证 op_log 记录了 create_file。
	logs, total, err := st.ListOpLogs(ctx, store.OpLogFilter{BatchID: "b-cf-1"})
	if err != nil || total != 1 || logs[0].OpType != "create_file" || logs[0].Status != store.OpLogStatusOK {
		t.Fatalf("op_log create_file 落库异常: total=%d logs=%+v err=%v", total, logs, err)
	}
}

func TestS801RecursiveCopyCrossMountMoveAndLiveVolumeRenameAPI(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	_, st, v, vl, plat, doJSON := setupS801TestEnv(t)

	srcDrv := &s801NativeCopyDriver{FakeDriver: fakedriver.New("acc-src", "139Yun", nil)}
	_ = srcDrv.MakeDir(ctx, "/", "proj")
	_ = srcDrv.MakeDir(ctx, "/proj", "nested")
	_ = srcDrv.MakeDir(ctx, "/", "local_bk")
	_ = srcDrv.Put(ctx, "/proj", "a.txt", bytes.NewReader([]byte("hello")), 5, now)
	_ = srcDrv.Put(ctx, "/proj/nested", "b.txt", bytes.NewReader([]byte("world")), 5, now)

	dstDrv := fakedriver.New("acc-dst", "Quark", nil)
	roDrv := fakedriver.New("acc-ro", "Quark", nil)

	s801SeedAccountAndMount(t, st, vl, v,
		store.Account{ID: "acc-src", Driver: "139Yun", Label: "源盘", Status: "ok"},
		store.Mount{ID: "mnt-src", AccountID: "acc-src", VFSPath: "/src", Letter: "Z:", Profile: vfs.ProfileDocs, VolumeName: "移动云盘 - 1234"},
		srcDrv,
	)
	s801SeedAccountAndMount(t, st, vl, v,
		store.Account{ID: "acc-dst", Driver: "Quark", Label: "目标盘", Status: "ok"},
		store.Mount{ID: "mnt-dst", AccountID: "acc-dst", VFSPath: "/dst", Profile: vfs.ProfileStream},
		dstDrv,
	)
	s801SeedAccountAndMount(t, st, vl, v,
		store.Account{ID: "acc-ro", Driver: "Quark", Label: "只读盘", Status: "ok"},
		store.Mount{ID: "mnt-ro", AccountID: "acc-ro", VFSPath: "/ro", Profile: vfs.ProfileStream, ReadOnly: true},
		roDrv,
	)

	// 1. 同盘目录复制优先命中原生 Copier。
	if c, b := doJSON(http.MethodPost, "/api/vfs/copy", map[string]any{
		"src_path": "/src/proj",
		"dst_dir":  "/src/local_bk",
	}); c != http.StatusOK || !strings.Contains(string(b), `"used_native_copy":true`) || srcDrv.copyCalls.Load() != 1 {
		t.Fatalf("同盘目录复制未命中原生 Copier: %d %s calls=%d", c, string(b), srcDrv.copyCalls.Load())
	}

	// 2. 跨盘递归目录复制 + 自复制拦截 + 只读目标拦截。
	if c, b := doJSON(http.MethodPost, "/api/vfs/copy", map[string]any{
		"src_path": "/src/proj",
		"dst_dir":  "/dst",
		"batch_id": "b-copy-dir",
	}); c != http.StatusOK || !strings.Contains(string(b), `"files_copied":2`) {
		t.Fatalf("跨盘目录递归复制失败: %d %s", c, string(b))
	}
	if _, err := dstDrv.Stat(ctx, "/proj/nested/b.txt"); err != nil {
		t.Fatalf("跨盘目录复制后目标深层文件缺失: %v", err)
	}
	if c, _ := doJSON(http.MethodPost, "/api/vfs/copy", map[string]any{
		"src_path": "/src/proj",
		"dst_dir":  "/src/proj/nested",
	}); c != http.StatusBadRequest {
		t.Fatalf("目录复制到子目录应返回 400，实际=%d", c)
	}
	if c, b := doJSON(http.MethodPost, "/api/vfs/copy", map[string]any{
		"src_path": "/src/proj",
		"dst_dir":  "/ro",
	}); c != http.StatusForbidden || !strings.Contains(string(b), "只读") {
		t.Fatalf("复制到只读盘应返回 403 中文原因，实际=%d %s", c, string(b))
	}

	// 3. 跨盘移动：删除保护开关关闭时返 400，开启后先拷贝校验再删源；目标故障保留源。
	if c, b := doJSON(http.MethodPost, "/api/vfs/move", map[string]any{
		"src_path": "/src/proj",
		"dst_dir":  "/dst",
	}); c != http.StatusBadRequest || !strings.Contains(string(b), "delete_gate_disabled") {
		t.Fatalf("未开删除保护开关时跨盘移动应返回 400 + delete_gate_disabled，实际=%d %s", c, string(b))
	}
	if c, _ := doJSON(http.MethodPost, "/api/vfs/settings", map[string]any{"allow_delete": true}); c != http.StatusOK {
		t.Fatalf("开启删除开关失败: %d", c)
	}

	// 注入故障：目标 Put 失败时源目录完好保留。
	dstDrv.SetFaultHook(func(op, _ string) error {
		if op == "put" {
			return errs.Wrap(errs.ErrNetwork, "Quark", "put", nil)
		}
		return nil
	})
	if c, _ := doJSON(http.MethodPost, "/api/vfs/move", map[string]any{
		"src_path":    "/src/proj",
		"dst_dir":     "/dst",
		"on_conflict": "overwrite",
		"batch_id":    "b-mv-fail",
	}); c == http.StatusOK {
		t.Fatalf("目标写入失败时跨盘移动不应成功")
	}
	if _, err := srcDrv.Stat(ctx, "/proj/nested/b.txt"); err != nil {
		t.Fatalf("目标失败后源目录文件必须完好保留: %v", err)
	}
	dstDrv.SetFaultHook(nil)

	// 恢复后执行跨盘目录移动（rename 冲突避免撞已有 /dst/proj 或直接新建目录测试）。
	_ = srcDrv.MakeDir(ctx, "/", "move_me")
	_ = srcDrv.MakeDir(ctx, "/move_me", "sub")
	_ = srcDrv.Put(ctx, "/move_me/sub", "item.txt", bytes.NewReader([]byte("moved-ok")), 8, now)
	if c, b := doJSON(http.MethodPost, "/api/vfs/move", map[string]any{
		"src_path": "/src/move_me",
		"dst_dir":  "/dst",
		"batch_id": "b-mv-ok",
	}); c != http.StatusOK || !strings.Contains(string(b), `"cross_mount":true`) {
		t.Fatalf("跨盘目录移动失败: %d %s", c, string(b))
	}
	if _, err := srcDrv.Stat(ctx, "/move_me"); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("跨盘移动成功后源目录应被删除，实际=%v", err)
	}
	if ent, err := dstDrv.Stat(ctx, "/move_me/sub/item.txt"); err != nil || ent.Size != 8 {
		t.Fatalf("跨盘移动后目标文件内容缺失或大小不符: %+v err=%v", ent, err)
	}

	// 4. Windows 免重挂盘名实时刷新（POST /api/drives/{id}/rename-volume 与 PATCH /api/drives/{id}/settings）。
	if _, err := plat.Mount(ctx, platform.MountRequest{
		MountID:    "mnt-src",
		Letter:     "Z:",
		VFSPath:    "/src",
		VolumeName: "移动云盘 - 1234",
	}); err != nil {
		t.Fatal(err)
	}
	beforeMounts := plat.mountCalls.Load()

	// 非法卷标拦截（含空串、路径分隔符、零宽与 BiDi 不可见字符、无效 UTF-8）。
	for _, bad := range []string{"", `bad\name`, "零宽\u200B盘", "方向\u202E盘", "替\uFFFD换"} {
		if c, _ := doJSON(http.MethodPost, "/api/drives/acc-src/rename-volume", map[string]any{"volume_name": bad}); c != http.StatusBadRequest {
			t.Fatalf("非法盘名 %q 期望 400，实际=%d", bad, c)
		}
	}

	// 支持中文与 Emoji 卷标。
	if c, b := doJSON(http.MethodPost, "/api/drives/acc-src/rename-volume", map[string]any{"volume_name": "个人文档盘_📁"}); c != http.StatusOK ||
		!strings.Contains(string(b), `"live_applied":true`) ||
		!strings.Contains(string(b), `"volume_name":"个人文档盘_📁"`) {
		t.Fatalf("中文/Emoji 免重挂改名失败: %d %s", c, string(b))
	}

	// 正常免重挂改名。
	if c, b := doJSON(http.MethodPost, "/api/drives/acc-src/rename-volume", map[string]any{"volume_name": "个人文档盘"}); c != http.StatusOK ||
		!strings.Contains(string(b), `"live_applied":true`) ||
		!strings.Contains(string(b), `"volume_name":"个人文档盘"`) {
		t.Fatalf("免重挂改名失败: %d %s", c, string(b))
	}
	if plat.unmountCalls.Load() != 0 || plat.mountCalls.Load() != beforeMounts {
		t.Fatalf("免重挂改名严禁触发 Unmount/Mount，unmount=%d mount=%d->%d", plat.unmountCalls.Load(), beforeMounts, plat.mountCalls.Load())
	}
	if plat.renamedLabels["Z:"] != "个人文档盘" || plat.renameCalls.Load() != 2 {
		t.Fatalf("未触发平台 RenameVolume: labels=%+v calls=%d", plat.renamedLabels, plat.renameCalls.Load())
	}
	savedMnt, err := st.GetMount(ctx, "mnt-src")
	if err != nil || savedMnt.VolumeName != "个人文档盘" {
		t.Fatalf("Mount.VolumeName 未持久化: %+v err=%v", savedMnt, err)
	}

	// 通过 PATCH /api/drives/{id}/settings 仅改 volume_name 同样触发免重挂实时刷新。
	if c, b := doJSON(http.MethodPatch, "/api/drives/acc-src/settings", map[string]any{"volume_name": "项目归档盘"}); c != http.StatusOK ||
		!strings.Contains(string(b), `"volume_name":"项目归档盘"`) {
		t.Fatalf("PATCH settings 修改 volume_name 失败: %d %s", c, string(b))
	}
	if plat.unmountCalls.Load() != 0 || plat.mountCalls.Load() != beforeMounts || plat.renamedLabels["Z:"] != "项目归档盘" {
		t.Fatalf("PATCH settings 改卷标应免重挂即时刷新: unmount=%d labels=%+v", plat.unmountCalls.Load(), plat.renamedLabels)
	}

	// 平台刷新失败返回 502。
	plat.renameErr = errors.New("mock explorer error")
	if c, _ := doJSON(http.MethodPost, "/api/drives/acc-src/rename-volume", map[string]any{"volume_name": "失败测试"}); c != http.StatusBadGateway {
		t.Fatalf("平台 RenameVolume 失败期望 502，实际=%d", c)
	}
	plat.renameErr = nil

	// 5. 并发 -race 校验（stat?deep=1 + create-file + rename-volume）。
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, _ = doJSON(http.MethodGet, "/api/drives/acc-dst/stat?path=/&deep=1", nil)
			_, _ = doJSON(http.MethodPost, "/api/vfs/create-file", map[string]any{
				"path":        fmt.Sprintf("/src/conc_%d.txt", idx),
				"on_conflict": "overwrite",
			})
			_, _ = doJSON(http.MethodPost, "/api/drives/acc-src/rename-volume", map[string]any{
				"volume_name": fmt.Sprintf("并发盘名-%d", idx),
			})
		}(i)
	}
	wg.Wait()
}

func TestActivateMountAndListDrivesSanitizeVolumeName(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	vlt := vault.New(nil)
	if _, err := vlt.InitNew(""); err != nil {
		t.Fatal(err)
	}
	v := vfs.New(vfs.Config{StagingDir: t.TempDir()})
	plat := newS801MockPlatform()

	accInvalidLabel := store.Account{
		ID:            "acc-lbl-bad",
		Driver:        "Quark",
		Label:         "夸克:主盘/\u200B测试",
		PrimaryDriver: "Quark",
		Status:        "ok",
	}
	cipher, nonce, err := vlt.SealCredential(accInvalidLabel.ID, []byte(`{"cookie":"dummy"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveAccountWithCredential(ctx, accInvalidLabel, store.Credential{
		AccountID: accInvalidLabel.ID,
		Cipher:    cipher,
		Nonce:     nonce,
		UpdatedAt: time.Now().Unix(),
	}); err != nil {
		t.Fatal(err)
	}

	drvMgr, err := driver.NewManager(driver.ManagerConfig{
		DataDir: t.TempDir(),
		TempDir: t.TempDir(),
		Store:   st,
		Vault:   vlt,
	})
	if err != nil {
		t.Fatal(err)
	}
	drvMgr.RegisterCustomDriver(accInvalidLabel.ID, fakedriver.New(accInvalidLabel.ID, "Quark", nil))

	gwSrv, err := gw.NewServer(gw.Config{
		ListenAddr: "127.0.0.1:0",
		VFS:        v,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := gwSrv.Start(); err != nil {
		t.Fatal(err)
	}
	defer gwSrv.Close(ctx)

	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      vlt,
		DriverMgr:  drvMgr,
		VFS:        v,
		Gateway:    gwSrv,
		Platform:   plat,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Mount.VolumeName 为空时，fillDrivePermissionsAndVolume 回退 acc.Label 必须做安全清洗。
	var dto DriveEntityDTO
	srv.fillDrivePermissionsAndVolume(ctx, accInvalidLabel, store.Mount{ID: "m-empty", AccountID: accInvalidLabel.ID, VFSPath: "/q"}, &dto)
	if dto.VolumeName != "夸克 主盘 测试" {
		t.Fatalf("acc.Label 回退未安全清洗: got=%q", dto.VolumeName)
	}

	// 2. ActivateMount 面对空串、含非法字符、超长 80 字符、非法 UTF-8 字节时均须成功挂载并传递安全卷标。
	cases := []struct {
		name      string
		rawVol    string
		wantCheck func(got string) bool
	}{
		{
			name:      "empty_persists_default",
			rawVol:    "",
			wantCheck: func(got string) bool { return strings.HasPrefix(got, "夸克网盘 - ") },
		},
		{
			name:      "forbidden_chars_and_invisible",
			rawVol:    "工作:盘/A*B\u200B",
			wantCheck: func(got string) bool { return got == "工作 盘 A B" },
		},
		{
			name:      "too_long_80_runes",
			rawVol:    strings.Repeat("云", 80),
			wantCheck: func(got string) bool { return got == strings.Repeat("云", 64) },
		},
		{
			name:      "invalid_utf8_bytes",
			rawVol:    string([]byte{0xFF, 0xFE, 'A', 'B'}),
			wantCheck: func(got string) bool { return got != "" && !strings.ContainsRune(got, '\uFFFD') },
		},
	}

	for i, tc := range cases {
		letter := string(byte('S'-i)) + ":"
		mnt := store.Mount{
			ID:         fmt.Sprintf("mnt-san-%d", i),
			AccountID:  accInvalidLabel.ID,
			VFSPath:    fmt.Sprintf("/san-%d", i),
			Letter:     letter,
			Profile:    vfs.ProfileDocs,
			VolumeName: tc.rawVol,
		}
		if err := st.SaveMount(ctx, mnt); err != nil {
			t.Fatal(err)
		}
		if err := srv.ActivateMount(ctx, mnt); err != nil {
			t.Fatalf("%s: ActivateMount 失败: %v", tc.name, err)
		}
		plat.mu.Lock()
		gotLabel := plat.renamedLabels[letter]
		plat.mu.Unlock()
		if !tc.wantCheck(gotLabel) {
			t.Fatalf("%s: 传给 Platform.Mount 的卷标不符合预期: got=%q", tc.name, gotLabel)
		}
		if tc.rawVol == "" {
			saved, gErr := st.GetMount(ctx, mnt.ID)
			if gErr != nil || saved.VolumeName == "" {
				t.Fatalf("%s: 空卷标应持久化默认值: saved=%+v err=%v", tc.name, saved, gErr)
			}
		} else {
			saved, gErr := st.GetMount(ctx, mnt.ID)
			if gErr != nil || saved.VolumeName != tc.rawVol {
				t.Fatalf("%s: 非空历史卷标在挂载期清洗不应破坏库中原值: saved=%q raw=%q err=%v", tc.name, saved.VolumeName, tc.rawVol, gErr)
			}
		}
	}
}
