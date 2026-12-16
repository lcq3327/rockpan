package store

import (
	"context"
	"errors"
	"testing"

	"github.com/lcq3327/rockpan/core/errs"
)

func seedP507Account(t *testing.T, st *Store, accID, drvName, label string) {
	t.Helper()
	if err := st.SaveAccountWithCredential(context.Background(), Account{
		ID:     accID,
		Driver: drvName,
		Label:  label,
		Status: "ok",
	}, Credential{
		AccountID: accID,
		Cipher:    []byte("cipher-" + accID),
		Nonce:     []byte("0123456789ab"),
	}); err != nil {
		t.Fatalf("SaveAccountWithCredential(%s) failed: %v", accID, err)
	}
}

func TestAutoRuleStoreCRUDAndPrune(t *testing.T) {
	ctx := context.Background()
	st := openTestStoreS704(t)
	seedP507Account(t, st, "acc-ar-1", "Quark", "整理目标盘")

	created, err := st.CreateAutoRule(ctx, AutoRule{
		Name:            "照片归档",
		SourceKind:      AutoRuleSourceLocal,
		SourceDir:       `D:\Photos`,
		TargetAccountID: "acc-ar-1",
		TargetDir:       "/quark/Photos",
		Action:          AutoRuleActionCopy,
		MatchExtJSON:    `[".jpg",".png"]`,
		MatchRegex:      `^IMG_`,
		MinBytes:        1024,
		MaxBytes:        10485760,
		MinAgeSec:       120,
		ScheduleCron:    "*/15 * * * *",
		WifiOnly:        true,
		Enabled:         true,
	})
	if err != nil {
		t.Fatalf("CreateAutoRule failed: %v", err)
	}
	if created.ID == "" || !created.WifiOnly || !created.Enabled {
		t.Fatalf("unexpected created rule: %+v", created)
	}

	got, err := st.GetAutoRule(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetAutoRule failed: %v", err)
	}
	if got.Name != "照片归档" || got.MinAgeSec != 120 || got.ScheduleCron != "*/15 * * * *" {
		t.Fatalf("GetAutoRule mismatch: %+v", got)
	}

	got.Name = "照片加密归档"
	got.Action = AutoRuleActionEncryptIn
	got.WifiOnly = false
	updated, err := st.UpdateAutoRule(ctx, got)
	if err != nil {
		t.Fatalf("UpdateAutoRule failed: %v", err)
	}
	if updated.Name != "照片加密归档" || updated.Action != AutoRuleActionEncryptIn || updated.WifiOnly {
		t.Fatalf("UpdateAutoRule mismatch: %+v", updated)
	}

	if err := st.TouchAutoRuleLastRun(ctx, created.ID, 1700001234); err != nil {
		t.Fatalf("TouchAutoRuleLastRun failed: %v", err)
	}
	rules, err := st.ListAutoRules(ctx)
	if err != nil || len(rules) != 1 || rules[0].LastRunAt != 1700001234 {
		t.Fatalf("ListAutoRules unexpected: len=%d err=%v rules=%+v", len(rules), err, rules)
	}

	now := int64(1800000000)
	oldRun, err := st.InsertAutoRuleRun(ctx, AutoRuleRun{
		RuleID:    created.ID,
		StartedAt: now - 95*86400,
		Status:    AutoRuleRunRunning,
	})
	if err != nil {
		t.Fatalf("InsertAutoRuleRun(old) failed: %v", err)
	}
	recentRun, err := st.InsertAutoRuleRun(ctx, AutoRuleRun{
		RuleID:    created.ID,
		StartedAt: now - 5*86400,
		Status:    AutoRuleRunRunning,
	})
	if err != nil {
		t.Fatalf("InsertAutoRuleRun(recent) failed: %v", err)
	}
	if err := st.FinishAutoRuleRun(ctx, recentRun.ID, AutoRuleRunOK, 5, 4, 1, "已入队 4 个，跳过 1 个", now-5*86400+10); err != nil {
		t.Fatalf("FinishAutoRuleRun failed: %v", err)
	}

	runs, err := st.ListAutoRuleRuns(ctx, created.ID, 10)
	if err != nil || len(runs) != 2 {
		t.Fatalf("ListAutoRuleRuns unexpected: len=%d err=%v", len(runs), err)
	}
	if runs[0].ID != recentRun.ID || runs[0].QueuedCount != 4 || runs[0].SkippedCount != 1 || runs[0].Status != AutoRuleRunOK {
		t.Fatalf("recent run fields mismatch: %+v", runs[0])
	}

	pruned, err := st.PruneOldAutoRuleRuns(ctx, now-90*86400)
	if err != nil || pruned != 1 {
		t.Fatalf("PruneOldAutoRuleRuns expected 1, got %d (err=%v)", pruned, err)
	}
	afterPrune, err := st.ListAutoRuleRuns(ctx, created.ID, 10)
	if err != nil || len(afterPrune) != 1 || afterPrune[0].ID != recentRun.ID {
		t.Fatalf("expected only recent run %s, got %+v (old=%s)", recentRun.ID, afterPrune, oldRun.ID)
	}

	if err := st.DeleteAutoRule(ctx, created.ID); err != nil {
		t.Fatalf("DeleteAutoRule failed: %v", err)
	}
	if _, err := st.GetAutoRule(ctx, created.ID); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
	afterDelRuns, err := st.ListAutoRuleRuns(ctx, created.ID, 10)
	if err != nil || len(afterDelRuns) != 0 {
		t.Fatalf("expected cascade delete of runs, got %+v err=%v", afterDelRuns, err)
	}
}

func TestTrashStoreCRUDAndExpiry(t *testing.T) {
	ctx := context.Background()
	st := openTestStoreS704(t)
	seedP507Account(t, st, "acc-tr-1", "Quark", "测试盘A")
	seedP507Account(t, st, "acc-tr-2", "BaiduNetdisk", "测试盘B")

	now := int64(1800000000)

	// 加密条目的明文列必须为空，否则在 store 边界即拒绝落盘
	if _, err := st.InsertTrashItem(ctx, TrashItem{
		AccountID:     "acc-tr-1",
		Track:         TrashTrackVFSSoft,
		IsEncrypted:   true,
		DisplayName:   "leak.txt",
		SealedMetaB64: "sealed-payload",
	}); !errors.Is(err, errs.ErrPermission) {
		t.Fatalf("expected ErrPermission when encrypted trash item contains plaintext display_name, got %v", err)
	}

	expiredItem, err := st.InsertTrashItem(ctx, TrashItem{
		ID:           "tr-expired",
		AccountID:    "acc-tr-1",
		Track:        TrashTrackVFSSoft,
		IsEncrypted:  false,
		DisplayName:  "old.log",
		OrigVFSPath:  "/quark/old.log",
		TrashVFSPath: "/quark/.rockpan_trash/tr-expired__old.log",
		SizeBytes:    256,
		DeletedAt:    now - 40*86400,
		ExpiresAt:    now - 10,
	})
	if err != nil {
		t.Fatalf("InsertTrashItem(expired) failed: %v", err)
	}

	activeEncItem, err := st.InsertTrashItem(ctx, TrashItem{
		ID:            "tr-enc-1",
		AccountID:     "acc-tr-1",
		Track:         TrashTrackVFSSoft,
		IsEncrypted:   true,
		SealedMetaB64: "c2VhbGVk",
		SizeBytes:     4096,
		DeletedAt:     now - 100,
		ExpiresAt:     now + 20*86400,
	})
	if err != nil {
		t.Fatalf("InsertTrashItem(encrypted) failed: %v", err)
	}

	otherAccItem, err := st.InsertTrashItem(ctx, TrashItem{
		ID:           "tr-other",
		AccountID:    "acc-tr-2",
		Track:        TrashTrackVFSSoft,
		DisplayName:  "note.md",
		OrigVFSPath:  "/baidu/note.md",
		TrashVFSPath: "/baidu/.rockpan_trash/tr-other__note.md",
		SizeBytes:    64,
		DeletedAt:    now - 50,
		ExpiresAt:    now + 29*86400,
	})
	if err != nil {
		t.Fatalf("InsertTrashItem(other) failed: %v", err)
	}

	gotEnc, err := st.GetTrashItem(ctx, activeEncItem.ID)
	if err != nil || !gotEnc.IsEncrypted || gotEnc.DisplayName != "" || gotEnc.OrigVFSPath != "" || gotEnc.TrashVFSPath != "" {
		t.Fatalf("GetTrashItem(encrypted) unexpected: %+v err=%v", gotEnc, err)
	}

	acc1List, err := st.ListTrashItems(ctx, "acc-tr-1")
	if err != nil || len(acc1List) != 2 {
		t.Fatalf("ListTrashItems(acc-tr-1) expected 2, got %d err=%v", len(acc1List), err)
	}
	allList, err := st.ListTrashItems(ctx, "")
	if err != nil || len(allList) != 3 {
		t.Fatalf("ListTrashItems(all) expected 3, got %d err=%v", len(allList), err)
	}

	expired, err := st.ListExpiredTrashItems(ctx, now)
	if err != nil || len(expired) != 1 || expired[0].ID != expiredItem.ID {
		t.Fatalf("ListExpiredTrashItems unexpected: %+v err=%v", expired, err)
	}

	if err := st.DeleteTrashItem(ctx, otherAccItem.ID); err != nil {
		t.Fatalf("DeleteTrashItem failed: %v", err)
	}
	if _, err := st.GetTrashItem(ctx, otherAccItem.ID); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
}
