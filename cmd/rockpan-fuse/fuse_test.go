package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestDaemonConfigLoopbackValidation(t *testing.T) {
	dir := t.TempDir()
	badPath := filepath.Join(dir, "bad.json")
	badJSON := `{"endpoint":"http://192.168.1.5:8730","mount_point":"/storage/emulated/0/RockPan","staging_dir":"` + dir + `"}`
	if err := os.WriteFile(badPath, []byte(badJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfigFromFile(badPath, true); err == nil {
		t.Fatal("expected non-loopback endpoint to be rejected")
	}
	if _, err := os.Stat(badPath); !os.IsNotExist(err) {
		t.Fatal("expected sensitive config file removed after read")
	}

	okPath := filepath.Join(dir, "ok.json")
	okJSON := `{"endpoint":"http://127.0.0.1:8730","api_base_url":"http://127.0.0.1:9001","mount_point":"/storage/emulated/0/RockPan","staging_dir":"` + dir + `"}`
	if err := os.WriteFile(okPath, []byte(okJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfigFromFile(okPath, true)
	if err != nil {
		t.Fatalf("expected valid config, got %v", err)
	}
	if cfg.WriteCacheMB != 1024 || cfg.SyncThresholdMB != 16 {
		t.Fatalf("unexpected defaults: cache=%d sync=%d", cfg.WriteCacheMB, cfg.SyncThresholdMB)
	}
}

func TestParsePropfindXMLAndRangeLRU(t *testing.T) {
	rawXML := `<?xml version="1.0" encoding="UTF-8"?>
<D:multistatus xmlns:D="DAV:">
  <D:response>
    <D:href>/drive/</D:href>
    <D:propstat><D:prop><D:resourcetype><D:collection/></D:resourcetype></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat>
  </D:response>
  <D:response>
    <D:href>/drive/%E7%AC%94%E8%AE%B0.md</D:href>
    <D:propstat><D:prop><D:getcontentlength>42</D:getcontentlength><D:getlastmodified>Thu, 31 Dec 2026 12:00:00 GMT</D:getlastmodified><D:resourcetype/></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat>
  </D:response>
</D:multistatus>`

	items, err := parsePropfindResponse([]byte(rawXML), "/drive", false)
	if err != nil {
		t.Fatalf("parsePropfindResponse failed: %v", err)
	}
	if len(items) != 1 || items[0].Name != "笔记.md" || items[0].Size != 42 || items[0].IsDir {
		t.Fatalf("unexpected parsed entries: %+v", items)
	}

	payload := bytes.Repeat([]byte("ABCDEFGH"), 128) // 1024 bytes
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Range", "bytes 0-1023/1024")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	cli := NewDAVClient(srv.URL, "u", "k", "", "")
	cli.blockSize = 1024
	cli.cacheCap = 2048
	buf := make([]byte, 16)
	mt := time.Unix(1700000000, 0)

	if n, err := cli.ReadAt(context.Background(), "/a.bin", int64(len(payload)), mt, buf, 0); err != nil || n != 16 {
		t.Fatalf("first ReadAt failed: n=%d err=%v", n, err)
	}
	if n, err := cli.ReadAt(context.Background(), "/a.bin", int64(len(payload)), mt, buf, 64); err != nil || n != 16 {
		t.Fatalf("second ReadAt failed: n=%d err=%v", n, err)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected LRU hit (1 HTTP request), got %d", hits.Load())
	}
}

func TestStageManagerTieredWritebackAndPendingRetry(t *testing.T) {
	var putCount atomic.Int32
	var asyncCount atomic.Int32
	var failPut atomic.Bool

	davSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPut:
			if failPut.Load() {
				http.Error(w, "offline", http.StatusBadGateway)
				return
			}
			_, _ = io.Copy(io.Discard, r.Body)
			putCount.Add(1)
			w.WriteHeader(http.StatusCreated)
		case r.URL.Path == "/api/local-mount/commit-stage":
			var req struct {
				Async bool `json:"async"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			if failPut.Load() {
				http.Error(w, "offline", http.StatusBadGateway)
				return
			}
			if req.Async {
				asyncCount.Add(1)
				w.WriteHeader(http.StatusAccepted)
				return
			}
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer davSrv.Close()

	cli := NewDAVClient(davSrv.URL, "u", "k", davSrv.URL, "api-k")
	stageDir := t.TempDir()
	// 设置极小阈值 1 MiB 便于验证分级（<=1MB 同步，>1MB 异步）。
	sm, err := NewStageManager(stageDir, 10, 1, 0, cli)
	if err != nil {
		t.Fatal(err)
	}

	// 1. 小文件同步上传成功并清理暂存。
	pSmall, fSmall, err := sm.CreateStageFile("/drive/note.md")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fSmall.WriteString("hello obsidian")
	_ = fSmall.Close()
	mode, err := sm.CommitOnClose(context.Background(), "/drive/note.md", pSmall)
	if err != nil || mode != "sync" || putCount.Load() != 1 {
		t.Fatalf("expected sync commit ok, got mode=%s err=%v puts=%d", mode, err, putCount.Load())
	}

	// 2. 小文件断网失败应写入 pending_uploads.json 并保留暂存文件。
	failPut.Store(true)
	pFail, fFail, err := sm.CreateStageFile("/drive/offline.md")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fFail.WriteString("keep me safe")
	_ = fFail.Close()
	if _, err := sm.CommitOnClose(context.Background(), "/drive/offline.md", pFail); err == nil {
		t.Fatal("expected sync commit error while offline")
	}
	if pend := sm.PendingItems(); len(pend) != 1 || !strings.HasSuffix(pend[0].VFSPath, "offline.md") {
		t.Fatalf("expected 1 pending item, got %+v", pend)
	}
	if _, err := os.Stat(pFail); err != nil {
		t.Fatalf("expected failed stage file preserved: %v", err)
	}

	// 3. 大文件（>1MB）恢复网络后走异步传输队列。
	failPut.Store(false)
	pBig, fBig, err := sm.CreateStageFile("/drive/video.mp4")
	if err != nil {
		t.Fatal(err)
	}
	if err := fBig.Truncate(2 * 1024 * 1024); err != nil {
		t.Fatal(err)
	}
	_ = fBig.Close()
	modeBig, err := sm.CommitOnClose(context.Background(), "/drive/video.mp4", pBig)
	if err != nil || modeBig != "async" {
		t.Fatalf("expected async mode for >1MB file, got mode=%s err=%v", modeBig, err)
	}
	sm.WaitAsync()
	if asyncCount.Load() != 1 {
		t.Fatalf("expected 1 async commit-stage call, got %d", asyncCount.Load())
	}
}
