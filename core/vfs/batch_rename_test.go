package vfs

import (
	"reflect"
	"strings"
	"testing"
)

func TestBatchRenameReplaceAffixTrimCase(t *testing.T) {
	src := []string{
		"/docs/  Hello   World_2025 .TXT ",
		"/docs/draft_01.md",
	}
	siblings := map[string]map[string]bool{
		"/docs": {
			"  Hello   World_2025 .TXT ": true,
			"draft_01.md":                 true,
		},
	}

	rules := []BatchRenameRule{
		{Type: BatchRenameRuleTrim},
		{Type: BatchRenameRuleReplace, Find: "2025", Replace: "2026"},
		{Type: BatchRenameRuleCase, CaseMode: CaseModeExtLower},
		{Type: BatchRenameRuleCase, CaseMode: CaseModeTitle},
		{Type: BatchRenameRuleAffix, Prefix: "[V2] ", Suffix: "_final"},
	}

	items, hasConflict, err := ComputeBatchRenamePlan(src, siblings, rules)
	if err != nil {
		t.Fatalf("ComputeBatchRenamePlan 失败: %v", err)
	}
	if hasConflict {
		t.Fatalf("不应存在冲突: %+v", items)
	}
	if items[0].DstName != "[V2] Hello World_2026_final.txt" {
		t.Fatalf("第一项结果不符: got=%q", items[0].DstName)
	}
	if items[1].DstName != "[V2] Draft_01_final.md" {
		t.Fatalf("第二项结果不符: got=%q", items[1].DstName)
	}
}

func TestBatchRenameRegexAndInvalidRegexError(t *testing.T) {
	// 1. 合法正则替换（含捕获组反向引用与忽略大小写）
	items, hasConflict, err := ComputeBatchRenamePlan(
		[]string{"/media/IMG_0042_Holiday.JPG"},
		nil,
		[]BatchRenameRule{
			{
				Type:       BatchRenameRuleReplace,
				Find:       `^img_(\d+)_([^.]+)\.jpg$`,
				Replace:    "$2-$1.jpg",
				UseRegex:   true,
				IgnoreCase: true,
			},
		},
	)
	if err != nil || hasConflict {
		t.Fatalf("合法正则替换失败: err=%v conflict=%v items=%+v", err, hasConflict, items)
	}
	if items[0].DstName != "Holiday-0042.jpg" {
		t.Fatalf("正则替换结果不符: got=%q", items[0].DstName)
	}

	// 2. 非法正则必须返回显式错误
	_, _, err = ComputeBatchRenamePlan(
		[]string{"/media/a.txt"},
		nil,
		[]BatchRenameRule{
			{Type: BatchRenameRuleReplace, Find: "[unclosed", Replace: "x", UseRegex: true},
		},
	)
	if err == nil {
		t.Fatal("非法正则未返回错误")
	}
}

func TestBatchRenameSequenceNaturalSortAndTemplates(t *testing.T) {
	src := []string{
		"/clips/clip10.mp4",
		"/clips/clip2.mp4",
		"/clips/clip1.mp4",
	}

	// 1. 使用 {num:03} 模板并按自然排序递增
	items, hasConflict, err := ComputeBatchRenamePlan(
		src,
		nil,
		[]BatchRenameRule{
			{
				Type:   BatchRenameRuleSequence,
				Prefix: "{num:03}_",
				Start:  1,
				Step:   1,
			},
		},
	)
	if err != nil || hasConflict {
		t.Fatalf("sequence 失败: err=%v conflict=%v", err, hasConflict)
	}
	gotBySrc := map[string]string{}
	for _, it := range items {
		gotBySrc[it.SrcName] = it.DstName
	}
	want := map[string]string{
		"clip1.mp4":  "001_clip1.mp4",
		"clip2.mp4":  "002_clip2.mp4",
		"clip10.mp4": "003_clip10.mp4",
	}
	if !reflect.DeepEqual(gotBySrc, want) {
		t.Fatalf("自然排序编号结果不符: got=%v want=%v", gotBySrc, want)
	}

	// 2. 无模板时默认追加零填充序号
	items2, hasConflict2, err := ComputeBatchRenamePlan(
		[]string{"/clips/a10.txt", "/clips/a2.txt"},
		nil,
		[]BatchRenameRule{
			{Type: BatchRenameRuleSequence, Start: 5, Step: 5, PadWidth: 4},
		},
	)
	if err != nil || hasConflict2 {
		t.Fatalf("默认 sequence 失败: err=%v conflict=%v", err, hasConflict2)
	}
	if items2[0].DstName != "a10_0010.txt" || items2[1].DstName != "a2_0005.txt" {
		t.Fatalf("默认填充序号结果不符: %+v", items2)
	}
}

func TestBatchRenameEpisodeNormalize(t *testing.T) {
	src := []string{
		"/tv/Show.EP01.1080p.mkv",
		"/tv/Show_E2_x264.mp4",
		"/tv/番剧 第3集 字幕.mkv",
		"/tv/剧集第2季第4集.mp4",
		"/tv/Anime.S1E5.mkv",
		"/tv/[06] Finale.mkv",
		"/tv/Already.S01E07.mkv",
	}

	items, hasConflict, err := ComputeBatchRenamePlan(
		src,
		nil,
		[]BatchRenameRule{{Type: BatchRenameRuleEpisode}},
	)
	if err != nil || hasConflict {
		t.Fatalf("episode 规则失败: err=%v conflict=%v", err, hasConflict)
	}

	expected := []struct {
		dst    string
		status string
	}{
		{"Show.S01E01.1080p.mkv", RenameStatusOK},
		{"Show_S01E02_x264.mp4", RenameStatusOK},
		{"番剧 S01E03 字幕.mkv", RenameStatusOK},
		{"剧集S02E04.mp4", RenameStatusOK},
		{"Anime.S01E05.mkv", RenameStatusOK},
		{"S01E06 Finale.mkv", RenameStatusOK},
		{"Already.S01E07.mkv", RenameStatusUnchanged},
	}

	for i, exp := range expected {
		if items[i].DstName != exp.dst || items[i].Status != exp.status {
			t.Errorf("case %d (%s): got=(%q, %s), want=(%q, %s)",
				i, items[i].SrcName, items[i].DstName, items[i].Status, exp.dst, exp.status)
		}
	}
}

func TestBatchRenameConflictsAndInvalidChars(t *testing.T) {
	siblings := map[string]map[string]bool{
		"/dir": {
			"a.txt":     true,
			"b.txt":     true,
			"taken.txt": true,
		},
	}

	// 1. 与目录内非本批文件重名 -> conflict_existing
	items, hasConflict, err := ComputeBatchRenamePlan(
		[]string{"/dir/a.txt"},
		siblings,
		[]BatchRenameRule{{Type: BatchRenameRuleReplace, Find: "a", Replace: "taken"}},
	)
	if err != nil {
		t.Fatal(err)
	}
	if !hasConflict || items[0].Status != RenameStatusConflictExisting {
		t.Fatalf("期望 conflict_existing: conflict=%v items=%+v", hasConflict, items)
	}

	// 2. 批内两个文件映射到同一个目标名 -> conflict_duplicate
	itemsDup, hasDup, err := ComputeBatchRenamePlan(
		[]string{"/dir/a.txt", "/dir/b.txt"},
		siblings,
		[]BatchRenameRule{{Type: BatchRenameRuleReplace, Find: `^[ab]`, Replace: "same", UseRegex: true}},
	)
	if err != nil {
		t.Fatal(err)
	}
	if !hasDup || itemsDup[0].Status != RenameStatusConflictDuplicate || itemsDup[1].Status != RenameStatusConflictDuplicate {
		t.Fatalf("期望 conflict_duplicate: conflict=%v items=%+v", hasDup, itemsDup)
	}

	// 3. 非法文件名字符 -> invalid_char
	itemsInv, hasInv, err := ComputeBatchRenamePlan(
		[]string{"/dir/a.txt"},
		siblings,
		[]BatchRenameRule{{Type: BatchRenameRuleReplace, Find: "a", Replace: "bad:name?"}},
	)
	if err != nil {
		t.Fatal(err)
	}
	if !hasInv || itemsInv[0].Status != RenameStatusInvalidChar {
		t.Fatalf("期望 invalid_char: conflict=%v items=%+v", hasInv, itemsInv)
	}

	// 4. 目标恰好命中批内另一个保持不变（unchanged）的文件 -> 必须报冲突
	itemsUnchangedHit, hasUnchangedHit, err := ComputeBatchRenamePlan(
		[]string{"/dir/a.txt", "/dir/b.txt"},
		siblings,
		[]BatchRenameRule{{Type: BatchRenameRuleReplace, Find: "a.txt", Replace: "b.txt"}},
	)
	if err != nil {
		t.Fatal(err)
	}
	if !hasUnchangedHit || itemsUnchangedHit[0].Status != RenameStatusConflictDuplicate || itemsUnchangedHit[1].Status != RenameStatusUnchanged {
		t.Fatalf("与未改名同伴碰撞应阻断: conflict=%v items=%+v", hasUnchangedHit, itemsUnchangedHit)
	}
}

func simulateRenameSteps(t *testing.T, state map[string]string, steps []RenameStep) {
	t.Helper()
	for idx, st := range steps {
		content, ok := state[st.SrcPath]
		if !ok {
			t.Fatalf("步骤 %d 源不存在: %s", idx, st.SrcPath)
		}
		if _, exists := state[st.DstPath]; exists {
			t.Fatalf("步骤 %d 目标已存在造成覆盖风险: %s -> %s", idx, st.SrcPath, st.DstPath)
		}
		delete(state, st.SrcPath)
		state[st.DstPath] = content
	}
}

func TestBatchRenameSwapCycleAndChainBuildSteps(t *testing.T) {
	// 1. 互换环 a.txt <-> b.txt（不能被误标为 conflict_existing）
	siblings := map[string]map[string]bool{
		"/swap": {
			"a.txt": true,
			"b.txt": true,
		},
	}
	items, hasConflict, err := ComputeBatchRenamePlan(
		[]string{"/swap/a.txt", "/swap/b.txt"},
		siblings,
		[]BatchRenameRule{
			{Type: BatchRenameRuleReplace, Find: "a.txt", Replace: "__TMP_SWAP__"},
			{Type: BatchRenameRuleReplace, Find: "b.txt", Replace: "a.txt"},
			{Type: BatchRenameRuleReplace, Find: "__TMP_SWAP__", Replace: "b.txt"},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if hasConflict {
		t.Fatalf("互换不应标为冲突: %+v", items)
	}
	if items[0].Status != RenameStatusOK || items[1].Status != RenameStatusOK {
		t.Fatalf("互换状态应全为 ok: %+v", items)
	}

	steps := BuildRenameSteps(items)
	if len(steps) != 3 || !steps[0].IsTemp || !strings.HasPrefix(steps[0].DstPath, "/swap/.rp_ren_") {
		t.Fatalf("互换环步骤异常: %+v", steps)
	}

	fsState := map[string]string{
		"/swap/a.txt": "payload-A",
		"/swap/b.txt": "payload-B",
	}
	simulateRenameSteps(t, fsState, steps)
	if fsState["/swap/a.txt"] != "payload-B" || fsState["/swap/b.txt"] != "payload-A" || len(fsState) != 2 {
		t.Fatalf("互换执行后数据丢失或错乱: %+v", fsState)
	}

	// 2. 链式移位 a -> b, b -> c（无需临时文件，逆序 2 步完成）
	chainItems := []BatchRenamePreviewItem{
		{SrcPath: "/chain/a.txt", DstPath: "/chain/b.txt", Status: RenameStatusOK},
		{SrcPath: "/chain/b.txt", DstPath: "/chain/c.txt", Status: RenameStatusOK},
	}
	chainSteps := BuildRenameSteps(chainItems)
	if len(chainSteps) != 2 || chainSteps[0].SrcPath != "/chain/b.txt" || chainSteps[1].SrcPath != "/chain/a.txt" {
		t.Fatalf("链式拓扑排序步骤异常: %+v", chainSteps)
	}
	chainState := map[string]string{
		"/chain/a.txt": "A1",
		"/chain/b.txt": "B2",
	}
	simulateRenameSteps(t, chainState, chainSteps)
	if chainState["/chain/b.txt"] != "A1" || chainState["/chain/c.txt"] != "B2" || len(chainState) != 2 {
		t.Fatalf("链式执行后状态错误: %+v", chainState)
	}

	// 3. 三元环 a -> b -> c -> a
	triItems := []BatchRenamePreviewItem{
		{SrcPath: "/tri/a.txt", DstPath: "/tri/b.txt", Status: RenameStatusOK},
		{SrcPath: "/tri/b.txt", DstPath: "/tri/c.txt", Status: RenameStatusOK},
		{SrcPath: "/tri/c.txt", DstPath: "/tri/a.txt", Status: RenameStatusOK},
	}
	triSteps := BuildRenameSteps(triItems)
	triState := map[string]string{
		"/tri/a.txt": "1",
		"/tri/b.txt": "2",
		"/tri/c.txt": "3",
	}
	simulateRenameSteps(t, triState, triSteps)
	if triState["/tri/b.txt"] != "1" || triState["/tri/c.txt"] != "2" || triState["/tri/a.txt"] != "3" || len(triState) != 3 {
		t.Fatalf("三元环执行后状态错误: %+v", triState)
	}
}
