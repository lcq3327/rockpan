package pikpak

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	openlistpikpak "github.com/OpenListTeam/OpenList/v4/drivers/pikpak"
	"github.com/lcq3327/rockpan/core/errs"
)

func TestOfflineClientRefreshSubmitListAndCancel(t *testing.T) {
	ctx := context.Background()

	var tokenCalls atomic.Int32
	var gotSubmitAuth string
	var gotSubmitBody map[string]any
	var gotCancelQuery string

	userSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/auth/token" || r.Method != http.MethodPost {
			http.Error(w, "unexpected path", http.StatusNotFound)
			return
		}
		var req map[string]string
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if req["client_id"] != openlistpikpak.AndroidClientID || req["grant_type"] != "refresh_token" {
			http.Error(w, "bad token req", http.StatusBadRequest)
			return
		}
		callNo := tokenCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "at-rotated-" + string(rune('0'+callNo)),
			"refresh_token": "rt-rotated-" + string(rune('0'+callNo)),
			"sub":           "usr-1001",
		})
	}))
	defer userSrv.Close()

	driveSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/drive/v1/files" && r.Method == http.MethodPost:
			gotSubmitAuth = r.Header.Get("Authorization")
			if err := json.NewDecoder(r.Body).Decode(&gotSubmitBody); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"upload_type": "UPLOAD_TYPE_URL",
				"task": map[string]any{
					"id":           "pp-task-1",
					"name":         "ubuntu.iso",
					"file_name":    "ubuntu.iso",
					"phase":        "PHASE_TYPE_RUNNING",
					"progress":     25,
					"file_size":    "1048576",
					"created_time": "2026-12-16T00:00:00Z",
					"params":       map[string]any{"url": "magnet:?xt=urn:btih:123456"},
				},
			})

		case r.URL.Path == "/drive/v1/tasks" && r.Method == http.MethodGet:
			pt := r.URL.Query().Get("page_token")
			if pt == "" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"next_page_token": "page-2",
					"tasks": []map[string]any{
						{
							"id":        "pp-1",
							"name":      "pending-item",
							"phase":     "PHASE_TYPE_PENDING",
							"progress":  0,
							"file_size": "512",
						},
						{
							"id":        "pp-2",
							"name":      "running-item",
							"phase":     "PHASE_TYPE_RUNNING",
							"progress":  64,
							"file_size": "2048",
						},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"next_page_token": "",
				"tasks": []map[string]any{
					{
						"id":        "pp-3",
						"name":      "done-item",
						"phase":     "PHASE_TYPE_COMPLETE",
						"progress":  90,
						"file_size": "4096",
					},
					{
						"id":        "pp-4",
						"name":      "err-item",
						"phase":     "PHASE_TYPE_ERROR",
						"progress":  12,
						"file_size": "1024",
						"message":   "magnet timeout",
					},
				},
			})

		case r.URL.Path == "/drive/v1/tasks" && r.Method == http.MethodDelete:
			gotCancelQuery = r.URL.RawQuery
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		default:
			http.Error(w, "unexpected endpoint", http.StatusNotFound)
		}
	}))
	defer driveSrv.Close()

	var persistedJSON string
	cli, err := NewOfflineClient(OfflineConfig{
		AccountID:       "acc-pikpak-1",
		RawAdditionJSON: `{"username":"u@example.com","refresh_token":"rt-initial","platform":"android","root_folder_id":"root-0"}`,
		DriveAPIBase:    driveSrv.URL,
		UserAPIBase:     userSrv.URL,
		OnPersistAddition: func(_ context.Context, updatedJSON string) error {
			persistedJSON = updatedJSON
			return nil
		},
		ResolveParentID: func(_ context.Context, targetDir string) (string, error) {
			if targetDir == "/Movies" {
				return "folder-movies-id", nil
			}
			return "", nil
		},
	})
	if err != nil {
		t.Fatalf("NewOfflineClient failed: %v", err)
	}

	job, err := cli.SubmitOfflineTask(ctx, "/Movies", "magnet:?xt=urn:btih:123456", "ubuntu.iso")
	if err != nil {
		t.Fatalf("SubmitOfflineTask failed: %v", err)
	}
	if tokenCalls.Load() != 1 {
		t.Fatalf("期望调用 1 次 token 刷新，实际 %d", tokenCalls.Load())
	}
	if gotSubmitAuth != "Bearer at-rotated-1" {
		t.Fatalf("Bearer header 异常: %q", gotSubmitAuth)
	}
	if gotSubmitBody["parent_id"] != "folder-movies-id" || gotSubmitBody["upload_type"] != "UPLOAD_TYPE_URL" {
		t.Fatalf("提交请求体异常: %+v", gotSubmitBody)
	}
	if persistedJSON == "" || !json.Valid([]byte(persistedJSON)) {
		t.Fatalf("refresh_token 轮换未通过回调落盘: %q", persistedJSON)
	}
	if job.RemoteID != "pp-task-1" || job.Status != "running" || job.ProgressPct != 25 || job.TotalBytes != 1048576 {
		t.Fatalf("返回 OfflineJob 异常: %+v", job)
	}

	jobs, err := cli.ListOfflineTasks(ctx, "")
	if err != nil {
		t.Fatalf("ListOfflineTasks failed: %v", err)
	}
	if len(jobs) != 4 {
		t.Fatalf("分页汇总任务数期望 4，实际 %d", len(jobs))
	}
	if jobs[0].Status != "queued" || jobs[1].Status != "running" || jobs[2].Status != "done" || jobs[2].ProgressPct != 100 || jobs[3].Status != "failed" {
		t.Fatalf("状态映射异常: %+v", jobs)
	}

	if err := cli.CancelOfflineTask(ctx, "pp-task-1"); err != nil {
		t.Fatalf("CancelOfflineTask failed: %v", err)
	}
	if gotCancelQuery != "delete_files=false&task_ids=pp-task-1" && gotCancelQuery != "task_ids=pp-task-1&delete_files=false" {
		t.Fatalf("取消查询参数异常: %q", gotCancelQuery)
	}
}

func TestOfflineClientTokenRetryAndErrorMapping(t *testing.T) {
	ctx := context.Background()

	var refreshCount atomic.Int32
	userSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := refreshCount.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "at-fresh-" + string(rune('0'+n)),
			"refresh_token": "rt-fresh",
		})
	}))
	defer userSrv.Close()

	var submitAttempts atomic.Int32
	var mode string
	driveSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch mode {
		case "retry401":
			attempt := submitAttempts.Add(1)
			if attempt == 1 {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error_code":16,"error":"unauthenticated"}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"task": map[string]any{"id": "pp-retry-ok", "phase": "PHASE_TYPE_PENDING"},
			})
		case "captcha":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error_code":9,"error":"captcha_invalid","error_description":"verification required"}`))
		case "quota":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error_code":4001,"error":"file_space_not_enough"}`))
		case "ratelimit":
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error_code":10,"error":"too_many_requests"}`))
		}
	}))
	defer driveSrv.Close()

	cli, err := NewOfflineClient(OfflineConfig{
		AccountID:       "acc-pikpak-2",
		RawAdditionJSON: `{"refresh_token":"rt-1","access_token":"at-stale","platform":"web"}`,
		DriveAPIBase:    driveSrv.URL,
		UserAPIBase:     userSrv.URL,
	})
	if err != nil {
		t.Fatalf("NewOfflineClient failed: %v", err)
	}

	// 1. 401/error_code=16 自动刷新并重试成功
	mode = "retry401"
	job, err := cli.SubmitOfflineTask(ctx, "/", "https://example.com/archive.zip", "")
	if err != nil || job.RemoteID != "pp-retry-ok" || refreshCount.Load() != 1 {
		t.Fatalf("401 自动续期重试失败: job=%+v refresh=%d err=%v", job, refreshCount.Load(), err)
	}

	// 2. 人机验证触发 ErrNeedRelogin（严禁绕过）
	mode = "captcha"
	if _, err := cli.SubmitOfflineTask(ctx, "/", "https://example.com/a.bin", ""); !errors.Is(err, errs.ErrNeedRelogin) {
		t.Fatalf("人机校验期望 ErrNeedRelogin，实际: %v", err)
	}

	// 3. 空间不足触发 ErrQuotaExceeded
	mode = "quota"
	if _, err := cli.SubmitOfflineTask(ctx, "/", "https://example.com/a.bin", ""); !errors.Is(err, errs.ErrQuotaExceeded) {
		t.Fatalf("空间不足期望 ErrQuotaExceeded，实际: %v", err)
	}

	// 4. 限流触发 ErrRateLimited
	mode = "ratelimit"
	if _, err := cli.SubmitOfflineTask(ctx, "/", "ed2k://|file|test.mkv|1234|ABCD|/", ""); !errors.Is(err, errs.ErrRateLimited) {
		t.Fatalf("限流期望 ErrRateLimited，实际: %v", err)
	}

	// 5. 非法协议直接拦截，不发网络请求
	for _, bad := range []string{"", "ftp://example.com/a.zip", "file:///etc/passwd", "javascript:alert(1)", "http://"} {
		if _, err := cli.SubmitOfflineTask(ctx, "/", bad, ""); !errors.Is(err, errs.ErrNotSupported) {
			t.Fatalf("非法链接 %q 期望 ErrNotSupported，实际: %v", bad, err)
		}
	}
}
