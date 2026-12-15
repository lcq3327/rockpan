package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
	"github.com/lcq3327/rockpan/core/xfer"
)

type apiSlowReader struct {
	ctx   context.Context
	data  []byte
	pos   int
	step  int
	delay time.Duration
}

func (sr *apiSlowReader) Read(p []byte) (int, error) {
	if sr.pos >= len(sr.data) {
		return 0, io.EOF
	}
	select {
	case <-sr.ctx.Done():
		return 0, sr.ctx.Err()
	case <-time.After(sr.delay):
	}
	n := sr.step
	if n > len(p) {
		n = len(p)
	}
	if sr.pos+n > len(sr.data) {
		n = len(sr.data) - sr.pos
	}
	copy(p, sr.data[sr.pos:sr.pos+n])
	sr.pos += n
	return n, nil
}

type apiGatedDriver struct {
	*fakedriver.FakeDriver
	raw       []byte
	fast      atomic.Bool
	startedCh chan struct{}
	once      sync.Once
}

func (d *apiGatedDriver) ResolveLink(_ context.Context, relPath string, hdr http.Header) (*driver.ResolvedLink, error) {
	if relPath != "/movie.bin" {
		return d.FakeDriver.ResolveLink(context.Background(), relPath, hdr)
	}
	return &driver.ResolvedLink{
		Policy:        driver.LinkMustProxy,
		ContentLength: int64(len(d.raw)),
		Header:        make(http.Header),
		OpenRange: func(ctx context.Context, start, length int64) (io.ReadCloser, error) {
			if start >= int64(len(d.raw)) {
				return io.NopCloser(bytes.NewReader(nil)), nil
			}
			end := int64(len(d.raw))
			if length > 0 && start+length < end {
				end = start + length
			}
			slice := d.raw[start:end]
			if d.fast.Load() {
				return io.NopCloser(bytes.NewReader(slice)), nil
			}
			d.once.Do(func() {
				close(d.startedCh)
			})
			return io.NopCloser(&apiSlowReader{
				ctx:   ctx,
				data:  slice,
				step:  16 * 1024,
				delay: 30 * time.Millisecond,
			}), nil
		},
	}, nil
}

func doAuthedAPI(t *testing.T, cli *http.Client, srv *Server, method, path string, body any) (int, []byte) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, srv.BaseURL()+path, reader)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
	req.Header.Set("X-RockPan-Client", "webview")
	if method != http.MethodGet && method != http.MethodHead {
		req.Header.Set("Origin", srv.BaseURL())
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := cli.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, raw
}

func TestThrottleAndNetworkPolicyAPIEndpoints(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "api_throttle.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	accID := "acc-api-thr"
	if err := st.SaveAccountWithCredential(ctx, store.Account{
		ID:            accID,
		Driver:        "Quark",
		Label:         "限速测试盘",
		PrimaryDriver: "Quark",
	}, store.Credential{
		AccountID: accID,
		Cipher:    []byte{1},
		Nonce:     []byte("123456789012"),
	}); err != nil {
		t.Fatal(err)
	}

	payload := make([]byte, 1024*1024)
	for i := range payload {
		payload[i] = byte(i % 251)
	}
	wantHash := sha256.Sum256(payload)
	baseFake := fakedriver.New(accID, "Quark", nil)
	_ = baseFake.Put(ctx, "/", "movie.bin", bytes.NewReader(payload), int64(len(payload)), time.Now())
	_ = baseFake.Put(ctx, "/", "manual.bin", bytes.NewReader(payload), int64(len(payload)), time.Now())

	drv := &apiGatedDriver{
		FakeDriver: baseFake,
		raw:        payload,
		startedCh:  make(chan struct{}),
	}

	v := vfs.New(vfs.Config{StagingDir: filepath.Join(tmp, "stage")})
	if err := v.Mount(store.Mount{ID: "mnt-q", AccountID: accID, VFSPath: "/quark", Profile: "docs"}, drv); err != nil {
		t.Fatal(err)
	}

	eng := xfer.NewEngine(xfer.Config{
		Store:               st,
		VFS:                 v,
		MaxConcurrent:       2,
		IdleTimeout:         5 * time.Second,
		ChunkSize:           256 * 1024,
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

	// 1. 未鉴权访问必须 401。
	unauthResp, err := cli.Get(srv.BaseURL() + "/api/xfer/limits")
	if err != nil {
		t.Fatal(err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("未授权访问 /api/xfer/limits 期望 401，实际=%d", unauthResp.StatusCode)
	}

	// 2. 全局限速查询、校验、部分更新与持久化。
	code, raw := doAuthedAPI(t, cli, srv, http.MethodGet, "/api/xfer/limits", nil)
	if code != http.StatusOK {
		t.Fatalf("GET /api/xfer/limits 失败: %d %s", code, string(raw))
	}
	var limDTO RateLimitsDTO
	_ = json.Unmarshal(raw, &limDTO)
	if limDTO.GlobalUploadBPS != 0 || limDTO.GlobalDownloadBPS != 0 {
		t.Fatalf("初始限速应为 0: %+v", limDTO)
	}

	code, _ = doAuthedAPI(t, cli, srv, http.MethodPost, "/api/xfer/limits", map[string]any{})
	if code != http.StatusBadRequest {
		t.Fatalf("空限速载荷期望 400，实际=%d", code)
	}
	code, _ = doAuthedAPI(t, cli, srv, http.MethodPost, "/api/xfer/limits", map[string]any{"global_download_bps": -100})
	if code != http.StatusBadRequest {
		t.Fatalf("负数限速期望 400，实际=%d", code)
	}

	code, raw = doAuthedAPI(t, cli, srv, http.MethodPost, "/api/xfer/limits", map[string]any{
		"global_upload_bps":   256 * 1024,
		"global_download_bps": 512 * 1024,
	})
	if code != http.StatusOK {
		t.Fatalf("POST /api/xfer/limits 失败: %d %s", code, string(raw))
	}
	// 部分更新仅传 download，upload 应保留 256 KiB/s。
	code, raw = doAuthedAPI(t, cli, srv, http.MethodPost, "/api/xfer/limits", map[string]any{
		"global_download_bps": 768 * 1024,
	})
	if code != http.StatusOK {
		t.Fatalf("部分更新 /api/xfer/limits 失败: %d %s", code, string(raw))
	}
	_ = json.Unmarshal(raw, &limDTO)
	if limDTO.GlobalUploadBPS != 256*1024 || limDTO.GlobalDownloadBPS != 768*1024 {
		t.Fatalf("部分更新后限速值异常: %+v", limDTO)
	}
	if prefRaw, pErr := st.GetPref(ctx, xfer.PrefXferLimits); pErr != nil || prefRaw == "" {
		t.Fatalf("限速配置未持久化到 store: err=%v", pErr)
	}
	// 放开全局限速以加速后续网络切换测试。
	_, _ = doAuthedAPI(t, cli, srv, http.MethodPost, "/api/xfer/limits", map[string]any{
		"global_upload_bps":   0,
		"global_download_bps": 0,
	})

	// 3. 单任务限速不存在返回 404，负数返回 400，正常任务在 XferTaskDTO 回显 limit_bps。
	code, _ = doAuthedAPI(t, cli, srv, http.MethodPost, "/api/xfer/tasks/no-such-task/limit", map[string]any{"limit_bps": 1024})
	if code != http.StatusNotFound {
		t.Fatalf("不存在任务设置限速期望 404，实际=%d", code)
	}

	manualDst := filepath.Join(tmp, "manual.bin")
	manualTask, err := eng.Enqueue(ctx, accID, "download", manualDst, "/quark/manual.bin")
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.Pause(ctx, manualTask.ID); err != nil {
		t.Fatal(err)
	}

	code, _ = doAuthedAPI(t, cli, srv, http.MethodPost, "/api/xfer/tasks/"+manualTask.ID+"/limit", map[string]any{"limit_bps": -1})
	if code != http.StatusBadRequest {
		t.Fatalf("单任务负数限速期望 400，实际=%d", code)
	}
	code, raw = doAuthedAPI(t, cli, srv, http.MethodPost, "/api/xfer/tasks/"+manualTask.ID+"/limit", map[string]any{"limit_bps": 262144})
	if code != http.StatusOK {
		t.Fatalf("设置单任务限速失败: %d %s", code, string(raw))
	}

	// 4. 仅 Wi-Fi 网络策略与网络切换上报联动在途任务挂起/恢复。
	code, _ = doAuthedAPI(t, cli, srv, http.MethodPost, "/api/xfer/network-policy", map[string]any{})
	if code != http.StatusBadRequest {
		t.Fatalf("空 network-policy 载荷期望 400，实际=%d", code)
	}
	code, raw = doAuthedAPI(t, cli, srv, http.MethodPost, "/api/xfer/network-policy", map[string]any{"wifi_only": true})
	if code != http.StatusOK {
		t.Fatalf("开启 wifi_only 失败: %d %s", code, string(raw))
	}
	var polDTO NetworkPolicyDTO
	_ = json.Unmarshal(raw, &polDTO)
	if !polDTO.WifiOnly {
		t.Fatalf("期望 wifi_only=true: %+v", polDTO)
	}

	activeDst := filepath.Join(tmp, "movie.bin")
	activeTask, err := eng.Enqueue(ctx, accID, "download", activeDst, "/quark/movie.bin")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-drv.startedCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("等待受控下载任务启动超时")
	}

	code, _ = doAuthedAPI(t, cli, srv, http.MethodPost, "/api/xfer/network-state", map[string]any{"network_type": ""})
	if code != http.StatusBadRequest {
		t.Fatalf("空 network_type 期望 400，实际=%d", code)
	}

	code, raw = doAuthedAPI(t, cli, srv, http.MethodPost, "/api/xfer/network-state", map[string]any{"network_type": "cellular"})
	if code != http.StatusOK {
		t.Fatalf("上报蜂窝网络失败: %d %s", code, string(raw))
	}
	_ = json.Unmarshal(raw, &polDTO)
	if !polDTO.PausedByNetwork || !polDTO.Blocked || polDTO.NetworkType != "cellular" || !polDTO.Metered {
		t.Fatalf("蜂窝网络策略快照异常: %+v", polDTO)
	}

	// 轮询任务列表验证 XferTaskDTO 携带 limit_bps 与 paused_by_network。
	deadline := time.Now().Add(3 * time.Second)
	var sawNetPaused, sawLimit bool
	for time.Now().Before(deadline) {
		_, listRaw := doAuthedAPI(t, cli, srv, http.MethodGet, "/api/xfer/tasks", nil)
		var resp struct {
			Tasks []XferTaskDTO `json:"tasks"`
		}
		_ = json.Unmarshal(listRaw, &resp)
		sawNetPaused = false
		sawLimit = false
		for _, item := range resp.Tasks {
			if item.ID == activeTask.ID && item.Status == "paused" && item.PausedByNetwork {
				sawNetPaused = true
			}
			if item.ID == manualTask.ID && item.LimitBPS == 262144 && !item.PausedByNetwork {
				sawLimit = true
			}
		}
		if sawNetPaused && sawLimit {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	if !sawNetPaused || !sawLimit {
		t.Fatalf("XferTaskDTO 字段校验失败: sawNetPaused=%v sawLimit=%v", sawNetPaused, sawLimit)
	}

	// 连回非计费 Wi-Fi，任务自动恢复完成，手动暂停任务保持暂停。
	drv.fast.Store(true)
	code, raw = doAuthedAPI(t, cli, srv, http.MethodPost, "/api/xfer/network-state", map[string]any{
		"network_type": "wifi",
		"metered":      false,
	})
	if code != http.StatusOK {
		t.Fatalf("切回 Wi-Fi 失败: %d %s", code, string(raw))
	}
	_ = json.Unmarshal(raw, &polDTO)
	if polDTO.PausedByNetwork || polDTO.Blocked {
		t.Fatalf("切回非计费 Wi-Fi 后应解除阻断: %+v", polDTO)
	}

	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		got, gErr := st.GetXferTask(ctx, activeTask.ID)
		if gErr == nil && got.Status == "done" {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	finalActive, _ := st.GetXferTask(ctx, activeTask.ID)
	finalManual, _ := st.GetXferTask(ctx, manualTask.ID)
	if finalActive.Status != "done" || finalManual.Status != "paused" {
		t.Fatalf("Wi-Fi 恢复状态异常: active=%+v manual=%+v", finalActive, finalManual)
	}
	_ = wantHash
}
