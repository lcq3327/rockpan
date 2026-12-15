package store

import (
	"context"
	"testing"
)

func openTestStoreS704(t *testing.T) *Store {
	t.Helper()
	st, err := Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatalf("Open(:memory:) failed: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestFileIndexFTSTrigramAndShortFallback(t *testing.T) {
	ctx := context.Background()
	st := openTestStoreS704(t)

	err := st.UpsertFileIndexEntries(ctx, []FileIndexEntry{
		{AccountID: "acc-1", VFSPath: "/work/2026年度财务报告.pdf", Name: "2026年度财务报告.pdf", Size: 2048, MTime: 1700000100},
		{AccountID: "acc-1", VFSPath: "/work/notes/Architecture-Guide.md", Name: "Architecture-Guide.md", Size: 512, MTime: 1700000200},
		{AccountID: "acc-2", VFSPath: "/media/Holiday_100%.jpg", Name: "Holiday_100%.jpg", Size: 4096, MTime: 1700000300},
	})
	if err != nil {
		t.Fatalf("UpsertFileIndexEntries failed: %v", err)
	}

	// 幂等覆盖同一 VFSPath，不应产生重复行
	err = st.UpsertFileIndexEntries(ctx, []FileIndexEntry{
		{AccountID: "acc-1", VFSPath: "/work/2026年度财务报告.pdf", Name: "2026年度财务报告.pdf", Size: 4096, MTime: 1700000900},
	})
	if err != nil {
		t.Fatalf("UpsertFileIndexEntries overwrite failed: %v", err)
	}

	// >=3 字符中文子串走 FTS5 trigram
	zhHits, err := st.SearchFileIndex(ctx, FileIndexQuery{Keyword: "财务报"})
	if err != nil {
		t.Fatalf("SearchFileIndex(财务报) failed: %v", err)
	}
	if len(zhHits) != 1 || zhHits[0].Size != 4096 || zhHits[0].Ext != "pdf" {
		t.Fatalf("unexpected zh trigram hits: %+v", zhHits)
	}

	// >=3 字符英文大小写不敏感与带连字符关键词
	enHits, err := st.SearchFileIndex(ctx, FileIndexQuery{Keyword: "architecture guide"})
	if err != nil {
		t.Fatalf("SearchFileIndex(architecture guide) failed: %v", err)
	}
	if len(enHits) != 1 || enHits[0].VFSPath != "/work/notes/Architecture-Guide.md" {
		t.Fatalf("unexpected en trigram hits: %+v", enHits)
	}

	// 1~2 字符短词回退 LIKE（trigram 单字/双字无法匹配 3-gram）
	shortHits, err := st.SearchFileIndex(ctx, FileIndexQuery{Keyword: "报告"})
	if err != nil {
		t.Fatalf("SearchFileIndex(报告) failed: %v", err)
	}
	if len(shortHits) != 1 || shortHits[0].VFSPath != "/work/2026年度财务报告.pdf" {
		t.Fatalf("unexpected short keyword hits: %+v", shortHits)
	}

	// LIKE 通配符字符（% / _）必须严格转义，不得误命中
	pctHits, err := st.SearchFileIndex(ctx, FileIndexQuery{Keyword: "100%"})
	if err != nil {
		t.Fatalf("SearchFileIndex(100%%) failed: %v", err)
	}
	if len(pctHits) != 1 || pctHits[0].AccountID != "acc-2" {
		t.Fatalf("unexpected wildcard-escaped hits: %+v", pctHits)
	}

	// Prefix 与 AccountID 作用域过滤
	scoped, err := st.SearchFileIndex(ctx, FileIndexQuery{
		Keyword:   "报告",
		AccountID: "acc-2",
		Prefix:    "/work",
	})
	if err != nil {
		t.Fatalf("SearchFileIndex(scoped) failed: %v", err)
	}
	if len(scoped) != 0 {
		t.Fatalf("expected 0 scoped hits, got %+v", scoped)
	}

	// ReplaceFileIndexPrefix 原子清除旧目录残留并替换新列表
	err = st.ReplaceFileIndexPrefix(ctx, "acc-1", "/work/notes", []FileIndexEntry{
		{AccountID: "acc-1", VFSPath: "/work/notes/FreshPlan.md", Name: "FreshPlan.md", Size: 128, MTime: 1700001000},
	})
	if err != nil {
		t.Fatalf("ReplaceFileIndexPrefix failed: %v", err)
	}
	oldNoteHits, err := st.SearchFileIndex(ctx, FileIndexQuery{Keyword: "Architecture"})
	if err != nil {
		t.Fatalf("SearchFileIndex(Architecture after replace) failed: %v", err)
	}
	if len(oldNoteHits) != 0 {
		t.Fatalf("expected Architecture-Guide.md purged after replace, got %+v", oldNoteHits)
	}
	newNoteHits, err := st.SearchFileIndex(ctx, FileIndexQuery{Keyword: "FreshPlan"})
	if err != nil {
		t.Fatalf("SearchFileIndex(FreshPlan) failed: %v", err)
	}
	if len(newNoteHits) != 1 {
		t.Fatalf("expected FreshPlan.md after replace, got %+v", newNoteHits)
	}

	cnt, err := st.CountFileIndexByAccount(ctx, "acc-1")
	if err != nil {
		t.Fatalf("CountFileIndexByAccount failed: %v", err)
	}
	if cnt != 2 {
		t.Fatalf("expected acc-1 count=2, got %d", cnt)
	}

	deleted, err := st.DeleteAccountFileIndex(ctx, "acc-1")
	if err != nil || deleted != 2 {
		t.Fatalf("DeleteAccountFileIndex got deleted=%d err=%v", deleted, err)
	}
}

func TestOpLogInsertListUpdate(t *testing.T) {
	ctx := context.Background()
	st := openTestStoreS704(t)

	inserted, err := st.InsertOpLogs(ctx, []OpLog{
		{BatchID: "batch-a", OpType: "copy", SrcPath: "/a/1.txt", DstPath: "/b/1.txt", Status: OpLogStatusOK, TS: 1700000001},
		{BatchID: "batch-a", OpType: "copy", SrcPath: "/a/2.txt", DstPath: "/b/2.txt", Status: OpLogStatusFailed, ErrMsg: "network timeout", TS: 1700000002},
		{BatchID: "batch-b", OpType: "delete", SrcPath: "/a/3.txt", Status: OpLogStatusOK, TS: 1700000003},
	})
	if err != nil {
		t.Fatalf("InsertOpLogs failed: %v", err)
	}
	if len(inserted) != 3 || inserted[1].ID <= 0 {
		t.Fatalf("unexpected inserted items: %+v", inserted)
	}

	failedItems, total, err := st.ListOpLogs(ctx, OpLogFilter{Status: OpLogStatusFailed, Limit: 10})
	if err != nil {
		t.Fatalf("ListOpLogs(failed) failed: %v", err)
	}
	if total != 1 || len(failedItems) != 1 || failedItems[0].BatchID != "batch-a" {
		t.Fatalf("unexpected failed items total=%d items=%+v", total, failedItems)
	}

	updated, err := st.UpdateOpLogStatus(ctx, failedItems[0].ID, OpLogStatusOK, "", 1700000100)
	if err != nil {
		t.Fatalf("UpdateOpLogStatus failed: %v", err)
	}
	if updated.Status != OpLogStatusOK || updated.ErrMsg != "" || updated.TS != 1700000100 {
		t.Fatalf("unexpected updated op_log: %+v", updated)
	}

	got, err := st.GetOpLog(ctx, updated.ID)
	if err != nil || got.Status != OpLogStatusOK {
		t.Fatalf("GetOpLog failed: got=%+v err=%v", got, err)
	}
}
