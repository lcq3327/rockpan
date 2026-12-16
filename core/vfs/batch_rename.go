package vfs

import (
	"fmt"
	"hash/fnv"
	stdpath "path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// 批量重命名规则类型枚举，对齐前端 BatchRenameRuleType 契约。
const (
	BatchRenameRuleReplace  = "replace"
	BatchRenameRuleAffix    = "affix"
	BatchRenameRuleTrim     = "trim"
	BatchRenameRuleSequence = "sequence"
	BatchRenameRuleEpisode  = "episode"
	BatchRenameRuleCase     = "case"
)

// 批量重命名预览项状态枚举，对齐前端 BatchRenamePreviewItemDTO.status 契约。
const (
	RenameStatusOK                = "ok"
	RenameStatusUnchanged         = "unchanged"
	RenameStatusConflictExisting  = "conflict_existing"
	RenameStatusConflictDuplicate = "conflict_duplicate"
	RenameStatusInvalidChar       = "invalid_char"
)

// 大小写转换模式枚举。
const (
	CaseModeLower    = "lower"
	CaseModeUpper    = "upper"
	CaseModeTitle    = "title"
	CaseModeExtLower = "ext_lower"
)

// BatchRenameRule 定义单条批量重命名规则配置。
type BatchRenameRule struct {
	Type       string `json:"type"`
	Find       string `json:"find,omitempty"`
	Replace    string `json:"replace,omitempty"`
	UseRegex   bool   `json:"use_regex,omitempty"`
	IgnoreCase bool   `json:"ignore_case,omitempty"`
	Prefix     string `json:"prefix,omitempty"`
	Suffix     string `json:"suffix,omitempty"`
	Start      int    `json:"start,omitempty"`
	Step       int    `json:"step,omitempty"`
	PadWidth   int    `json:"pad_width,omitempty"`
	CaseMode   string `json:"case_mode,omitempty"`
}

// BatchRenamePreviewItem 表示批量重命名预览阶段单文件的新旧对照与冲突检查结果。
type BatchRenamePreviewItem struct {
	SrcPath string `json:"src_path"`
	DstPath string `json:"dst_path"`
	SrcName string `json:"src_name"`
	DstName string `json:"dst_name"`
	Status  string `json:"status"`
	Reason  string `json:"reason,omitempty"`
}

// RenameStep 表示经拓扑排序与环拆解后的原子重命名执行步骤。
type RenameStep struct {
	SrcPath string `json:"src_path"`
	DstPath string `json:"dst_path"`
	IsTemp  bool   `json:"is_temp,omitempty"`
}

var (
	reCollapseSpaces = regexp.MustCompile(`\s+`)
	reSeqTemplate    = regexp.MustCompile(`\{num(?::0*(\d+))?\}`)

	// 剧集模式匹配：按语义优先级从高到低依次匹配，保证标准 S01E01 幂等且不误伤分辨率（如 1080p/x264）。
	reEpSeasonEpisode = regexp.MustCompile(`(?i)(^|[^A-Za-z0-9])s0*(\d{1,2})[.\s_-]*e0*(\d{1,3})($|[^A-Za-z0-9])`)
	reEpZHSeasonEp    = regexp.MustCompile(`第\s*0*(\d{1,2})\s*季[\s_-]*第\s*0*(\d{1,3})\s*[集话回期]`)
	reEpZHEpisode     = regexp.MustCompile(`第\s*0*(\d{1,3})\s*[集话回期]`)
	reEpENPrefix      = regexp.MustCompile(`(?i)(^|[^A-Za-z0-9])(?:episode|ep|e)[.\s_-]*0*(\d{1,3})($|[^A-Za-z0-9])`)
	reEpBracketed     = regexp.MustCompile(`(?:\[|【)\s*0*(\d{1,3})\s*(?:\]|】)`)
)

type compiledRenameRule struct {
	rule BatchRenameRule
	re   *regexp.Regexp
}

// IsValidRenameLeafName 校验重命名后的单层文件/目录名是否安全合法（拒绝空名、. / ..、非法路径符号与控制字符）。
func IsValidRenameLeafName(name string) bool {
	if name == "" || strings.TrimSpace(name) == "" || name == "." || name == ".." {
		return false
	}
	for _, r := range name {
		if unicode.IsControl(r) || strings.ContainsRune(`/\:*?"<>|`, r) {
			return false
		}
	}
	return true
}

// ComputeBatchRenamePlan 基于待重命名路径、各父目录现有条目集合及有序规则链生成预览对照表与冲突状态。
func ComputeBatchRenamePlan(
	srcPaths []string,
	existingSiblings map[string]map[string]bool,
	rules []BatchRenameRule,
) ([]BatchRenamePreviewItem, bool, error) {
	compiled, err := compileBatchRenameRules(rules)
	if err != nil {
		return nil, false, err
	}

	normSiblings := make(map[string]map[string]bool, len(existingSiblings))
	for dir, set := range existingSiblings {
		cleanDir := cleanVFSPath(dir)
		copied := make(map[string]bool, len(set))
		for name, ok := range set {
			if ok {
				copied[name] = true
			}
		}
		normSiblings[cleanDir] = copied
	}

	seenSrc := make(map[string]bool, len(srcPaths))
	cleanSrcs := make([]string, 0, len(srcPaths))
	for _, raw := range srcPaths {
		cleanP := cleanVFSPath(raw)
		if cleanP == "/" {
			return nil, false, fmt.Errorf("不能对根目录 / 执行批量重命名")
		}
		if seenSrc[cleanP] {
			continue
		}
		seenSrc[cleanP] = true
		cleanSrcs = append(cleanSrcs, cleanP)
	}

	n := len(cleanSrcs)
	if n == 0 {
		return []BatchRenamePreviewItem{}, false, nil
	}

	curNames := make([]string, n)
	parentDirs := make([]string, n)
	for i, sp := range cleanSrcs {
		parentDirs[i] = stdpath.Dir(sp)
		curNames[i] = stdpath.Base(sp)
	}

	for _, cr := range compiled {
		switch cr.rule.Type {
		case BatchRenameRuleSequence:
			// 按所在目录与当前文件名进行自然排序，确保 f2 排在 f10 前面。
			order := make([]int, n)
			for i := range order {
				order[i] = i
			}
			sort.SliceStable(order, func(a, b int) bool {
				ia, ib := order[a], order[b]
				if parentDirs[ia] != parentDirs[ib] {
					return parentDirs[ia] < parentDirs[ib]
				}
				return naturalLess(curNames[ia], curNames[ib])
			})
			start := cr.rule.Start
			if start <= 0 {
				start = 1
			}
			step := cr.rule.Step
			if step <= 0 {
				step = 1
			}
			for rank, idx := range order {
				val := start + rank*step
				curNames[idx] = applySequenceRule(curNames[idx], cr.rule, val)
			}
		default:
			for i := 0; i < n; i++ {
				curNames[i] = applySingleNameRule(curNames[i], cr)
			}
		}
	}

	items := make([]BatchRenamePreviewItem, n)
	dstPathCounts := make(map[string]int, n)
	validMask := make([]bool, n)
	movingAway := make(map[string]bool, n)

	for i, sp := range cleanSrcs {
		srcName := stdpath.Base(sp)
		dstName := curNames[i]
		dstPath := stdpath.Join(parentDirs[i], dstName)
		items[i] = BatchRenamePreviewItem{
			SrcPath: sp,
			DstPath: dstPath,
			SrcName: srcName,
			DstName: dstName,
		}
		if !IsValidRenameLeafName(dstName) {
			items[i].Status = RenameStatusInvalidChar
			items[i].Reason = "新名称包含非法字符（/\\:*?\"<>| 或控制字符）或为空"
			continue
		}
		validMask[i] = true
		dstPathCounts[dstPath]++
		if dstPath != sp {
			movingAway[sp] = true
		}
	}

	hasConflict := false
	for i := range items {
		if !validMask[i] {
			hasConflict = true
			continue
		}
		it := &items[i]
		if it.DstPath == it.SrcPath {
			it.Status = RenameStatusUnchanged
			continue
		}
		if dstPathCounts[it.DstPath] > 1 {
			it.Status = RenameStatusConflictDuplicate
			it.Reason = "批内存在多个文件映射到相同目标名"
			hasConflict = true
			continue
		}
		// 若目标路径并非本批会搬离原位的源条目之一，且在同目录现有条目中已存在，则标记为现有文件冲突。
		// 若目标正是本批另一个会改名离开的源条目（如 a<->b 互换或 a->b->c 链式），则不判冲突。
		if !movingAway[it.DstPath] {
			if sibs := normSiblings[parentDirs[i]]; sibs != nil && sibs[it.DstName] {
				it.Status = RenameStatusConflictExisting
				it.Reason = "目标文件名与同目录现有条目重名"
				hasConflict = true
				continue
			}
		}
		it.Status = RenameStatusOK
	}

	return items, hasConflict, nil
}

// BuildRenameSteps 对校验通过的重命名项执行拓扑排序并拆分环（插入确定性安全临时名），确保零覆盖零丢数。
func BuildRenameSteps(items []BatchRenamePreviewItem) []RenameStep {
	type activeNode struct {
		srcPath string
		dstPath string
		emitted bool
	}

	nodes := make([]*activeNode, 0, len(items))
	occupied := make(map[string]bool, len(items))
	usedPaths := make(map[string]bool, len(items)*2)

	for _, it := range items {
		if it.Status != RenameStatusOK || it.SrcPath == "" || it.DstPath == "" || it.SrcPath == it.DstPath {
			continue
		}
		nodes = append(nodes, &activeNode{
			srcPath: it.SrcPath,
			dstPath: it.DstPath,
		})
		occupied[it.SrcPath] = true
		usedPaths[it.SrcPath] = true
		usedPaths[it.DstPath] = true
	}
	if len(nodes) == 0 {
		return nil
	}

	steps := make([]RenameStep, 0, len(nodes)+2)

	// 1. 优先消化所有链式末端（目标不在当前 occupied 集合中的节点，如 a->b, b->c 先执行 b->c）。
	for {
		progressed := false
		for _, nd := range nodes {
			if nd.emitted {
				continue
			}
			if !occupied[nd.dstPath] {
				steps = append(steps, RenameStep{
					SrcPath: nd.srcPath,
					DstPath: nd.dstPath,
				})
				delete(occupied, nd.srcPath)
				nd.emitted = true
				progressed = true
			}
		}
		if !progressed {
			break
		}
	}

	// 2. 剩余未输出节点必然形成一个或多个互不相交的有向环（如 a<->b 或 a->b->c->a）。
	//    对每个环选取起点搬入安全临时中转名，再沿反拓扑顺次挪位，最后将临时名落回起点目标。
	byDst := make(map[string]*activeNode, len(nodes))
	for _, nd := range nodes {
		if !nd.emitted {
			byDst[nd.dstPath] = nd
		}
	}

	cycleIdx := 0
	for _, start := range nodes {
		if start.emitted {
			continue
		}
		cycleIdx++
		tempPath := deterministicRelayPath(start.srcPath, cycleIdx, usedPaths)
		usedPaths[tempPath] = true

		// 第一步：将环起点临时移走，腾出 start.srcPath。
		steps = append(steps, RenameStep{
			SrcPath: start.srcPath,
			DstPath: tempPath,
			IsTemp:  true,
		})
		delete(occupied, start.srcPath)
		start.emitted = true

		hole := start.srcPath
		for {
			pred, ok := byDst[hole]
			if !ok || pred.emitted {
				break
			}
			steps = append(steps, RenameStep{
				SrcPath: pred.srcPath,
				DstPath: pred.dstPath,
			})
			delete(occupied, pred.srcPath)
			pred.emitted = true
			hole = pred.srcPath
		}

		// 最后一步：将临时中转文件落入起点原定目标。
		steps = append(steps, RenameStep{
			SrcPath: tempPath,
			DstPath: start.dstPath,
			IsTemp:  false,
		})
	}

	return steps
}

func deterministicRelayPath(srcPath string, cycleIdx int, usedPaths map[string]bool) string {
	dir := stdpath.Dir(srcPath)
	srcName := stdpath.Base(srcPath)
	h := fnv.New32a()
	_, _ = h.Write([]byte(srcPath))
	baseHash := h.Sum32()

	for attempt := 0; ; attempt++ {
		var token string
		if attempt == 0 {
			token = fmt.Sprintf("%08x%d", baseHash, cycleIdx)
		} else {
			token = fmt.Sprintf("%08x%d_%d", baseHash, cycleIdx, attempt)
		}
		cand := stdpath.Join(dir, fmt.Sprintf(".rp_ren_%s_%s", token, srcName))
		if !usedPaths[cand] {
			return cand
		}
	}
}

func compileBatchRenameRules(rules []BatchRenameRule) ([]compiledRenameRule, error) {
	compiled := make([]compiledRenameRule, 0, len(rules))
	for idx, r := range rules {
		switch r.Type {
		case BatchRenameRuleReplace:
			var re *regexp.Regexp
			if r.UseRegex {
				pattern := r.Find
				if r.IgnoreCase {
					pattern = "(?i)" + pattern
				}
				var err error
				re, err = regexp.Compile(pattern)
				if err != nil {
					return nil, fmt.Errorf("第 %d 条替换规则的正则表达式无效: %w", idx+1, err)
				}
			} else if r.IgnoreCase && r.Find != "" {
				pattern := "(?i)" + regexp.QuoteMeta(r.Find)
				re = regexp.MustCompile(pattern)
			}
			compiled = append(compiled, compiledRenameRule{rule: r, re: re})
		case BatchRenameRuleAffix, BatchRenameRuleTrim, BatchRenameRuleSequence, BatchRenameRuleEpisode:
			compiled = append(compiled, compiledRenameRule{rule: r})
		case BatchRenameRuleCase:
			switch r.CaseMode {
			case "", CaseModeLower, CaseModeUpper, CaseModeTitle, CaseModeExtLower:
			default:
				return nil, fmt.Errorf("第 %d 条大小写规则包含不支持的模式 %q", idx+1, r.CaseMode)
			}
			compiled = append(compiled, compiledRenameRule{rule: r})
		default:
			return nil, fmt.Errorf("不支持的批量重命名规则类型 %q", r.Type)
		}
	}
	return compiled, nil
}

func splitStemAndExt(name string) (stem, ext string) {
	ext = stdpath.Ext(name)
	if ext == "" || ext == name {
		return name, ""
	}
	return strings.TrimSuffix(name, ext), ext
}

func applySingleNameRule(name string, cr compiledRenameRule) string {
	r := cr.rule
	switch r.Type {
	case BatchRenameRuleReplace:
		if r.Find == "" {
			return name
		}
		if r.UseRegex && cr.re != nil {
			return cr.re.ReplaceAllString(name, r.Replace)
		}
		if r.IgnoreCase && cr.re != nil {
			return cr.re.ReplaceAllLiteralString(name, r.Replace)
		}
		return strings.ReplaceAll(name, r.Find, r.Replace)

	case BatchRenameRuleAffix:
		stem, ext := splitStemAndExt(name)
		return r.Prefix + stem + r.Suffix + ext

	case BatchRenameRuleTrim:
		trimmedFull := strings.TrimSpace(name)
		stem, ext := splitStemAndExt(trimmedFull)
		cleanedStem := strings.TrimSpace(reCollapseSpaces.ReplaceAllString(stem, " "))
		return cleanedStem + ext

	case BatchRenameRuleEpisode:
		stem, ext := splitStemAndExt(name)
		return normalizeEpisodeStem(stem) + ext

	case BatchRenameRuleCase:
		stem, ext := splitStemAndExt(name)
		mode := r.CaseMode
		if mode == "" {
			mode = CaseModeLower
		}
		switch mode {
		case CaseModeLower:
			return strings.ToLower(stem) + ext
		case CaseModeUpper:
			return strings.ToUpper(stem) + ext
		case CaseModeTitle:
			return toTitleWords(stem) + ext
		case CaseModeExtLower:
			return stem + strings.ToLower(ext)
		default:
			return name
		}
	default:
		return name
	}
}

func applySequenceRule(name string, r BatchRenameRule, seqVal int) string {
	stem, ext := splitStemAndExt(name)
	hasPreTpl := reSeqTemplate.MatchString(r.Prefix)
	hasSufTpl := reSeqTemplate.MatchString(r.Suffix)

	if hasPreTpl || hasSufTpl {
		pre := expandSeqTemplate(r.Prefix, seqVal, r.PadWidth)
		suf := expandSeqTemplate(r.Suffix, seqVal, r.PadWidth)
		return pre + stem + suf + ext
	}

	pad := r.PadWidth
	if pad <= 0 {
		pad = 3
	}
	formatted := formatSeqInt(seqVal, pad)
	if stem == "" {
		return r.Prefix + formatted + r.Suffix + ext
	}
	return r.Prefix + stem + "_" + formatted + r.Suffix + ext
}

func expandSeqTemplate(tpl string, seqVal, defaultPad int) string {
	if tpl == "" {
		return ""
	}
	return reSeqTemplate.ReplaceAllStringFunc(tpl, func(match string) string {
		sub := reSeqTemplate.FindStringSubmatch(match)
		width := defaultPad
		if len(sub) > 1 && sub[1] != "" {
			if parsed, err := strconv.Atoi(sub[1]); err == nil && parsed > 0 {
				width = parsed
			}
		}
		return formatSeqInt(seqVal, width)
	})
}

func formatSeqInt(val, width int) string {
	if width <= 0 {
		return strconv.Itoa(val)
	}
	return fmt.Sprintf("%0*d", width, val)
}

func normalizeEpisodeStem(stem string) string {
	// 1. 优先匹配已带季号与集号的模式（如 S1E2 / S01.E02 / 第2季第3集）。
	if loc := reEpSeasonEpisode.FindStringSubmatchIndex(stem); loc != nil {
		lead := stem[loc[2]:loc[3]]
		sNum, _ := strconv.Atoi(stem[loc[4]:loc[5]])
		eNum, _ := strconv.Atoi(stem[loc[6]:loc[7]])
		trail := stem[loc[8]:loc[9]]
		canon := fmt.Sprintf("%sS%02dE%02d%s", lead, sNum, eNum, trail)
		return stem[:loc[0]] + canon + stem[loc[1]:]
	}
	if loc := reEpZHSeasonEp.FindStringSubmatchIndex(stem); loc != nil {
		sNum, _ := strconv.Atoi(stem[loc[2]:loc[3]])
		eNum, _ := strconv.Atoi(stem[loc[4]:loc[5]])
		canon := fmt.Sprintf("S%02dE%02d", sNum, eNum)
		return stem[:loc[0]] + canon + stem[loc[1]:]
	}
	// 2. 匹配单季默认 S01 的中文/英文/方括号集数模式。
	if loc := reEpZHEpisode.FindStringSubmatchIndex(stem); loc != nil {
		eNum, _ := strconv.Atoi(stem[loc[2]:loc[3]])
		canon := fmt.Sprintf("S01E%02d", eNum)
		return stem[:loc[0]] + canon + stem[loc[1]:]
	}
	if loc := reEpENPrefix.FindStringSubmatchIndex(stem); loc != nil {
		lead := stem[loc[2]:loc[3]]
		eNum, _ := strconv.Atoi(stem[loc[4]:loc[5]])
		trail := stem[loc[6]:loc[7]]
		canon := fmt.Sprintf("%sS01E%02d%s", lead, eNum, trail)
		return stem[:loc[0]] + canon + stem[loc[1]:]
	}
	if loc := reEpBracketed.FindStringSubmatchIndex(stem); loc != nil {
		eNum, _ := strconv.Atoi(stem[loc[2]:loc[3]])
		canon := fmt.Sprintf("S01E%02d", eNum)
		return stem[:loc[0]] + canon + stem[loc[1]:]
	}
	return stem
}

func toTitleWords(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	inWord := false
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if !inWord {
				b.WriteRune(unicode.ToTitle(r))
				inWord = true
			} else {
				b.WriteRune(unicode.ToLower(r))
			}
		} else {
			b.WriteRune(r)
			inWord = false
		}
	}
	return b.String()
}

// naturalLess 按自然排序规则比较两个字符串（数字片段按整数值大小比较）。
func naturalLess(a, b string) bool {
	ia, ib := 0, 0
	for ia < len(a) && ib < len(b) {
		da := isASCIIDigit(a[ia])
		db := isASCIIDigit(b[ib])
		if da != db {
			return da
		}
		if da {
			ja := ia
			for ja < len(a) && isASCIIDigit(a[ja]) {
				ja++
			}
			jb := ib
			for jb < len(b) && isASCIIDigit(b[jb]) {
				jb++
			}
			cmp := compareDigitSlices(a[ia:ja], b[ib:jb])
			if cmp != 0 {
				return cmp < 0
			}
			ia, ib = ja, jb
			continue
		}
		ja := ia
		for ja < len(a) && !isASCIIDigit(a[ja]) {
			ja++
		}
		jb := ib
		for jb < len(b) && !isASCIIDigit(b[jb]) {
			jb++
		}
		sa := strings.ToLower(a[ia:ja])
		sb := strings.ToLower(b[ib:jb])
		if sa != sb {
			return sa < sb
		}
		if a[ia:ja] != b[ib:jb] {
			return a[ia:ja] < b[ib:jb]
		}
		ia, ib = ja, jb
	}
	if ia == len(a) && ib == len(b) {
		return a < b
	}
	return ia == len(a)
}

func isASCIIDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

func compareDigitSlices(a, b string) int {
	ta := strings.TrimLeft(a, "0")
	tb := strings.TrimLeft(b, "0")
	if len(ta) != len(tb) {
		if len(ta) < len(tb) {
			return -1
		}
		return 1
	}
	if ta != tb {
		if ta < tb {
			return -1
		}
		return 1
	}
	if len(a) != len(b) {
		if len(a) < len(b) {
			return -1
		}
		return 1
	}
	return 0
}
