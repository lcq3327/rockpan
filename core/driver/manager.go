package driver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	stdpath "path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/OpenListTeam/OpenList/v4/rockpanfacade"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/guard"
	"github.com/lcq3327/rockpan/core/logx"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
)

// ManagerConfig 配置驱动管理器与上游无数据库运行时的全局依赖。
type ManagerConfig struct {
	DataDir string
	TempDir string
	Store   *store.Store
	Vault   *vault.Vault
	Logger  *slog.Logger
}

// Manager 统一管理已激活网盘账号的受保护驱动实例、传输层策略与旋转凭据落库。
type Manager struct {
	cfg       ManagerConfig
	logger    *slog.Logger
	transport *PolicyTransport
	httpCli   *http.Client

	mu        sync.RWMutex
	instances map[string]FSDriver
}

// NewManager 初始化 rockpanfacade 无数据库运行时并挂接凭据加密写回与日志脱敏钩子。
func NewManager(cfg ManagerConfig) (*Manager, error) {
	logger := cfg.Logger
	if logger == nil {
		logger = logx.NewLogger(nil, slog.LevelInfo)
	}
	pt := NewPolicyTransport(nil)

	m := &Manager{
		cfg:       cfg,
		logger:    logger,
		transport: pt,
		httpCli: &http.Client{
			Transport: pt,
		},
		instances: make(map[string]FSDriver),
	}

	err := rockpanfacade.InitRuntime(rockpanfacade.RuntimeConfig{
		DataDir:   cfg.DataDir,
		TempDir:   cfg.TempDir,
		LogWriter: logx.NewLogrusBridgeWriter(logger),
		RoundTripperWrap: func(_ http.RoundTripper) http.RoundTripper {
			return pt
		},
		OnSaveAddition: m.handleSaveAddition,
		OnGetSetting: func(_ string) (string, bool) {
			return "", false
		},
	})
	if err != nil {
		return nil, err
	}
	return m, nil
}

// Transport 返回底层策略传输器（供测试或代理规则查看使用）。
func (m *Manager) Transport() *PolicyTransport {
	return m.transport
}

func (m *Manager) handleSaveAddition(accountID string, _ rockpanfacade.Driver, additionJSON string) error {
	if accountID == "" || m.cfg.Vault == nil || m.cfg.Store == nil {
		return nil
	}
	plain := []byte(additionJSON)
	defer vault.WipeBytes(plain)

	cipherBlob, nonce, err := m.cfg.Vault.SealCredential(accountID, plain)
	if err != nil {
		return fmt.Errorf("vault seal rotated credential failed: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := m.cfg.Store.UpdateCredential(ctx, accountID, cipherBlob, nonce); err != nil {
		return fmt.Errorf("store update rotated credential failed: %w", err)
	}
	return nil
}

// OpenAccount 解密指定账号的凭据并实例化受 core/guard 保护的 FSDriver（已缓存则直接复用）。
func (m *Manager) OpenAccount(ctx context.Context, accountID string) (FSDriver, error) {
	m.mu.RLock()
	if existing, ok := m.instances[accountID]; ok {
		m.mu.RUnlock()
		return existing, nil
	}
	m.mu.RUnlock()

	if m.cfg.Store == nil || m.cfg.Vault == nil {
		return nil, errs.WrapWithDetail(errs.ErrNotSupported, "manager", "open_account", "missing_deps", "Store 或 Vault 未就绪", nil)
	}
	acc, err := m.cfg.Store.GetAccount(ctx, accountID)
	if err != nil {
		return nil, err
	}
	cred, err := m.cfg.Store.GetCredential(ctx, accountID)
	if err != nil {
		return nil, err
	}
	plainBytes, err := m.cfg.Vault.OpenCredential(accountID, cred.Cipher, cred.Nonce)
	if err != nil {
		return nil, errs.WrapWithDetail(errs.ErrNeedRelogin, acc.Driver, "open_account", "vault_decrypt", "凭据保险箱解密失败，请重新登录", err)
	}
	defer vault.WipeBytes(plainBytes)

	drv, err := m.InstantiateRaw(ctx, acc, string(plainBytes))
	if err != nil {
		return nil, err
	}

	m.mu.Lock()
	m.instances[accountID] = drv
	m.mu.Unlock()
	return drv, nil
}

// InstantiateRaw 使用解密后的配置 JSON 构造受 guard 保护的驱动实例（同时注册海外域名兜底代理）。
func (m *Manager) InstantiateRaw(ctx context.Context, acc store.Account, additionJSON string) (FSDriver, error) {
	drvName := acc.PrimaryDriver
	if drvName == "" {
		drvName = acc.Driver
	}
	spec, hasSpec := LookupAdapter(drvName)
	cleanJSON := additionJSON
	if hasSpec && spec.SanitizeAddition != nil {
		var err error
		cleanJSON, err = spec.SanitizeAddition(additionJSON, acc.UseOnlineAPI)
		if err != nil {
			return nil, err
		}
	}

	if strings.TrimSpace(acc.Proxy) != "" && hasSpec {
		for _, dom := range spec.FallbackDomains {
			m.transport.SetDomainFallbackProxy(dom, acc.Proxy)
		}
	}

	route := AccountRoute{
		AccountID:      acc.ID,
		DriverName:     drvName,
		ProxyURL:       acc.Proxy,
		AllowOnlineAPI: acc.UseOnlineAPI,
	}
	runner := guard.NewRunner(guard.Config{
		AccountID:  acc.ID,
		DriverName: drvName,
		Logger:     m.logger,
	})

	var rawDrv rockpanfacade.Driver
	err := runner.DoMeta(ctx, "init", "/", func(callCtx context.Context) error {
		rCtx := WithAccountRoute(callCtx, route)
		d, initErr := rockpanfacade.NewDriver(rCtx, drvName, acc.ID, cleanJSON)
		if initErr != nil {
			return mapDriverErr(drvName, "init", spec, initErr)
		}
		rawDrv = d
		return nil
	})
	if err != nil {
		return nil, err
	}

	return newManagedDriver(acc.ID, drvName, route, rawDrv, spec, runner, m.httpCli), nil
}

// RegisterCustomDriver 允许测试或双驱动包装器（如天翼主备 Fallback）直接注册到管理器实例池。
func (m *Manager) RegisterCustomDriver(accountID string, d FSDriver) {
	m.mu.Lock()
	m.instances[accountID] = d
	m.mu.Unlock()
}

// CloseAccount 卸载并关闭指定账号驱动实例。
func (m *Manager) CloseAccount(ctx context.Context, accountID string) error {
	m.mu.Lock()
	d, ok := m.instances[accountID]
	if ok {
		delete(m.instances, accountID)
	}
	m.mu.Unlock()
	if !ok {
		return nil
	}
	return d.Close(ctx)
}

type managedDriver struct {
	accountID string
	drvName   string
	route     AccountRoute
	raw       rockpanfacade.Driver
	spec      AdapterSpec
	runner    *guard.Runner
	httpCli   *http.Client

	objMu    sync.RWMutex
	objCache map[string]rockpanfacade.Obj
}

func newManagedDriver(accountID, drvName string, route AccountRoute, raw rockpanfacade.Driver, spec AdapterSpec, runner *guard.Runner, httpCli *http.Client) *managedDriver {
	return &managedDriver{
		accountID: accountID,
		drvName:   drvName,
		route:     route,
		raw:       raw,
		spec:      spec,
		runner:    runner,
		httpCli:   httpCli,
		objCache:  make(map[string]rockpanfacade.Obj),
	}
}

func (d *managedDriver) AccountID() string  { return d.accountID }
func (d *managedDriver) DriverName() string { return d.drvName }

func (d *managedDriver) List(ctx context.Context, dirPath string) ([]Entry, error) {
	cleanDir := cleanRelPath(dirPath)
	var out []Entry
	err := d.runner.DoMeta(ctx, "list", cleanDir, func(callCtx context.Context) error {
		rCtx := WithAccountRoute(callCtx, d.route)
		dirObj, err := d.resolveObjUnlocked(rCtx, cleanDir)
		if err != nil {
			return err
		}
		if !dirObj.IsDir() {
			return errs.Wrap(errs.ErrNotDir, d.drvName, "list", nil)
		}
		objs, err := d.raw.List(rCtx, dirObj, rockpanfacade.ListArgs{ReqPath: cleanDir})
		if err != nil {
			return mapDriverErr(d.drvName, "list", d.spec, err)
		}
		out = make([]Entry, 0, len(objs))
		d.objMu.Lock()
		for _, o := range objs {
			childPath := stdpath.Join(cleanDir, o.GetName())
			oWithPath := ensureObjPath(o, childPath)
			d.objCache[childPath] = oWithPath
			out = append(out, toEntry(oWithPath, childPath))
		}
		d.objMu.Unlock()
		return nil
	})
	return out, err
}

func (d *managedDriver) Stat(ctx context.Context, relPath string) (Entry, error) {
	cleanP := cleanRelPath(relPath)
	var ent Entry
	err := d.runner.DoMeta(ctx, "stat", cleanP, func(callCtx context.Context) error {
		rCtx := WithAccountRoute(callCtx, d.route)
		obj, err := d.resolveObjUnlocked(rCtx, cleanP)
		if err != nil {
			return err
		}
		ent = toEntry(obj, cleanP)
		return nil
	})
	return ent, err
}

func (d *managedDriver) ResolveLink(ctx context.Context, relPath string, clientHeader http.Header) (*ResolvedLink, error) {
	cleanP := cleanRelPath(relPath)
	if clientHeader == nil {
		clientHeader = make(http.Header)
	}
	var res *ResolvedLink
	err := d.runner.DoMeta(ctx, "link", cleanP, func(callCtx context.Context) error {
		rCtx := WithAccountRoute(callCtx, d.route)
		obj, err := d.resolveObjUnlocked(rCtx, cleanP)
		if err != nil {
			return err
		}
		if obj.IsDir() {
			return errs.Wrap(errs.ErrIsDir, d.drvName, "link", nil)
		}
		lk, err := d.raw.Link(rCtx, obj, rockpanfacade.LinkArgs{Header: clientHeader})
		if err != nil {
			return mapDriverErr(d.drvName, "link", d.spec, err)
		}
		policy := d.effectiveLinkPolicy(lk)
		size := obj.GetSize()
		if lk.ContentLength > 0 {
			size = lk.ContentLength
		}
		hdr := make(http.Header)
		for k, vals := range lk.Header {
			for _, v := range vals {
				hdr.Add(k, v)
			}
		}
		res = &ResolvedLink{
			URL:           lk.URL,
			Header:        hdr,
			Policy:        policy,
			ContentLength: size,
			OpenRange: func(streamCtx context.Context, start, length int64) (io.ReadCloser, error) {
				return d.openLinkRange(streamCtx, lk, hdr, start, length)
			},
		}
		return nil
	})
	return res, err
}

func (d *managedDriver) openLinkRange(ctx context.Context, lk *rockpanfacade.Link, hdr http.Header, start, length int64) (io.ReadCloser, error) {
	streamCtx, cancel := context.WithCancel(WithAccountRoute(ctx, d.route))
	if lk.RangeReader != nil {
		rc, err := lk.RangeReader.RangeRead(streamCtx, rockpanfacade.Range{Start: start, Length: length})
		if err != nil {
			cancel()
			return nil, mapDriverErr(d.drvName, "range_read", d.spec, err)
		}
		return guard.NewIdleTimeoutReadCloser(rc, cancel, d.drvName, d.runner.IdleTimeout()), nil
	}
	if lk.URL == "" {
		cancel()
		return nil, errs.WrapWithDetail(errs.ErrNotSupported, d.drvName, "range_read", "empty_link", "驱动未返回可用下载链接", nil)
	}

	req, err := http.NewRequestWithContext(streamCtx, http.MethodGet, lk.URL, nil)
	if err != nil {
		cancel()
		return nil, errs.Wrap(errs.ErrNetwork, d.drvName, "range_read", err)
	}
	for k, vals := range hdr {
		for _, v := range vals {
			req.Header.Add(k, v)
		}
	}
	if start > 0 || length >= 0 {
		if length > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, start+length-1))
		} else if start > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", start))
		}
	}

	resp, err := d.httpCli.Do(req)
	if err != nil {
		cancel()
		return nil, mapDriverErr(d.drvName, "range_read", d.spec, err)
	}
	if resp.StatusCode >= 400 {
		_ = resp.Body.Close()
		cancel()
		return nil, mapHTTPStatusErr(d.drvName, "range_read", resp.StatusCode)
	}
	return guard.NewIdleTimeoutReadCloser(resp.Body, cancel, d.drvName, d.runner.IdleTimeout()), nil
}

func (d *managedDriver) effectiveLinkPolicy(lk *rockpanfacade.Link) LinkPolicy {
	cfg := d.raw.Config()
	if cfg.MustProxy() || lk.RangeReader != nil || len(lk.Header) > 0 {
		if cfg.MustProxy() || lk.RangeReader != nil {
			return LinkMustProxy
		}
		if d.spec.DefaultLinkPolicy == LinkMustProxy {
			return LinkMustProxy
		}
		return LinkPreferProxy
	}
	if d.spec.DefaultLinkPolicy != "" {
		return d.spec.DefaultLinkPolicy
	}
	if cfg.DefaultProxy() {
		return LinkPreferProxy
	}
	return LinkAuto
}

func (d *managedDriver) MakeDir(ctx context.Context, parentPath, name string) error {
	cleanParent := cleanRelPath(parentPath)
	return d.runner.DoMeta(ctx, "mkdir", stdpath.Join(cleanParent, name), func(callCtx context.Context) error {
		rCtx := WithAccountRoute(callCtx, d.route)
		parentObj, err := d.resolveObjUnlocked(rCtx, cleanParent)
		if err != nil {
			return err
		}
		switch mk := d.raw.(type) {
		case rockpanfacade.MkdirResult:
			created, err := mk.MakeDir(rCtx, parentObj, name)
			if err != nil {
				return mapDriverErr(d.drvName, "mkdir", d.spec, err)
			}
			if created != nil {
				p := stdpath.Join(cleanParent, name)
				d.putCachedObj(p, ensureObjPath(created, p))
			}
			return nil
		case rockpanfacade.Mkdir:
			if err := mk.MakeDir(rCtx, parentObj, name); err != nil {
				return mapDriverErr(d.drvName, "mkdir", d.spec, err)
			}
			d.invalidatePrefix(cleanParent)
			return nil
		default:
			return errs.Wrap(errs.ErrNotSupported, d.drvName, "mkdir", nil)
		}
	})
}

func (d *managedDriver) Rename(ctx context.Context, relPath, newName string) error {
	cleanP := cleanRelPath(relPath)
	return d.runner.DoMeta(ctx, "rename", cleanP, func(callCtx context.Context) error {
		rCtx := WithAccountRoute(callCtx, d.route)
		srcObj, err := d.resolveObjUnlocked(rCtx, cleanP)
		if err != nil {
			return err
		}
		switch rn := d.raw.(type) {
		case rockpanfacade.RenameResult:
			_, err := rn.Rename(rCtx, srcObj, newName)
			if err != nil {
				return mapDriverErr(d.drvName, "rename", d.spec, err)
			}
		case rockpanfacade.Rename:
			if err := rn.Rename(rCtx, srcObj, newName); err != nil {
				return mapDriverErr(d.drvName, "rename", d.spec, err)
			}
		default:
			return errs.Wrap(errs.ErrNotSupported, d.drvName, "rename", nil)
		}
		d.invalidatePrefix(stdpath.Dir(cleanP))
		return nil
	})
}

func (d *managedDriver) Move(ctx context.Context, srcPath, dstDirPath string) error {
	cleanSrc := cleanRelPath(srcPath)
	cleanDst := cleanRelPath(dstDirPath)
	return d.runner.DoMeta(ctx, "move", cleanSrc, func(callCtx context.Context) error {
		rCtx := WithAccountRoute(callCtx, d.route)
		srcObj, err := d.resolveObjUnlocked(rCtx, cleanSrc)
		if err != nil {
			return err
		}
		dstObj, err := d.resolveObjUnlocked(rCtx, cleanDst)
		if err != nil {
			return err
		}
		switch mv := d.raw.(type) {
		case rockpanfacade.MoveResult:
			if _, err := mv.Move(rCtx, srcObj, dstObj); err != nil {
				return mapDriverErr(d.drvName, "move", d.spec, err)
			}
		case rockpanfacade.Move:
			if err := mv.Move(rCtx, srcObj, dstObj); err != nil {
				return mapDriverErr(d.drvName, "move", d.spec, err)
			}
		default:
			return errs.Wrap(errs.ErrNotSupported, d.drvName, "move", nil)
		}
		d.invalidatePrefix(stdpath.Dir(cleanSrc))
		d.invalidatePrefix(cleanDst)
		return nil
	})
}

func (d *managedDriver) Remove(ctx context.Context, relPath string) error {
	cleanP := cleanRelPath(relPath)
	return d.runner.DoMeta(ctx, "remove", cleanP, func(callCtx context.Context) error {
		rm, ok := d.raw.(rockpanfacade.Remove)
		if !ok {
			return errs.Wrap(errs.ErrNotSupported, d.drvName, "remove", nil)
		}
		rCtx := WithAccountRoute(callCtx, d.route)
		obj, err := d.resolveObjUnlocked(rCtx, cleanP)
		if err != nil {
			return err
		}
		if err := rm.Remove(rCtx, obj); err != nil {
			return mapDriverErr(d.drvName, "remove", d.spec, err)
		}
		d.invalidatePrefix(cleanP)
		return nil
	})
}

func (d *managedDriver) Put(ctx context.Context, dstDirPath, name string, r io.Reader, size int64, modTime time.Time) error {
	cleanDst := cleanRelPath(dstDirPath)
	targetPath := stdpath.Join(cleanDst, name)
	if modTime.IsZero() {
		modTime = time.Now()
	}
	return d.runner.DoStreamSetup(ctx, "put", targetPath, func(callCtx context.Context) error {
		if d.raw.Config().NoUpload {
			return errs.Wrap(errs.ErrNotSupported, d.drvName, "put", nil)
		}
		rCtx, cancel := context.WithCancel(WithAccountRoute(callCtx, d.route))
		defer cancel()

		dstObj, err := d.resolveObjUnlocked(rCtx, cleanDst)
		if err != nil {
			return err
		}
		idleReader := guard.NewIdleTimeoutReadCloser(io.NopCloser(r), cancel, d.drvName, d.runner.IdleTimeout())
		defer idleReader.Close()

		fsStream := &rockpanfacade.FileStream{
			Ctx: rCtx,
			Obj: &rockpanfacade.Object{
				Name:     name,
				Path:     targetPath,
				Size:     size,
				Modified: modTime,
				Ctime:    modTime,
			},
			Reader:   idleReader,
			Mimetype: "application/octet-stream",
		}
		noopProgress := func(float64) {}

		switch putter := d.raw.(type) {
		case rockpanfacade.PutResult:
			created, err := putter.Put(rCtx, dstObj, fsStream, noopProgress)
			if err != nil {
				return mapDriverErr(d.drvName, "put", d.spec, err)
			}
			if created != nil {
				d.putCachedObj(targetPath, ensureObjPath(created, targetPath))
			}
		case rockpanfacade.Put:
			if err := putter.Put(rCtx, dstObj, fsStream, noopProgress); err != nil {
				return mapDriverErr(d.drvName, "put", d.spec, err)
			}
			d.invalidatePrefix(cleanDst)
		default:
			return errs.Wrap(errs.ErrNotSupported, d.drvName, "put", nil)
		}
		return nil
	})
}

func (d *managedDriver) Quota(ctx context.Context) (QuotaInfo, error) {
	var q QuotaInfo
	err := d.runner.DoMeta(ctx, "quota", "/", func(callCtx context.Context) error {
		wd, ok := d.raw.(rockpanfacade.WithDetails)
		if !ok {
			return errs.Wrap(errs.ErrNotSupported, d.drvName, "quota", nil)
		}
		rCtx := WithAccountRoute(callCtx, d.route)
		det, err := wd.GetDetails(rCtx)
		if err != nil {
			return mapDriverErr(d.drvName, "quota", d.spec, err)
		}
		if det != nil {
			q = QuotaInfo{Total: det.TotalSpace, Used: det.UsedSpace}
		}
		return nil
	})
	return q, err
}

func (d *managedDriver) Close(ctx context.Context) error {
	return d.runner.DoMeta(ctx, "drop", "/", func(callCtx context.Context) error {
		rCtx := WithAccountRoute(callCtx, d.route)
		if err := d.raw.Drop(rCtx); err != nil {
			return mapDriverErr(d.drvName, "drop", d.spec, err)
		}
		return nil
	})
}

func (d *managedDriver) resolveObjUnlocked(rCtx context.Context, cleanP string) (rockpanfacade.Obj, error) {
	d.objMu.RLock()
	if cached, ok := d.objCache[cleanP]; ok {
		d.objMu.RUnlock()
		return cached, nil
	}
	d.objMu.RUnlock()

	if cleanP == "/" {
		root, err := rockpanfacade.ResolveRootObj(rCtx, d.raw)
		if err != nil {
			return nil, mapDriverErr(d.drvName, "get_root", d.spec, err)
		}
		root = ensureObjPath(root, "/")
		d.putCachedObj("/", root)
		return root, nil
	}

	if getter, ok := d.raw.(rockpanfacade.Getter); ok {
		got, err := getter.Get(rCtx, cleanP)
		if err != nil {
			return nil, mapDriverErr(d.drvName, "get", d.spec, err)
		}
		got = ensureObjPath(got, cleanP)
		d.putCachedObj(cleanP, got)
		return got, nil
	}

	// 按路径层级自顶向下解析并缓存中间目录节点。
	segs := strings.Split(strings.TrimPrefix(cleanP, "/"), "/")
	curPath := "/"
	curObj, err := d.resolveObjUnlocked(rCtx, "/")
	if err != nil {
		return nil, err
	}
	for _, seg := range segs {
		nextPath := stdpath.Join(curPath, seg)
		d.objMu.RLock()
		nextObj, ok := d.objCache[nextPath]
		d.objMu.RUnlock()
		if !ok {
			if !curObj.IsDir() {
				return nil, errs.Wrap(errs.ErrNotDir, d.drvName, "stat", nil)
			}
			children, listErr := d.raw.List(rCtx, curObj, rockpanfacade.ListArgs{ReqPath: curPath})
			if listErr != nil {
				return nil, mapDriverErr(d.drvName, "list", d.spec, listErr)
			}
			d.objMu.Lock()
			for _, ch := range children {
				cp := stdpath.Join(curPath, ch.GetName())
				w := ensureObjPath(ch, cp)
				d.objCache[cp] = w
				if ch.GetName() == seg {
					nextObj = w
					ok = true
				}
			}
			d.objMu.Unlock()
			if !ok {
				return nil, errs.Wrap(errs.ErrNotFound, d.drvName, "stat", nil)
			}
		}
		curPath = nextPath
		curObj = nextObj
	}
	return curObj, nil
}

func (d *managedDriver) putCachedObj(cleanP string, o rockpanfacade.Obj) {
	d.objMu.Lock()
	d.objCache[cleanP] = o
	d.objMu.Unlock()
}

func (d *managedDriver) invalidatePrefix(cleanP string) {
	d.objMu.Lock()
	defer d.objMu.Unlock()
	if cleanP == "/" {
		clear(d.objCache)
		return
	}
	for k := range d.objCache {
		if k == cleanP || strings.HasPrefix(k, cleanP+"/") {
			delete(d.objCache, k)
		}
	}
}

func ensureObjPath(o rockpanfacade.Obj, fullPath string) rockpanfacade.Obj {
	type setPather interface{ SetPath(string) }
	if sp, ok := o.(setPather); ok {
		sp.SetPath(fullPath)
	}
	return o
}

func toEntry(o rockpanfacade.Obj, cleanP string) Entry {
	return Entry{
		ID:      o.GetID(),
		Path:    cleanP,
		Name:    o.GetName(),
		Size:    o.GetSize(),
		ModTime: o.ModTime(),
		IsDir:   o.IsDir(),
		Hash:    extractNativeHash(o),
	}
}

// extractNativeHash 优先提取上游网盘返回的强摘要（SHA256 > SHA1 > MD5），避免无谓回退弱 ETag。
func extractNativeHash(o rockpanfacade.Obj) string {
	if o == nil || o.IsDir() {
		return ""
	}
	hi := o.GetHash()
	for _, ht := range []*rockpanfacade.HashType{
		rockpanfacade.HashSHA256,
		rockpanfacade.HashSHA1,
		rockpanfacade.HashMD5,
	} {
		if ht == nil {
			continue
		}
		if v := strings.TrimSpace(hi.GetHash(ht)); v != "" {
			return strings.ToLower(ht.Name + ":" + v)
		}
	}
	exported := hi.Export()
	if len(exported) == 0 {
		return ""
	}
	keys := make([]string, 0, len(exported))
	rawByName := make(map[string]string, len(exported))
	for ht, v := range exported {
		val := strings.TrimSpace(v)
		if ht == nil || val == "" {
			continue
		}
		name := strings.ToLower(strings.TrimSpace(ht.Name))
		if name == "" {
			name = "hash"
		}
		keys = append(keys, name)
		rawByName[name] = val
	}
	if len(keys) == 0 {
		return ""
	}
	sort.Strings(keys)
	k := keys[0]
	return k + ":" + strings.ToLower(rawByName[k])
}

func cleanRelPath(p string) string {
	s := strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	if s == "" || s == "/" {
		return "/"
	}
	return stdpath.Clean("/" + strings.TrimPrefix(s, "/"))
}

func mapDriverErr(drvName, op string, spec AdapterSpec, err error) error {
	if err == nil {
		return nil
	}
	var existing *errs.RockError
	if errors.As(err, &existing) {
		return err
	}
	if spec.MapError != nil {
		if mapped := spec.MapError(op, err); mapped != nil {
			return mapped
		}
	}
	return DefaultMapUpstreamError(drvName, op, err)
}

// DefaultMapUpstreamError 提供通用上游错误归类兜底，各盘专有错误码由各自 AdapterSpec.MapError 先行处理。
func DefaultMapUpstreamError(drvName, op string, err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, context.Canceled):
		return errs.Wrap(errs.ErrCanceled, drvName, op, err)
	case errors.Is(err, context.DeadlineExceeded):
		return errs.Wrap(errs.ErrNetwork, drvName, op, err)
	case rockpanfacade.IsNotFoundError(err):
		return errs.Wrap(errs.ErrNotFound, drvName, op, err)
	case errors.Is(err, rockpanfacade.ErrObjectAlreadyExists):
		return errs.Wrap(errs.ErrAlreadyExists, drvName, op, err)
	case errors.Is(err, rockpanfacade.ErrNotFolder):
		return errs.Wrap(errs.ErrNotDir, drvName, op, err)
	case errors.Is(err, rockpanfacade.ErrNotFile):
		return errs.Wrap(errs.ErrIsDir, drvName, op, err)
	case rockpanfacade.IsNotSupportError(err) || rockpanfacade.IsNotImplementError(err) || errors.Is(err, rockpanfacade.ErrUploadNotSupported):
		return errs.Wrap(errs.ErrNotSupported, drvName, op, err)
	case errors.Is(err, rockpanfacade.ErrEmptyToken):
		return errs.Wrap(errs.ErrNeedRelogin, drvName, op, err)
	case errors.Is(err, rockpanfacade.ErrDailyFlowLimitExceeded):
		return errs.WrapWithDetail(errs.ErrRateLimited, drvName, op, "daily_flow_limit", "该网盘账号当日上传/转存流量已达上限", err)
	}

	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "not found") || strings.Contains(msg, "404"):
		return errs.Wrap(errs.ErrNotFound, drvName, op, err)
	case strings.Contains(msg, "too many requests") || strings.Contains(msg, "rate limit") || strings.Contains(msg, "429"):
		return errs.Wrap(errs.ErrRateLimited, drvName, op, err)
	case strings.Contains(msg, "token expired") || strings.Contains(msg, "access_token expired"):
		return errs.Wrap(errs.ErrTokenExpired, drvName, op, err)
	case strings.Contains(msg, "unauthorized") || strings.Contains(msg, "401") || strings.Contains(msg, "invalid refresh") || strings.Contains(msg, "relogin"):
		return errs.Wrap(errs.ErrNeedRelogin, drvName, op, err)
	case strings.Contains(msg, "quota") || strings.Contains(msg, "insufficient storage") || strings.Contains(msg, "space"):
		return errs.Wrap(errs.ErrQuotaExceeded, drvName, op, err)
	default:
		return errs.Wrap(errs.ErrNetwork, drvName, op, err)
	}
}

func mapHTTPStatusErr(drvName, op string, code int) error {
	cause := errors.New("upstream http status " + strconv.Itoa(code))
	switch {
	case code == http.StatusNotFound:
		return errs.Wrap(errs.ErrNotFound, drvName, op, cause)
	case code == http.StatusUnauthorized || code == http.StatusForbidden:
		return errs.Wrap(errs.ErrTokenExpired, drvName, op, cause)
	case code == http.StatusTooManyRequests:
		return errs.Wrap(errs.ErrRateLimited, drvName, op, cause)
	case code == http.StatusInsufficientStorage:
		return errs.Wrap(errs.ErrQuotaExceeded, drvName, op, cause)
	default:
		return errs.Wrap(errs.ErrNetwork, drvName, op, cause)
	}
}
