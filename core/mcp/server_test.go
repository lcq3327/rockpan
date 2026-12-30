package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestServerHandshakeAuthRateLimitAndSessions(t *testing.T) {
	var now atomic.Int64
	now.Store(time.Now().Unix())
	var locked atomic.Bool

	const key = "rpmcp_unit_test_auth_value_0123456789"
	srv := NewServer(Config{
		Name:            "rockpan-test",
		Version:         "2.20.0",
		Instructions:    "test mcp",
		AuthKeyFn:       func() string { return key },
		AuthMaxFailures: 3,
		AuthWindow:      time.Minute,
		MaxSessions:     2,
		SessionTTL:      10 * time.Minute,
		Now:             func() time.Time { return time.Unix(now.Load(), 0) },
		PreDispatchFn: func(ctx context.Context, method string) *RPCError {
			if locked.Load() {
				return NewRPCError(CodeVaultLocked, "保险库已锁定", nil)
			}
			return nil
		},
	})
	srv.RegisterTool(ToolDef{
		Name:        "echo",
		Description: "echo text",
		InputSchema: map[string]any{"type": "object"},
	}, func(ctx context.Context, args json.RawMessage) (ToolResult, error) {
		var in struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal(args, &in)
		if in.Text == "forbidden" {
			return ToolResult{}, NewRPCError(CodeCryptForbidden, "加密区禁止访问", nil)
		}
		return TextResult("echo:" + in.Text), nil
	})
	srv.RegisterResource(ResourceDef{
		URI:      "rockpan://ping",
		Name:     "ping",
		MimeType: "application/json",
	}, func(ctx context.Context, uri string) ([]ResourceContent, error) {
		return []ResourceContent{{URI: uri, MimeType: "application/json", Text: `{"ok":true}`}}, nil
	})

	ts := httptest.NewServer(srv)
	defer ts.Close()

	// GET returns 405
	getReq, _ := http.NewRequest(http.MethodGet, ts.URL, nil)
	getReq.Header.Set("Authorization", "Bearer "+key)
	getResp, err := http.DefaultClient.Do(getReq)
	if err != nil {
		t.Fatalf("GET error: %v", err)
	}
	_ = getResp.Body.Close()
	if getResp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for GET, got %d", getResp.StatusCode)
	}

	// Host & Origin DNS rebinding rejection
	evilReq, _ := http.NewRequest(http.MethodPost, ts.URL, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	evilReq.Header.Set("Authorization", "Bearer "+key)
	evilReq.Header.Set("Origin", "https://evil.example.com")
	evilResp, err := http.DefaultClient.Do(evilReq)
	if err != nil {
		t.Fatalf("evil origin error: %v", err)
	}
	_ = evilResp.Body.Close()
	if evilResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for evil Origin, got %d", evilResp.StatusCode)
	}

	evilHostReq, _ := http.NewRequest(http.MethodPost, ts.URL, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	evilHostReq.Host = "evil.example.com:8732"
	evilHostReq.Header.Set("Authorization", "Bearer "+key)
	evilHostResp, err := http.DefaultClient.Do(evilHostReq)
	if err != nil {
		t.Fatalf("evil host error: %v", err)
	}
	_ = evilHostResp.Body.Close()
	if evilHostResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for evil Host, got %d", evilHostResp.StatusCode)
	}

	// Auth failure sliding-window 429
	for i := 0; i < 3; i++ {
		r, _ := http.NewRequest(http.MethodPost, ts.URL, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
		r.Header.Set("Authorization", "Bearer wrong")
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatalf("bad auth req error: %v", err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("attempt %d expected 401, got %d", i+1, resp.StatusCode)
		}
	}
	r429, _ := http.NewRequest(http.MethodPost, ts.URL, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	r429.Header.Set("Authorization", "Bearer "+key)
	resp429, err := http.DefaultClient.Do(r429)
	if err != nil {
		t.Fatalf("429 req error: %v", err)
	}
	_ = resp429.Body.Close()
	if resp429.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected 429 after repeated failures, got %d", resp429.StatusCode)
	}

	// Advance window and initialize
	now.Add(120)
	initBody := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`
	initResp := doMCPPost(t, ts.URL, key, "", initBody)
	sid1 := initResp.Header.Get(sessionHeaderName)
	if sid1 == "" {
		t.Fatalf("expected MCP-Session-Id header on initialize")
	}
	_ = initResp.Body.Close()

	// Notification returns 202
	notifResp := doMCPPost(t, ts.URL, key, sid1, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	_ = notifResp.Body.Close()
	if notifResp.StatusCode != http.StatusAccepted {
		t.Fatalf("expected 202 for notification, got %d", notifResp.StatusCode)
	}

	// Vault lock rejects all calls with -32001
	locked.Store(true)
	lockResp := doMCPPost(t, ts.URL, key, sid1, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	var lockRPC RPCResponse
	_ = json.NewDecoder(lockResp.Body).Decode(&lockRPC)
	_ = lockResp.Body.Close()
	if lockRPC.Error == nil || lockRPC.Error.Code != CodeVaultLocked {
		t.Fatalf("expected -32001 vault_locked, got %+v", lockRPC.Error)
	}
	locked.Store(false)

	// tools/call & custom RPCError
	callResp := doMCPPost(t, ts.URL, key, sid1, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"echo","arguments":{"text":"hi"}}}`)
	var callRPC RPCResponse
	_ = json.NewDecoder(callResp.Body).Decode(&callRPC)
	_ = callResp.Body.Close()
	rawRes, _ := json.Marshal(callRPC.Result)
	if !strings.Contains(string(rawRes), "echo:hi") {
		t.Fatalf("unexpected tool result: %s", string(rawRes))
	}

	forbResp := doMCPPost(t, ts.URL, key, sid1, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"echo","arguments":{"text":"forbidden"}}}`)
	var forbRPC RPCResponse
	_ = json.NewDecoder(forbResp.Body).Decode(&forbRPC)
	_ = forbResp.Body.Close()
	if forbRPC.Error == nil || forbRPC.Error.Code != CodeCryptForbidden {
		t.Fatalf("expected -32003, got %+v", forbRPC.Error)
	}

	// resources/read
	resResp := doMCPPost(t, ts.URL, key, sid1, `{"jsonrpc":"2.0","id":5,"method":"resources/read","params":{"uri":"rockpan://ping"}}`)
	bodyRes, _ := io.ReadAll(resResp.Body)
	_ = resResp.Body.Close()
	if !strings.Contains(string(bodyRes), `\"ok\":true`) {
		t.Fatalf("unexpected resource body: %s", string(bodyRes))
	}

	// MaxSessions LRU eviction (MaxSessions=2)
	s2 := doMCPPost(t, ts.URL, key, "", initBody)
	sid2 := s2.Header.Get(sessionHeaderName)
	_ = s2.Body.Close()
	s3 := doMCPPost(t, ts.URL, key, "", initBody)
	sid3 := s3.Header.Get(sessionHeaderName)
	_ = s3.Body.Close()
	if sid2 == "" || sid3 == "" {
		t.Fatal("expected session ids for s2/s3")
	}
	evicted := doMCPPost(t, ts.URL, key, sid1, `{"jsonrpc":"2.0","id":6,"method":"ping"}`)
	_ = evicted.Body.Close()
	if evicted.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for evicted sid1, got %d", evicted.StatusCode)
	}

	// DELETE session
	delReq, _ := http.NewRequest(http.MethodDelete, ts.URL, nil)
	delReq.Header.Set("Authorization", "Bearer "+key)
	delReq.Header.Set(sessionHeaderName, sid3)
	delResp, err := http.DefaultClient.Do(delReq)
	if err != nil {
		t.Fatalf("DELETE err: %v", err)
	}
	_ = delResp.Body.Close()
	if delResp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 for DELETE, got %d", delResp.StatusCode)
	}
}

func TestStdioBridgeEndToEndAndOfflineError(t *testing.T) {
	const key = "rpmcp_stdio_test_auth_value_987654321"
	srv := NewServer(Config{
		Name:      "rockpan-stdio",
		Version:   "2.20.0",
		AuthKeyFn: func() string { return key },
	})
	srv.RegisterTool(ToolDef{
		Name:        "ping_tool",
		Description: "pong",
		InputSchema: map[string]any{"type": "object"},
	}, func(ctx context.Context, args json.RawMessage) (ToolResult, error) {
		return TextResult("pong"), nil
	})
	ts := httptest.NewServer(srv)
	defer ts.Close()

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"ping_tool","arguments":{}}}`,
	}, "\n") + "\n"

	var stdout, stderr bytes.Buffer
	err := RunStdioBridge(context.Background(), StdioBridgeConfig{
		EndpointURL: ts.URL,
		AuthKey:     key,
		Stdin:       strings.NewReader(input),
		Stdout:      &stdout,
		Stderr:      &stderr,
	})
	if err != nil {
		t.Fatalf("bridge err: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 stdout lines (notification omitted), got %d: %q", len(lines), stdout.String())
	}
	if !strings.Contains(lines[0], `"protocolVersion":"2025-03-26"`) {
		t.Fatalf("unexpected init line: %s", lines[0])
	}
	if !strings.Contains(lines[1], `"pong"`) {
		t.Fatalf("unexpected tool line: %s", lines[1])
	}
	if stats := srv.Stats(); stats.ActiveSessions != 0 {
		t.Fatalf("expected session deleted gracefully on EOF, active=%d", stats.ActiveSessions)
	}

	// Offline server synthesizes readable JSON-RPC error instead of crashing
	var offOut bytes.Buffer
	err = RunStdioBridge(context.Background(), StdioBridgeConfig{
		EndpointURL: "http://127.0.0.1:1/mcp",
		AuthKey:     key,
		Client:      &http.Client{Timeout: time.Second},
		Stdin:       strings.NewReader(`{"jsonrpc":"2.0","id":9,"method":"ping"}` + "\n"),
		Stdout:      &offOut,
		Stderr:      &stderr,
	})
	if err != nil {
		t.Fatalf("offline bridge should not return error: %v", err)
	}
	if !strings.Contains(offOut.String(), "无法连接 RockPan MCP 服务") {
		t.Fatalf("expected synthesized Chinese error, got: %s", offOut.String())
	}
}

func doMCPPost(t *testing.T, endpoint, authKey, sid, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+authKey)
	if sid != "" {
		req.Header.Set(sessionHeaderName, sid)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST %s failed: %v", body, err)
	}
	return resp
}
