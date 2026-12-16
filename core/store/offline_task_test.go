package store

import (
	"context"
	"errors"
	"testing"

	"github.com/lcq3327/rockpan/core/errs"
)

func TestOfflineTaskStoreCRUDFilteringAndCascade(t *testing.T) {
	ctx := context.Background()
	st := openTestStoreS704(t)
	seedP507Account(t, st, "acc-off-1", "PikPak", "PikPak 空间")
	seedP507Account(t, st, "acc-off-2", "BaiduNetdisk", "百度空间")

	// 1. 非法输入校验
	badCases := []OfflineTask{
		{AccountID: "", Mode: OfflineModeNativeCloud, SourceURL: "https://example.com/a.zip", TargetVFSDir: "/pp"},
		{AccountID: "acc-off-1", Mode: "fake_cloud", SourceURL: "https://example.com/a.zip", TargetVFSDir: "/pp"},
		{AccountID: "acc-off-1", Mode: OfflineModeNativeCloud, SourceURL: "", TargetVFSDir: "/pp"},
		{AccountID: "acc-off-1", Mode: OfflineModeNativeCloud, SourceURL: "https://example.com/a.zip", TargetVFSDir: "/pp/../etc"},
		{AccountID: "acc-off-1", Mode: OfflineModeNativeCloud, SourceURL: "https://example.com/a.zip", TargetVFSDir: "/pp", Status: "bad_status"},
	}
	for i, tc := range badCases {
		if _, err := st.CreateOfflineTask(ctx, tc); err == nil {
			t.Fatalf("badCase[%d] 期望返回校验错误: %+v", i, tc)
		}
	}

	// 2. 创建并查询不同模式与账号的任务
	t1, err := st.CreateOfflineTask(ctx, OfflineTask{
		AccountID:    "acc-off-1",
		Mode:         OfflineModeNativeCloud,
		SourceURL:    "magnet:?xt=urn:btih:abcdef",
		TargetVFSDir: "/pikpak/Movies/",
		TaskName:     "debian.iso",
		RemoteTaskID: "pp-job-1",
		Status:       OfflineStatusRunning,
		ProgressPct:  150, // 应自动夹紧为 100
		TotalBytes:   2048,
	})
	if err != nil {
		t.Fatalf("CreateOfflineTask(t1) failed: %v", err)
	}
	if t1.ID == "" || t1.TargetVFSDir != "/pikpak/Movies" || t1.ProgressPct != 100 {
		t.Fatalf("t1 规范化结果异常: %+v", t1)
	}

	t2, err := st.CreateOfflineTask(ctx, OfflineTask{
		AccountID:    "acc-off-2",
		Mode:         OfflineModeAria2Relay,
		SourceURL:    "https://example.com/release.tar.gz",
		TargetVFSDir: "/baidu/Downloads",
		TaskName:     "release.tar.gz",
		RemoteTaskID: "gid-100",
	})
	if err != nil {
		t.Fatalf("CreateOfflineTask(t2) failed: %v", err)
	}
	if t2.Status != OfflineStatusQueued || t2.ProgressPct != 0 {
		t.Fatalf("t2 默认状态异常: %+v", t2)
	}

	// 3. 列表与按账号过滤
	all, err := st.ListOfflineTasks(ctx, "", 0)
	if err != nil || len(all) != 2 {
		t.Fatalf("ListOfflineTasks(all) 期望 2 条，实际=%d err=%v", len(all), err)
	}
	onlyBaidu, err := st.ListOfflineTasks(ctx, "acc-off-2", 0)
	if err != nil || len(onlyBaidu) != 1 || onlyBaidu[0].ID != t2.ID {
		t.Fatalf("ListOfflineTasks(acc-off-2) 过滤异常: %+v err=%v", onlyBaidu, err)
	}

	// 4. 状态与进度流转
	updFail, err := st.UpdateOfflineTaskProgress(ctx, t2.ID, OfflineStatusFailed, 45, 4096, "", "", "", "aria2 rpc error")
	if err != nil {
		t.Fatalf("UpdateOfflineTaskProgress(failed) failed: %v", err)
	}
	if updFail.Status != OfflineStatusFailed || updFail.ProgressPct != 45 || updFail.ErrMsg != "aria2 rpc error" || updFail.TotalBytes != 4096 {
		t.Fatalf("updFail 字段异常: %+v", updFail)
	}

	updDone, err := st.UpdateOfflineTaskProgress(ctx, t2.ID, OfflineStatusDone, 99, -1, "", "xf-upload-1", "release-final.tar.gz", "ignored err")
	if err != nil {
		t.Fatalf("UpdateOfflineTaskProgress(done) failed: %v", err)
	}
	if updDone.Status != OfflineStatusDone || updDone.ProgressPct != 100 || updDone.ErrMsg != "" || updDone.XferTaskID != "xf-upload-1" || updDone.TaskName != "release-final.tar.gz" || updDone.TotalBytes != 4096 {
		t.Fatalf("updDone 状态转换异常: %+v", updDone)
	}

	// 5. 手动删除与账号级联删除
	if err := st.DeleteOfflineTask(ctx, t2.ID); err != nil {
		t.Fatalf("DeleteOfflineTask failed: %v", err)
	}
	if _, err := st.GetOfflineTask(ctx, t2.ID); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("删除后期望 ErrNotFound，实际 %v", err)
	}
	if err := st.DeleteAccount(ctx, "acc-off-1"); err != nil {
		t.Fatalf("DeleteAccount failed: %v", err)
	}
	left, err := st.ListOfflineTasks(ctx, "", 0)
	if err != nil || len(left) != 0 {
		t.Fatalf("级联删除账号后离线队列应为空，实际=%+v err=%v", left, err)
	}
}
