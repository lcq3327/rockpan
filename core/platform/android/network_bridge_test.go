package android

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/vfs"
)

type bridgeSlowReader struct {
	ctx   context.Context
	data  []byte
	pos   int
	step  int
	delay time.Duration
}

func (r *bridgeSlowReader) Read(p []byte) (int, error) {
	if r.pos >= len(r.data) {
		return 0, io.EOF
	}
	select {
	case <-r.ctx.Done():
		return 0, r.ctx.Err()
	case <-time.After(r.delay):
	}
	n := r.step
	if n > len(p) {
		n = len(p)
	}
	if r.pos+n > len(r.data) {
		n = len(r.data) - r.pos
	}
	copy(p, r.data[r.pos:r.pos+n])
	r.pos += n
	return n, nil
}

type bridgeGatedDriver struct {
	*fakedriver.FakeDriver
	raw       []byte
	fast      atomic.Bool
	startedCh chan struct{}
	once      sync.Once
}

func (d *bridgeGatedDriver) ResolveLink(_ context.Context, relPath string, hdr http.Header) (*driver.ResolvedLink, error) {
	if relPath != "/video.bin" {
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
			return io.NopCloser(&bridgeSlowReader{
				ctx:   ctx,
				data:  slice,
				step:  16 * 1024,
				delay: 30 * time.Millisecond,
			}), nil
		},
	}, nil
}

func TestNormalizeAndroidNetTypeAndNilEngine(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"wifi", NetworkTypeWiFi},
		{"Wi-Fi", NetworkTypeWiFi},
		{"wlan", NetworkTypeWiFi},
		{"cellular", NetworkTypeCellular},
		{"5G", NetworkTypeCellular},
		{"mobile", NetworkTypeCellular},
		{"ethernet", NetworkTypeEthernet},
		{"eth", NetworkTypeEthernet},
		{"none", NetworkTypeNone},
		{"offline", NetworkTypeNone},
		{"sat", NetworkTypeUnknown},
	}
	for _, tc := range cases {
		if got := normalizeAndroidNetType(tc.in); got != tc.want {
			t.Fatalf("normalizeAndroidNetType(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	raw := handleSetNetworkBridge(nil, BridgeRequest{Op: "set_network", NetworkType: "5G"})
	var env struct {
		OK   bool                 `json:"ok"`
		Data NetworkStateSnapshot `json:"d"`
	}
	if err := json.Unmarshal([]byte(raw), &env); err != nil || !env.OK {
		t.Fatalf("handleSetNetworkBridge(nil) 解析失败: %s err=%v", raw, err)
	}
	if env.Data.NetworkType != NetworkTypeCellular || !env.Data.Metered {
		t.Fatalf("蜂窝默认应推断 metered=true: %+v", env.Data)
	}
}

func TestSetNetworkBridgeLifecycleWithRuntime(t *testing.T) {
	vault.ClearAndroidHardwareKEK()
	tmp := t.TempDir()
	rt := NewRuntime()
	t.Cleanup(func() {
		_ = rt.Stop()
		vault.ClearAndroidHardwareKEK()
	})

	seedB64 := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x5A}, 32))
	autoRestore := false
	startCfg, _ := json.Marshal(StartConfig{
		DataDir:           filepath.Join(tmp, "data"),
		CacheDir:          filepath.Join(tmp, "cache"),
		KeystoreSeedB64:   seedB64,
		AutoRestoreMounts: &autoRestore,
	})
	startRaw := rt.StartJSON(string(startCfg))
	if !json.Valid([]byte(startRaw)) {
		t.Fatalf("StartJSON 返回非 JSON: %s", startRaw)
	}

	ctx := context.Background()
	payload := make([]byte, 1024*1024)
	for i := range payload {
		payload[i] = byte(i % 251)
	}
	wantHash := sha256.Sum256(payload)

	baseFake := fakedriver.New("acc-net-1", "Quark", nil)
	_ = baseFake.Put(ctx, "/", "video.bin", bytes.NewReader(payload), int64(len(payload)), time.Now())
	_ = baseFake.Put(ctx, "/", "manual.bin", bytes.NewReader(payload), int64(len(payload)), time.Now())
	drv := &bridgeGatedDriver{
		FakeDriver: baseFake,
		raw:        payload,
		startedCh:  make(chan struct{}),
	}

	_ = rt.Store().SaveAccountWithCredential(ctx, store.Account{
		ID:            "acc-net-1",
		Driver:        "Quark",
		Label:         "手机网盘",
		PrimaryDriver: "Quark",
		Status:        "ok",
	}, store.Credential{
		AccountID: "acc-net-1",
		Cipher:    []byte{1, 2, 3},
		Nonce:     []byte("123456789012"),
	})
	mnt := store.Mount{
		ID:        "mnt-net-1",
		AccountID: "acc-net-1",
		VFSPath:   "/quark",
		Profile:   vfs.ProfileDocs,
	}
	_ = rt.Store().SaveMount(ctx, mnt)
	if err := rt.VFS().Mount(mnt, drv); err != nil {
		t.Fatal(err)
	}

	rt.mu.RLock()
	eng := rt.xferEng
	rt.mu.RUnlock()
	if eng == nil {
		t.Fatalf("Android Runtime 必须初始化 xferEng")
	}
	if err := eng.SetWifiOnly(ctx, true); err != nil {
		t.Fatal(err)
	}

	// 手动暂停任务 B。
	manualDst := filepath.Join(tmp, "manual.bin")
	manualTask, err := eng.Enqueue(ctx, "acc-net-1", "download", manualDst, "/quark/manual.bin")
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.Pause(ctx, manualTask.ID); err != nil {
		t.Fatal(err)
	}

	// 在途任务 A。
	activeDst := filepath.Join(tmp, "video.bin")
	activeTask, err := eng.Enqueue(ctx, "acc-net-1", "download", activeDst, "/quark/video.bin")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-drv.startedCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("等待下载进入传输态超时")
	}

	callSetNet := func(netType string, metered bool) NetworkStateSnapshot {
		t.Helper()
		b, _ := json.Marshal(BridgeRequest{
			Op:          "set_network",
			NetworkType: netType,
			IsMetered:   &metered,
		})
		raw := rt.CallJSON(string(b))
		var env struct {
			OK   bool                 `json:"ok"`
			Data NetworkStateSnapshot `json:"d"`
		}
		if err := json.Unmarshal([]byte(raw), &env); err != nil || !env.OK {
			t.Fatalf("set_network(%s, %v) 失败: %s err=%v", netType, metered, raw, err)
		}
		return env.Data
	}

	// 1. 切蜂窝网络 -> 自动挂起在途任务。
	snap := callSetNet("cellular", true)
	if !snap.PausedByNetwork || !snap.Blocked || snap.NetworkType != "cellular" {
		t.Fatalf("切蜂窝网络状态异常: %+v", snap)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tSnap, err := rt.Store().GetXferTask(ctx, activeTask.ID)
		if err == nil && tSnap.Status == "paused" {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	if got, _ := rt.Store().GetXferTask(ctx, activeTask.ID); got.Status != "paused" {
		t.Fatalf("切蜂窝后任务 A 应为 paused，实际: %+v", got)
	}
	if !eng.IsTaskPausedByNetwork(activeTask.ID) || eng.IsTaskPausedByNetwork(manualTask.ID) {
		t.Fatalf("网络挂起标记区分异常: active=%v manual=%v",
			eng.IsTaskPausedByNetwork(activeTask.ID), eng.IsTaskPausedByNetwork(manualTask.ID))
	}

	// 2. 切计费 Wi-Fi 维持阻塞。
	snap = callSetNet("wifi", true)
	if !snap.Blocked || !snap.PausedByNetwork {
		t.Fatalf("计费 Wi-Fi 应保持阻塞: %+v", snap)
	}

	// 3. 连回非计费 Wi-Fi -> 自动恢复任务 A 至 done，绝不误恢复手动暂停任务 B。
	drv.fast.Store(true)
	snap = callSetNet("wifi", false)
	if snap.Blocked || snap.PausedByNetwork {
		t.Fatalf("连回非计费 Wi-Fi 后应解除阻塞: %+v", snap)
	}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		tSnap, err := rt.Store().GetXferTask(ctx, activeTask.ID)
		if err == nil && tSnap.Status == "done" {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	finalA, _ := rt.Store().GetXferTask(ctx, activeTask.ID)
	finalB, _ := rt.Store().GetXferTask(ctx, manualTask.ID)
	if finalA.Status != "done" || finalB.Status != "paused" {
		t.Fatalf("Wi-Fi 恢复结果异常: active=%+v manual=%+v", finalA, finalB)
	}
	gotBytes, err := os.ReadFile(activeDst)
	if err != nil || sha256.Sum256(gotBytes) != wantHash {
		t.Fatalf("Android 桥接网络恢复后下载校验不一致: err=%v", err)
	}
}
