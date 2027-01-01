package driver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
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

	accountOpMu  sync.Mutex
	accountLocks map[string]*sync.Mutex

	mu               sync.RWMutex
	instances        map[string]FSDriver
	lockCleanupDepth int

	routeMu         sync.RWMutex
	accountRoutes   map[string]AccountRoute
	customResolver  ProxyResolver
	routingSynced   bool
	routingNeedAuth bool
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
		accountLocks:  make(map[string]*sync.Mutex),
		instances:     make(map[string]FSDriver),
		accountRoutes: make(map[string]AccountRoute),
	}
	pt.SetProxyResolver(m.resolveTransportProxy)

	err := rockpanfacade.InitRuntime(rockpanfacade.RuntimeConfig{
		DataDir:   cfg.DataDir,
		TempDir:   cfg.TempDir,
		LogWriter: logx.NewLogrusBridgeWriter(logger),
		RoundTripperWrap: func(_ http.RoundTripper) http.RoundTripper {
			return pt
		},
		CheckRedirect:  CheckHLSRedirectIfActive,
		OnSaveAddition: m.handleSaveAddition,
		OnGetSetting: func(_ string) (string, bool) {
			return "", false
		},
	})
	if err != nil {
		return nil, err
	}
	if cfg.Store != nil {
		initCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = m.RefreshProxyRouting(initCtx)
		cancel()
	}
	return m, nil
}

// Transport 返回底层策略传输器（供测试或代理规则查看使用）。
func (m *Manager) Transport() *PolicyTransport {
	return m.transport
}

func normalizeRouteAccountID(accountID string) string {
	return strings.TrimSuffix(strings.TrimSpace(accountID), "#backup")
}

// SetProxyResolver 允许测试或上层自定义动态出站路由解析函数（传入 nil 恢复内置账号路由表）。
func (m *Manager) SetProxyResolver(fn ProxyResolver) {
	m.routeMu.Lock()
	m.customResolver = fn
	m.routeMu.Unlock()
}

func (m *Manager) resolveTransportProxy(accountID, driverName string) (string, bool) {
	m.routeMu.RLock()
	customFn := m.customResolver
	baseID := normalizeRouteAccountID(accountID)
	r, ok := m.accountRoutes[baseID]
	m.routeMu.RUnlock()

	if customFn != nil {
		return customFn(accountID, driverName)
	}
	if ok {
		return r.ProxyURL, r.Direct
	}
	return "", false
}

func (m *Manager) resolveRouteForAccount(ctx context.Context, acc store.Account, _ string) (proxyURL string, direct bool) {
	m.routeMu.RLock()
	customFn := m.customResolver
	m.routeMu.RUnlock()
	if customFn != nil {
		if p, d := customFn(acc.ID, acc.Driver); d || strings.TrimSpace(p) != "" {
			return strings.TrimSpace(p), d
		}
	}
	if m.cfg.Store != nil {
		if ctx == nil {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
		}
		if env, err := LoadNetworkProxyEnvelope(ctx, m.cfg.Store); err == nil {
			globalRaw, _, _ := UnsealGlobalProxyURL(env, m.cfg.Vault)
			baseAcc := acc
			baseAcc.ID = normalizeRouteAccountID(acc.ID)
			effProxy, isDirect, _ := ResolveAccountEffectiveProxy(env, globalRaw, baseAcc)
			return effProxy, isDirect
		}
	}
	trimmed := strings.TrimSpace(acc.Proxy)
	if trimmed != "" {
		return trimmed, false
	}
	return "", false
}

func addSpecFallbackDomains(fallbacks map[string]string, driverName, proxyURL string) {
	if strings.TrimSpace(driverName) == "" || strings.TrimSpace(proxyURL) == "" {
		return
	}
	spec, hasSpec := LookupAdapter(driverName)
	if !hasSpec {
		return
	}
	for _, dom := range spec.FallbackDomains {
		suffix := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(dom), "."))
		if suffix != "" {
			fallbacks[suffix] = proxyURL
		}
	}
}

// RefreshProxyRouting 从 Store/Vault 重新加载全局与按网盘代理路由表，原子重算 domainFallbacks 并热更新已缓存驱动路由。
func (m *Manager) RefreshProxyRouting(ctx context.Context) error {
	if m.cfg.Store == nil {
		m.routeMu.Lock()
		m.routingSynced = true
		m.routingNeedAuth = false
		m.routeMu.Unlock()
		return nil
	}
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
	}

	env, err := LoadNetworkProxyEnvelope(ctx, m.cfg.Store)
	if err != nil {
		return err
	}
	accs, err := m.cfg.Store.ListAccounts(ctx)
	if err != nil {
		return err
	}
	sort.Slice(accs, func(i, j int) bool { return accs[i].ID < accs[j].ID })

	globalRaw, needsVault, unsealErr := UnsealGlobalProxyURL(env, m.cfg.Vault)
	if unsealErr != nil {
		return unsealErr
	}

	nextRoutes := make(map[string]AccountRoute, len(accs))
	nextFallbacks := make(map[string]string)
	for _, acc := range accs {
		drvName := acc.PrimaryDriver
		if drvName == "" {
			drvName = acc.Driver
		}
		effProxy, direct, _ := ResolveAccountEffectiveProxy(env, globalRaw, acc)
		nextRoutes[acc.ID] = AccountRoute{
			AccountID:      acc.ID,
			DriverName:     drvName,
			ProxyURL:       effProxy,
			Direct:         direct,
			AllowOnlineAPI: acc.UseOnlineAPI,
		}
		if !direct && strings.TrimSpace(effProxy) != "" {
			addSpecFallbackDomains(nextFallbacks, drvName, effProxy)
			addSpecFallbackDomains(nextFallbacks, acc.BackupDriver, effProxy)
		}
	}

	m.routeMu.Lock()
	m.accountRoutes = nextRoutes
	m.routingSynced = true
	m.routingNeedAuth = needsVault
	m.routeMu.Unlock()

	m.transport.RecalculateDomainFallbacks(nextFallbacks)
	m.transport.CloseIdleConnections()

	m.mu.RLock()
	managedList := make([]*managedDriver, 0, len(m.instances))
	customUpdaters := make([]struct {
		accID string
		drv   RouteUpdater
	}, 0)
	for accID, inst := range m.instances {
		if md, ok := inst.(*managedDriver); ok {
			managedList = append(managedList, md)
		} else if ru, ok := inst.(RouteUpdater); ok {
			customUpdaters = append(customUpdaters, struct {
				accID string
				drv   RouteUpdater
			}{accID: accID, drv: ru})
		}
	}
	m.mu.RUnlock()

	for _, md := range managedList {
		baseID := normalizeRouteAccountID(md.accountID)
		if nr, ok := nextRoutes[baseID]; ok {
			updated := nr
			updated.AccountID = md.accountID
			updated.DriverName = md.drvName
			md.setRoute(updated)
		}
	}
	for _, cu := range customUpdaters {
		baseID := normalizeRouteAccountID(cu.accID)
		if nr, ok := nextRoutes[baseID]; ok {
			updated := nr
			updated.AccountID = cu.accID
			cu.drv.UpdateAccountRoute(updated)
		}
	}
	return nil
}

// RefreshAccountRoutes 刷新路由表与 domainFallbacks，并清理受影响（或路由发生变化的）旧缓存驱动实例。
func (m *Manager) RefreshAccountRoutes(ctx context.Context, affectedAccountIDs ...string) error {
	m.routeMu.RLock()
	prevRoutes := make(map[string]AccountRoute, len(m.accountRoutes))
	for k, v := range m.accountRoutes {
		prevRoutes[k] = v
	}
	m.routeMu.RUnlock()

	if err := m.RefreshProxyRouting(ctx); err != nil {
		return err
	}

	m.routeMu.RLock()
	nextRoutes := make(map[string]AccountRoute, len(m.accountRoutes))
	for k, v := range m.accountRoutes {
		nextRoutes[k] = v
	}
	m.routeMu.RUnlock()

	evictSet := make(map[string]bool)
	if len(affectedAccountIDs) > 0 {
		for _, rawID := range affectedAccountIDs {
			baseID := normalizeRouteAccountID(rawID)
			if baseID != "" {
				evictSet[baseID] = true
				evictSet[baseID+"#backup"] = true
			}
		}
	} else {
		for id, prev := range prevRoutes {
			next, ok := nextRoutes[id]
			if !ok || prev.ProxyURL != next.ProxyURL || prev.Direct != next.Direct || prev.AllowOnlineAPI != next.AllowOnlineAPI {
				evictSet[id] = true
				evictSet[id+"#backup"] = true
			}
		}
		for id, next := range nextRoutes {
			if _, ok := prevRoutes[id]; !ok && (next.ProxyURL != "" || next.Direct) {
				evictSet[id] = true
				evictSet[id+"#backup"] = true
			}
		}
	}

	if len(evictSet) == 0 {
		return nil
	}
	evictIDs := make([]string, 0, len(evictSet))
	for id := range evictSet {
		evictIDs = append(evictIDs, id)
	}
	sort.Strings(evictIDs)

	var firstErr error
	for _, id := range evictIDs {
		if err := m.closeAccountOnly(ctx, id); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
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

// lockAccount 按账号维度串行化打开、注册与关闭操作。
// 严格锁序：始终先获取账号锁，再短时获取 m.mu；严禁在持有 m.mu 时调用 lockAccount 或执行任何 I/O。
func (m *Manager) lockAccount(accountID string) func() {
	m.accountOpMu.Lock()
	if m.accountLocks == nil {
		m.accountLocks = make(map[string]*sync.Mutex)
	}
	mu, ok := m.accountLocks[accountID]
	if !ok {
		mu = &sync.Mutex{}
		m.accountLocks[accountID] = mu
	}
	m.accountOpMu.Unlock()

	mu.Lock()
	return mu.Unlock
}

// BeginLockCleanup 开启锁箱清理准入屏障，阻止清理期间并发 OpenAccount 写入新实例；返回的 end 幂等。
func (m *Manager) BeginLockCleanup() func() {
	m.mu.Lock()
	m.lockCleanupDepth++
	m.mu.Unlock()

	var endOnce sync.Once
	return func() {
		endOnce.Do(func() {
			m.mu.Lock()
			if m.lockCleanupDepth > 0 {
				m.lockCleanupDepth--
			}
			m.mu.Unlock()
		})
	}
}

// ActiveAccountIDs 返回当前内存实例池中的账号 ID 排序快照。
func (m *Manager) ActiveAccountIDs() []string {
	m.mu.RLock()
	ids := make([]string, 0, len(m.instances))
	for id := range m.instances {
		ids = append(ids, id)
	}
	m.mu.RUnlock()
	sort.Strings(ids)
	return ids
}

// OpenAccount 解密指定账号的凭据并实例化受 core/guard 保护的 FSDriver（已缓存则直接复用）。
func (m *Manager) OpenAccount(ctx context.Context, accountID string) (FSDriver, error) {
	unlock := m.lockAccount(accountID)
	defer unlock()

	m.mu.RLock()
	if m.lockCleanupDepth > 0 || (m.cfg.Vault != nil && !m.cfg.Vault.IsUnlocked()) {
		m.mu.RUnlock()
		return nil, vault.ErrVaultLocked
	}
	if existing, ok := m.instances[accountID]; ok {
		m.mu.RUnlock()
		return existing, nil
	}
	m.mu.RUnlock()

	m.routeMu.RLock()
	baseID := normalizeRouteAccountID(accountID)
	_, hasRoute := m.accountRoutes[baseID]
	needSync := !m.routingSynced || !hasRoute || (m.routingNeedAuth && m.cfg.Vault != nil && m.cfg.Vault.IsUnlocked())
	m.routeMu.RUnlock()
	if needSync && m.cfg.Store != nil {
		_ = m.RefreshProxyRouting(ctx)
	}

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
	if m.lockCleanupDepth > 0 || (m.cfg.Vault != nil && !m.cfg.Vault.IsUnlocked()) {
		m.mu.Unlock()
		closeCtx := ctx
		if closeCtx == nil || closeCtx.Err() != nil {
			var cancel context.CancelFunc
			closeCtx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
		}
		_ = drv.Close(closeCtx)
		return nil, vault.ErrVaultLocked
	}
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

	effProxy, direct := m.resolveRouteForAccount(ctx, acc, drvName)
	if !direct && strings.TrimSpace(effProxy) != "" && hasSpec {
		for _, dom := range spec.FallbackDomains {
			m.transport.SetDomainFallbackProxy(dom, effProxy)
		}
	}

	route := AccountRoute{
		AccountID:      acc.ID,
		DriverName:     drvName,
		ProxyURL:       effProxy,
		Direct:         direct,
		AllowOnlineAPI: acc.UseOnlineAPI,
	}
	runner := guard.NewRunner(guard.Config{
		AccountID:  acc.ID,
		DriverName: drvName,
		Logger:     m.logger,
	})

	if hasSpec && spec.InstantiateCustom != nil {
		customDrv, handled, customErr := spec.InstantiateCustom(ctx, CustomDriverDeps{
			Account:               acc,
			SanitizedAdditionJSON: cleanJSON,
			HTTPClient:            m.httpCli,
			Route:                 route,
			Runner:                runner,
			IdleTimeout:           runner.IdleTimeout(),
		})
		if customErr != nil {
			return nil, customErr
		}
		if handled {
			return customDrv, nil
		}
	}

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

// RegisterCustomDriver 允许测试或自定义驱动（如配对节点）注册到管理器实例池；
// 处于锁箱清理屏障或保险箱已锁定时拒绝写入并返回 vault.ErrVaultLocked。
func (m *Manager) RegisterCustomDriver(accountID string, d FSDriver) error {
	unlock := m.lockAccount(accountID)
	defer unlock()

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.lockCleanupDepth > 0 || (m.cfg.Vault != nil && !m.cfg.Vault.IsUnlocked()) {
		return vault.ErrVaultLocked
	}
	m.instances[accountID] = d
	return nil
}

// ReplaceCustomDriver 在按账号串行锁与实例池锁内校验锁箱清理屏障、解锁态及当前实例所有权：
// 处于锁箱态或原实例已被移除时返回 (nil, false, vault.ErrVaultLocked)；
// 解锁态下若已被并发替换为另一非空实例则返回 (cur, false, nil)；
// 否则原子写入 replacement 并返回 (replacement, true, nil)。
func (m *Manager) ReplaceCustomDriver(accountID string, expectedExisting, replacement FSDriver) (FSDriver, bool, error) {
	unlock := m.lockAccount(accountID)
	defer unlock()

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.lockCleanupDepth > 0 || (m.cfg.Vault != nil && !m.cfg.Vault.IsUnlocked()) {
		return nil, false, vault.ErrVaultLocked
	}
	if expectedExisting != nil {
		cur, exists := m.instances[accountID]
		if !exists || cur == nil {
			return nil, false, vault.ErrVaultLocked
		}
		if cur != expectedExisting {
			return cur, false, nil
		}
	}
	m.instances[accountID] = replacement
	return replacement, true, nil
}

// ResetNetworkState 关闭底层直连及代理连接池中的全部空闲连接，供网络切换或一键自愈时立即清除陈旧 TCP 会话。
func (m *Manager) ResetNetworkState() {
	if m == nil || m.transport == nil {
		return
	}
	m.transport.CloseIdleConnections()
}

// TransportStats 返回底层策略传输器的断线重试与空闲连接池重置统计。
func (m *Manager) TransportStats() TransportHealStats {
	if m == nil || m.transport == nil {
		return TransportHealStats{}
	}
	return m.transport.Stats()
}

func (m *Manager) closeAccountOnly(ctx context.Context, accountID string) error {
	unlock := m.lockAccount(accountID)
	defer unlock()

	m.mu.RLock()
	d, ok := m.instances[accountID]
	m.mu.RUnlock()
	if !ok {
		return nil
	}
	if err := d.Close(ctx); err != nil {
		return err
	}
	m.mu.Lock()
	if m.instances[accountID] == d {
		delete(m.instances, accountID)
	}
	m.mu.Unlock()
	return nil
}

// CloseAccount 卸载并关闭指定账号驱动实例，同时按最新账号与全局代理配置重算域兜底代理表。
func (m *Manager) CloseAccount(ctx context.Context, accountID string) error {
	err := m.closeAccountOnly(ctx, accountID)
	if m.cfg.Store != nil {
		rCtx := ctx
		var cancel context.CancelFunc
		if rCtx == nil || rCtx.Err() != nil {
			rCtx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
		}
		_ = m.RefreshProxyRouting(rCtx)
	}
	return err
}

type managedDriver struct {
	accountID string
	drvName   string
	routeMu   sync.RWMutex
	route     AccountRoute
	raw       rockpanfacade.Driver
	spec      AdapterSpec
	runner    *guard.Runner
	httpCli   *http.Client

	objMu    sync.RWMutex
	objCache map[string]rockpanfacade.Obj
}

var (
	_ VideoStreamProvider        = (*managedDriver)(nil)
	_ VideoStreamSupportReporter = (*managedDriver)(nil)
)

func (d *managedDriver) SupportsVideoStreams() bool {
	switch d.drvName {
	case "BaiduNetdisk", "AliyundriveOpen", "Aliyundrive", "139Yun":
		return true
	default:
		return false
	}
}

func (d *managedDriver) redirectCookieDomains() []string {
	switch d.drvName {
	case "BaiduNetdisk":
		return []string{".baidu.com", ".baidupcs.com"}
	default:
		return nil
	}
}

func (d *managedDriver) ListVideoStreams(ctx context.Context, relPath string) ([]VideoStreamVariant, error) {
	cleanP := cleanRelPath(relPath)
	if d.drvName == "BaiduNetdisk" {
		return d.listBaiduOAuthVideoStreams(ctx, cleanP)
	}
	otherDrv, ok := d.raw.(rockpanfacade.Other)
	if !ok {
		return nil, nil
	}
	var out []VideoStreamVariant
	err := d.runner.DoMeta(ctx, "video_streams", cleanP, func(callCtx context.Context) error {
		rCtx := WithAccountRoute(callCtx, d.currentRoute())
		obj, err := d.resolveObjUnlocked(rCtx, cleanP)
		if err != nil {
			return err
		}
		if obj.IsDir() {
			return errs.Wrap(errs.ErrIsDir, d.drvName, "video_streams", nil)
		}
		res, oErr := otherDrv.Other(rCtx, rockpanfacade.OtherArgs{
			Obj:    obj,
			Method: "video_preview",
		})
		if oErr != nil {
			if errors.Is(oErr, errs.ErrOutboundBlocked) {
				return oErr
			}
			return nil
		}
		out = ParseVideoPreviewVariants(res)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (d *managedDriver) listBaiduOAuthVideoStreams(ctx context.Context, cleanP string) ([]VideoStreamVariant, error) {
	var (
		accessToken string
		rootFolder  string
	)
	err := d.runner.DoMeta(ctx, "video_streams", cleanP, func(callCtx context.Context) error {
		rCtx := WithAccountRoute(callCtx, d.currentRoute())
		obj, err := d.resolveObjUnlocked(rCtx, cleanP)
		if err != nil {
			return err
		}
		if obj.IsDir() {
			return errs.Wrap(errs.ErrIsDir, d.drvName, "video_streams", nil)
		}
		var cfg struct {
			AccessToken    string `json:"access_token"`
			RootFolderPath string `json:"root_folder_path"`
		}
		if st := d.raw.GetStorage(); st != nil && strings.TrimSpace(st.Addition) != "" {
			_ = json.Unmarshal([]byte(st.Addition), &cfg)
		}
		if cfg.AccessToken == "" {
			if add := d.raw.GetAddition(); add != nil {
				if rawBytes, mErr := json.Marshal(add); mErr == nil {
					_ = json.Unmarshal(rawBytes, &cfg)
				}
			}
		}
		accessToken = strings.TrimSpace(cfg.AccessToken)
		rootFolder = cleanRelPath(cfg.RootFolderPath)
		return nil
	})
	if err != nil || accessToken == "" {
		return nil, err
	}
	cloudPath := cleanP
	if rootFolder != "/" {
		cloudPath = stdpath.Join(rootFolder, strings.TrimPrefix(cleanP, "/"))
	}
	specs := []struct {
		quality string
		label   string
		streamT string
	}{
		{quality: "1080p", label: "1080P", streamT: "M3U8_AUTO_1080"},
		{quality: "720p", label: "720P", streamT: "M3U8_AUTO_720"},
		{quality: "480p", label: "480P", streamT: "M3U8_AUTO_480"},
	}
	out := make([]VideoStreamVariant, 0, len(specs))
	for _, sp := range specs {
		streamType := sp.streamT
		tok := accessToken
		out = append(out, VideoStreamVariant{
			Quality: sp.quality,
			Label:   sp.label,
			Format:  "hls",
			LazyFetch: func(callCtx context.Context) (string, string, http.Header, error) {
				return d.fetchBaiduOAuthM3U8(callCtx, cleanP, cloudPath, tok, streamType)
			},
		})
	}
	return out, nil
}

func (d *managedDriver) fetchBaiduOAuthM3U8(ctx context.Context, cleanP, cloudPath, accessToken, streamType string) (string, string, http.Header, error) {
	policy := HLSFetchPolicyFromContext(ctx)
	var (
		playlist string
		baseURL  string
		outHdr   http.Header
	)
	err := d.runner.DoMeta(ctx, "video_stream", cleanP, func(callCtx context.Context) error {
		rCtx := WithAccountRoute(callCtx, d.currentRoute())
		q := url.Values{}
		q.Set("method", "streaming")
		q.Set("access_token", accessToken)
		q.Set("path", cloudPath)
		q.Set("type", streamType)
		reqURL := "https://pan.baidu.com/rest/2.0/xpan/file?" + q.Encode()
		parsedReqURL, uErr := url.Parse(reqURL)
		if uErr != nil {
			return errs.WrapWithDetail(errs.ErrOutboundBlocked, d.drvName, "video_stream", "invalid_url", "HLS 上游地址非法", uErr)
		}
		if vErr := ValidateHLSUpstreamURL(parsedReqURL, policy.AllowLoopback); vErr != nil {
			return vErr
		}
		if policy.OnInitialURL != nil {
			policy.OnInitialURL(reqURL)
		}
		req, reqErr := http.NewRequestWithContext(rCtx, http.MethodGet, reqURL, nil)
		if reqErr != nil {
			return errs.Wrap(errs.ErrNetwork, d.drvName, "video_stream", reqErr)
		}
		req.Header.Set("User-Agent", "pan.baidu.com")
		req.Header.Set("Accept-Encoding", "identity")
		cli := NewHLSGuardedClient(rCtx, d.httpCli, ".baidu.com", ".baidupcs.com")
		resp, doErr := cli.Do(req)
		if doErr != nil {
			if errors.Is(doErr, errs.ErrOutboundBlocked) {
				return doErr
			}
			return errs.Wrap(errs.ErrNetwork, d.drvName, "video_stream", doErr)
		}
		raw, rdErr := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
		_ = resp.Body.Close()
		if rdErr != nil {
			return errs.Wrap(errs.ErrNetwork, d.drvName, "video_stream", rdErr)
		}
		if resp.StatusCode >= 400 {
			return errs.Wrap(errs.ErrNotSupported, d.drvName, "video_stream", fmt.Errorf("HTTP %d", resp.StatusCode))
		}
		body := strings.TrimSpace(string(raw))
		if !strings.HasPrefix(body, "#EXTM3U") {
			return errs.WrapWithDetail(errs.ErrNotSupported, d.drvName, "video_stream", "invalid_m3u8", "百度开放平台未返回有效 M3U8", nil)
		}
		playlist = body
		if resp.Request != nil && resp.Request.URL != nil {
			baseURL = resp.Request.URL.String()
		} else {
			baseURL = reqURL
		}
		outHdr = make(http.Header)
		outHdr.Set("User-Agent", "pan.baidu.com")
		outHdr.Set("Accept-Encoding", "identity")
		return nil
	})
	return playlist, baseURL, outHdr, err
}

// ParseVideoPreviewVariants 通用解析上游 OpenList Other("video_preview") 响应（覆盖阿里云盘、移动云盘等）。
func ParseVideoPreviewVariants(raw any) []VideoStreamVariant {
	if raw == nil {
		return nil
	}
	var payload []byte
	switch v := raw.(type) {
	case []byte:
		payload = v
	case json.RawMessage:
		payload = v
	case string:
		payload = []byte(v)
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return nil
		}
		payload = b
	}
	var decoded any
	if err := json.Unmarshal(payload, &decoded); err != nil {
		return nil
	}

	seen := make(map[string]struct{})
	var out []VideoStreamVariant
	addVariant := func(quality, label, rawURL string) {
		u := strings.TrimSpace(rawURL)
		if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
			return
		}
		if _, dup := seen[u]; dup {
			return
		}
		seen[u] = struct{}{}
		q := normalizeStreamQuality(quality)
		if label == "" {
			label = qualityDisplayLabel(q)
		}
		format := "hls"
		lu := strings.ToLower(u)
		if !strings.Contains(lu, "m3u8") && (strings.Contains(lu, ".mp4") && !strings.Contains(lu, "live_transcoding")) {
			format = "mp4"
		}
		out = append(out, VideoStreamVariant{
			Quality: q,
			Label:   label,
			Format:  format,
			URL:     u,
		})
	}

	var walk func(node any)
	walk = func(node any) {
		switch x := node.(type) {
		case map[string]any:
			if list, ok := x["live_transcoding_task_list"].([]any); ok {
				for _, it := range list {
					m, ok := it.(map[string]any)
					if !ok {
						continue
					}
					status, _ := m["status"].(string)
					if status != "" && !strings.EqualFold(status, "finished") {
						continue
					}
					tid, _ := m["template_id"].(string)
					u, _ := m["url"].(string)
					if u != "" {
						addVariant(tid, "", u)
					}
				}
			}
			for _, key := range []string{"playUrl", "play_url", "m3u8", "hlsUrl", "hls_url", "videoUrl", "video_url", "url"} {
				if s, ok := x[key].(string); ok && strings.TrimSpace(s) != "" {
					q, _ := x["template_id"].(string)
					if q == "" {
						q, _ = x["quality"].(string)
					}
					if q == "" {
						q, _ = x["definition"].(string)
					}
					if q == "" {
						q, _ = x["resolution"].(string)
					}
					addVariant(q, "", s)
				}
			}
			for _, key := range []string{"video_preview_play_info", "data", "videoPreviewInfos", "list", "items", "transcodingList", "streamList"} {
				if child, ok := x[key]; ok {
					walk(child)
				}
			}
		case []any:
			for _, it := range x {
				walk(it)
			}
		}
	}
	walk(decoded)

	sort.SliceStable(out, func(i, j int) bool {
		return streamQualityRank(out[i].Quality) > streamQualityRank(out[j].Quality)
	})
	return out
}

func normalizeStreamQuality(raw string) string {
	s := strings.ToUpper(strings.TrimSpace(raw))
	switch s {
	case "UHD", "4K", "2160", "2160P":
		return "2160p"
	case "QHD", "2K", "1440", "1440P":
		return "1440p"
	case "FHD", "1080", "1080P", "M3U8_AUTO_1080":
		return "1080p"
	case "HD", "720", "720P", "M3U8_AUTO_720":
		return "720p"
	case "SD", "540", "540P":
		return "540p"
	case "480", "480P", "M3U8_AUTO_480":
		return "480p"
	case "LD", "360", "360P":
		return "360p"
	case "":
		return "auto"
	default:
		return strings.ToLower(s)
	}
}

func qualityDisplayLabel(q string) string {
	switch q {
	case "2160p":
		return "4K"
	case "1440p":
		return "2K"
	case "1080p":
		return "1080P"
	case "720p":
		return "720P"
	case "540p":
		return "540P"
	case "480p":
		return "480P"
	case "360p":
		return "360P"
	default:
		return "自动"
	}
}

func streamQualityRank(q string) int {
	switch q {
	case "2160p":
		return 2160
	case "1440p":
		return 1440
	case "1080p":
		return 1080
	case "720p":
		return 720
	case "540p":
		return 540
	case "480p":
		return 480
	case "360p":
		return 360
	case "auto":
		return 100
	default:
		return 1
	}
}

func (d *managedDriver) currentRoute() AccountRoute {
	d.routeMu.RLock()
	r := d.route
	d.routeMu.RUnlock()
	return r
}

func (d *managedDriver) setRoute(r AccountRoute) {
	d.routeMu.Lock()
	d.route = r
	d.routeMu.Unlock()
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
		rCtx := WithAccountRoute(callCtx, d.currentRoute())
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
		rCtx := WithAccountRoute(callCtx, d.currentRoute())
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
		rCtx := WithAccountRoute(callCtx, d.currentRoute())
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
	streamCtx, cancel := context.WithCancel(WithAccountRoute(ctx, d.currentRoute()))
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
	if req.Header.Get("Accept-Encoding") == "" {
		req.Header.Set("Accept-Encoding", "identity")
	}
	if start > 0 || length >= 0 {
		if length > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, start+length-1))
		} else if start > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", start))
		}
	}

	cli := NewRedirectHeaderPreservingClient(d.httpCli, d.redirectCookieDomains()...)
	resp, err := cli.Do(req)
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
		rCtx := WithAccountRoute(callCtx, d.currentRoute())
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
		rCtx := WithAccountRoute(callCtx, d.currentRoute())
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
		rCtx := WithAccountRoute(callCtx, d.currentRoute())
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
		rCtx := WithAccountRoute(callCtx, d.currentRoute())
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
		rCtx, cancel := context.WithCancel(WithAccountRoute(callCtx, d.currentRoute()))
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
		rCtx := WithAccountRoute(callCtx, d.currentRoute())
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
		rCtx := WithAccountRoute(callCtx, d.currentRoute())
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

// InvalidatePathCache 清除指定相对路径及其子树在驱动对象缓存中的节点，确保下次 List/Stat 实时访问云端。
func (d *managedDriver) InvalidatePathCache(relPath string) {
	if d == nil {
		return
	}
	d.invalidatePrefix(cleanRelPath(relPath))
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
		ID:       o.GetID(),
		Path:     cleanP,
		Name:     o.GetName(),
		Size:     o.GetSize(),
		ModTime:  o.ModTime(),
		IsDir:    o.IsDir(),
		Hash:     extractNativeHash(o),
		ThumbURL: extractNativeThumb(o),
	}
}

// extractNativeThumb 通过结构化类型断言读取上游对象的 Thumb() 并支持递归解包，不依赖上游私有包导入。
func extractNativeThumb(o rockpanfacade.Obj) string {
	if o == nil || o.IsDir() {
		return ""
	}
	type thumbGetter interface{ Thumb() string }
	type objUnwrapper interface{ Unwrap() rockpanfacade.Obj }
	cur := o
	for depth := 0; cur != nil && depth < 8; depth++ {
		if tg, ok := cur.(thumbGetter); ok {
			if u := strings.TrimSpace(tg.Thumb()); u != "" {
				return u
			}
		}
		uw, ok := cur.(objUnwrapper)
		if !ok {
			break
		}
		next := uw.Unwrap()
		if next == nil || next == cur {
			break
		}
		cur = next
	}
	return ""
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
	if errors.Is(err, errs.ErrOutboundBlocked) {
		return err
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
