package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/vfs"
)

func seedOfflineTestAccount(
	t *testing.T,
	srv *Server,
	accID, drvName, label, mountPath, additionJSON string,
	readOnly bool,
) *fakedriver.FakeDriver {
	t.Helper()
	ctx := context.Background()
	rawCred := []byte(additionJSON)
	if len(rawCred) == 0 {
		rawCred = []byte(`{"token":"dummy"}`)
	}
	cipherBlob, nonce, err := srv.cfg.Vault.SealCredential(accID, rawCred)
	if err != nil {
		t.Fatalf("SealCredential(%s) failed: %v", accID, err)
	}
	if err := srv.cfg.Store.SaveAccountWithCredential(ctx, store.Account{
		ID:            accID,
		Driver:        drvName,
		Label:         label,
		PrimaryDriver: drvName,
		Status:        "ok",
	}, store.Credential{
		AccountID: accID,
		Cipher:    cipherBlob,
		Nonce:     nonce,
	}); err != nil {
		t.Fatalf("SaveAccountWithCredential(%s) failed: %v", accID, err)
	}
	mnt := store.Mount{
		ID:        "mnt-" + accID,
		AccountID: accID,
		VFSPath:   mountPath,
		Profile:   "transfer",
		LinkMode:  "auto",
		ReadOnly:  readOnly,
	}
	if err := srv.cfg.Store.SaveMount(ctx, mnt); err != nil {
		t.Fatalf("SaveMount(%s) failed: %v", accID, err)
	}
	drv := fakedriver.New(accID, drvName, nil)
	if err := srv.cfg.VFS.Mount(mnt, drv); err != nil {
		t.Fatalf("VFS.Mount(%s) failed: %v", accID, err)
	}
	return drv
}

func TestOfflineHandlersNativePikPakFlow(t *testing.T) {
	srv, st, _ := newS803TestServer(t, func(cfg *Config) {
		cfg.VFS = vfs.New(vfs.Config{StagingDir: t.TempDir()})
	})
	t.Cleanup(srv.stopAndWaitOfflineWorkers)

	var phase atomic.Value
	phase.Store("PHASE_TYPE_RUNNING")
	var deletedRemoteID atomic.Value

	userSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "pp-access-test",
			"refresh_token": "pp-refresh-rotated",
			"sub":           "pp-user-1",
		})
	}))
	defer userSrv.Close()

	driveSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/drive/v1/files" && r.Method == http.MethodPost:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"task": map[string]any{
					"id":        "pp-remote-99",
					"name":      "linux-distro.iso",
					"phase":     "PHASE_TYPE_RUNNING",
					"progress":  10,
					"file_size": "2048",
				},
			})
		case r.URL.Path == "/drive/v1/tasks" && r.Method == http.MethodGet:
			curPhase := phase.Load().(string)
			pct := 40
			if curPhase == "PHASE_TYPE_COMPLETE" {
				pct = 100
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tasks": []map[string]any{
					{
						"id":        "pp-remote-99",
						"name":      "linux-distro.iso",
						"phase":     curPhase,
						"progress":  pct,
						"file_size": "2048",
					},
				},
			})
		case r.URL.Path == "/drive/v1/tasks" && r.Method == http.MethodDelete:
			deletedRemoteID.Store(r.URL.Query().Get("task_ids"))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		default:
			http.Error(w, "not found", http.StatusNotFound)
		}
	}))
	defer driveSrv.Close()

	setOfflineHooks(srv, offlineHooks{
		pikpakDriveAPIBase: driveSrv.URL,
		pikpakUserAPIBase:  userSrv.URL,
	})

	pikpakDrv := seedOfflineTestAccount(
		t, srv, "acc-pp-1", "PikPak", "PikPak云盘", "/pikpak",
		`{"username":"u@test.local","refresh_token":"pp-rt-0","platform":"web"}`,
		false,
	)
	_ = pikpakDrv.MakeDir(context.Background(), "/", "Movies")
	seedOfflineTestAccount(t, srv, "acc-ro-1", "BaiduNetdisk", "只读盘", "/ro", `{}`, true)

	// 1. 只读盘与非法协议被拒绝
	respRO, _ := callS803API(t, srv, http.MethodPost, "/api/offline-tasks", map[string]any{
		"account_id":     "acc-ro-1",
		"source_url":     "https://example.com/file.zip",
		"target_vfs_dir": "/",
	})
	if respRO.StatusCode != http.StatusForbidden {
		t.Fatalf("只读盘期望 403，实际 %d", respRO.StatusCode)
	}
	respBadURL, _ := callS803API(t, srv, http.MethodPost, "/api/offline-tasks", map[string]any{
		"account_id":     "acc-pp-1",
		"source_url":     "file:///etc/passwd",
		"target_vfs_dir": "/",
	})
	if respBadURL.StatusCode != http.StatusBadRequest {
		t.Fatalf("非法 URL 期望 400，实际 %d", respBadURL.StatusCode)
	}

	// 2. 提交 PikPak 磁力离线 -> native_cloud
	respCreate, rawCreate := callS803API(t, srv, http.MethodPost, "/api/offline-tasks", map[string]any{
		"account_id":     "acc-pp-1",
		"source_url":     "magnet:?xt=urn:btih:0123456789abcdef&dn=linux-distro.iso",
		"target_vfs_dir": "/Movies",
	})
	if respCreate.StatusCode != http.StatusCreated && respCreate.StatusCode != http.StatusOK {
		t.Fatalf("创建 PikPak 离线任务失败: status=%d body=%s", respCreate.StatusCode, string(rawCreate))
	}
	var created OfflineTaskDTO
	if err := json.Unmarshal(rawCreate, &created); err != nil {
		t.Fatalf("解析返回失败: %v", err)
	}
	if created.Mode != store.OfflineModeNativeCloud || created.RemoteTaskID != "pp-remote-99" || created.TargetVFSDir != "/pikpak/Movies" {
		t.Fatalf("创建结果字段异常: %+v", created)
	}

	// 3. 远端状态推进到 COMPLETE -> GET /api/offline-tasks 自动同步并落库
	phase.Store("PHASE_TYPE_COMPLETE")
	respList, rawList := callS803API(t, srv, http.MethodGet, "/api/offline-tasks?account_id=acc-pp-1", nil)
	if respList.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/offline-tasks 失败: %d %s", respList.StatusCode, string(rawList))
	}
	var listResp OfflineTasksListResponse
	if err := json.Unmarshal(rawList, &listResp); err != nil {
		t.Fatalf("解析列表失败: %v", err)
	}
	if listResp.Capabilities["acc-pp-1"] != store.OfflineModeNativeCloud || listResp.Capabilities["acc-ro-1"] != store.OfflineModeAria2Relay {
		t.Fatalf("Capabilities 映射异常: %+v", listResp.Capabilities)
	}
	if len(listResp.Tasks) != 1 || listResp.Tasks[0].Status != store.OfflineStatusDone || listResp.Tasks[0].ProgressPct != 100 {
		t.Fatalf("期望任务同步为 done/100%%，实际=%+v", listResp.Tasks)
	}

	// 4. 提交第二个运行中任务并测试取消远端删除
	phase.Store("PHASE_TYPE_RUNNING")
	_, rawCreate2 := callS803API(t, srv, http.MethodPost, "/api/offline-tasks", map[string]any{
		"account_id":     "acc-pp-1",
		"source_url":     "https://example.com/second.tar.gz",
		"target_vfs_dir": "/",
	})
	var created2 OfflineTaskDTO
	_ = json.Unmarshal(rawCreate2, &created2)

	respCancel, rawCancel := callS803API(t, srv, http.MethodPost, "/api/offline-tasks/"+created2.ID+"/cancel", map[string]any{})
	if respCancel.StatusCode != http.StatusOK {
		t.Fatalf("取消失败: %d %s", respCancel.StatusCode, string(rawCancel))
	}
	if gotDel, _ := deletedRemoteID.Load().(string); gotDel != "pp-remote-99" {
		t.Fatalf("取消应调用远端 DELETE task_ids=pp-remote-99，实际=%q", gotDel)
	}
	stored2, err := st.GetOfflineTask(context.Background(), created2.ID)
	if err != nil || stored2.Status != store.OfflineStatusCanceled {
		t.Fatalf("取消后数据库状态异常: %+v err=%v", stored2, err)
	}
}

func TestOfflineHandlersAria2RelayHonestFallbackAndVFSUpload(t *testing.T) {
	srv, st, _ := newS803TestServer(t, func(cfg *Config) {
		cfg.VFS = vfs.New(vfs.Config{StagingDir: t.TempDir()})
	})
	t.Cleanup(srv.stopAndWaitOfflineWorkers)
	ctx := context.Background()

	seedOfflineTestAccount(t, srv, "acc-bd-1", "BaiduNetdisk", "百度网盘", "/baidu", `{}`, false)
	relayRoot := t.TempDir()
	setOfflineHooks(srv, offlineHooks{
		relayBaseDir:      relayRoot,
		relayPollInterval: 15 * time.Millisecond,
	})

	// 配置加密 RPC 密钥至 external.bridge.settings（默认未启动 RPC 端口，测试诚实报错拒绝伪造离线）
	unreachEnv, _ := json.Marshal(externalBridgeEnvelope{
		RPCEndpoint: "http://127.0.0.1:1/jsonrpc",
	})
	if err := st.SetPref(ctx, prefExternalBridgeSettings, string(unreachEnv)); err != nil {
		t.Fatal(err)
	}
	respFail, rawFail := callS803API(t, srv, http.MethodPost, "/api/offline-tasks", map[string]any{
		"account_id":     "acc-bd-1",
		"source_url":     "https://example.com/no-fake.zip",
		"target_vfs_dir": "/Downloads",
	})
	if respFail.StatusCode < 400 || !strings.Contains(string(rawFail), "Aria2/Motrix") {
		t.Fatalf("无原生盘在 Aria2 不可达时必须诚实报错，实际 status=%d body=%s", respFail.StatusCode, string(rawFail))
	}
	if tasks, _ := st.ListOfflineTasks(ctx, "", 0); len(tasks) != 0 {
		t.Fatalf("Aria2 提交失败不应留下僵尸离线记录: %+v", tasks)
	}

	// 启动 Mock Aria2 JSON-RPC Server，模拟 active(50%) -> complete 并将本地文件通过 VFS 回传到 /baidu/Downloads
	var mu sync.Mutex
	tellCount := 0
	var forcedGID string
	relayPayload := []byte("hello rockpan aria2 relay payload 2026")
	stagedFile := ""
	authToken := "rpc-secret-99"

	rpcSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
			Params []any  `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if len(req.Params) == 0 || req.Params[0] != "token:"+authToken {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"error":   map[string]any{"code": 1, "message": "Unauthorized"},
			})
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "aria2.addUri":
			optsMap, _ := req.Params[2].(map[string]any)
			dirStr, _ := optsMap["dir"].(string)
			mu.Lock()
			stagedFile = filepath.Join(dirStr, "sample-movie.mkv")
			mu.Unlock()
			_ = os.WriteFile(stagedFile, relayPayload, 0o600)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  "gid-relay-777",
			})
		case "aria2.tellStatus":
			mu.Lock()
			tellCount++
			c := tellCount
			fPath := stagedFile
			mu.Unlock()
			status := "active"
			doneLen := "18"
			if c >= 2 {
				status = "complete"
				doneLen = "36"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"status":          status,
					"totalLength":     "36",
					"completedLength": doneLen,
					"files": []map[string]any{
						{"path": fPath},
					},
				},
			})
		case "aria2.forceRemove":
			if len(req.Params) >= 2 {
				mu.Lock()
				forcedGID, _ = req.Params[1].(string)
				mu.Unlock()
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  "gid-relay-777",
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  "OK",
			})
		}
	}))
	defer rpcSrv.Close()

	cBlob, nonce, err := srv.cfg.Vault.SealCredential(vaultExternalRPCAAD, []byte(authToken))
	if err != nil {
		t.Fatal(err)
	}
	extEnv, _ := json.Marshal(externalBridgeEnvelope{
		RPCEndpoint:     rpcSrv.URL,
		DefaultDir:      relayRoot,
		SecretCipherB64: base64.RawStdEncoding.EncodeToString(cBlob),
		SecretNonceB64:  base64.RawStdEncoding.EncodeToString(nonce),
	})
	if err := st.SetPref(ctx, prefExternalBridgeSettings, string(extEnv)); err != nil {
		t.Fatal(err)
	}

	respOK, rawOK := callS803API(t, srv, http.MethodPost, "/api/offline-tasks", map[string]any{
		"account_id":     "acc-bd-1",
		"source_url":     "https://cdn.example.com/sample-movie.mkv",
		"target_vfs_dir": "/Downloads",
	})
	if respOK.StatusCode != http.StatusCreated && respOK.StatusCode != http.StatusOK {
		t.Fatalf("创建 Aria2 中继任务失败: %d %s", respOK.StatusCode, string(rawOK))
	}
	var created OfflineTaskDTO
	_ = json.Unmarshal(rawOK, &created)
	if created.Mode != store.OfflineModeAria2Relay || created.RemoteTaskID != "gid-relay-777" || created.TargetVFSDir != "/baidu/Downloads" {
		t.Fatalf("中继任务初始字段异常: %+v", created)
	}

	// 等待后台中继完成下载与 VFS.PutStream 回传
	deadline := time.Now().Add(4 * time.Second)
	var finalTask store.OfflineTask
	for time.Now().Before(deadline) {
		finalTask, err = st.GetOfflineTask(ctx, created.ID)
		if err == nil && finalTask.Status == store.OfflineStatusDone {
			break
		}
		if err == nil && finalTask.Status == store.OfflineStatusFailed {
			t.Fatalf("中继任务意外失败: %+v", finalTask)
		}
		time.Sleep(25 * time.Millisecond)
	}
	if finalTask.Status != store.OfflineStatusDone || finalTask.ProgressPct != 100 {
		t.Fatalf("等待中继完成超时，最终状态=%+v", finalTask)
	}

	lk, _, err := srv.cfg.VFS.ResolveLink(ctx, "/baidu/Downloads/sample-movie.mkv", nil)
	if err != nil {
		t.Fatalf("回传目标文件解析失败: %v", err)
	}
	rc, err := lk.OpenRange(ctx, 0, -1)
	if err != nil {
		t.Fatalf("回传目标文件读取失败: %v", err)
	}
	defer rc.Close()
	buf := new(bytes.Buffer)
	_, _ = buf.ReadFrom(rc)
	if !bytes.Equal(buf.Bytes(), relayPayload) {
		t.Fatalf("回传文件内容不一致: got=%q want=%q", buf.String(), string(relayPayload))
	}

	// 测试中继任务运行中被用户取消 -> forceRemove + 安全停止协程
	mu.Lock()
	tellCount = -1000 // 保持 active 状态
	mu.Unlock()
	_, rawCancelTask := callS803API(t, srv, http.MethodPost, "/api/offline-tasks", map[string]any{
		"account_id":     "acc-bd-1",
		"source_url":     "https://cdn.example.com/cancel-me.iso",
		"target_vfs_dir": "/baidu/Downloads",
	})
	var toCancel OfflineTaskDTO
	_ = json.Unmarshal(rawCancelTask, &toCancel)

	respCan, _ := callS803API(t, srv, http.MethodPost, "/api/offline-tasks/"+toCancel.ID+"/cancel", map[string]any{})
	if respCan.StatusCode != http.StatusOK {
		t.Fatalf("取消中继任务失败: %d", respCan.StatusCode)
	}
	mu.Lock()
	gotForce := forcedGID
	mu.Unlock()
	if gotForce != "gid-relay-777" {
		t.Fatalf("取消中继任务期望触发 aria2.forceRemove，实际=%q", gotForce)
	}

	_ = vault.WipeBytes
}
