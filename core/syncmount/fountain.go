package syncmount

import (
	"encoding/binary"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

const (
	// FountainMagic 标识 RPSF2 系统性优先 LT 喷泉码二维码帧前缀。
	FountainMagic = "RPSF2"
	// FountainBlockSize 为单个喷泉码源块的原始字节上限（Base45 编码后约 450 字符，配合 Medium 15% 容错更易扫）。
	FountainBlockSize = 300
	// MaxFountainBlocks 为编解码两端统一强制校验的最大源块数量上限（防止内存滥用与解码越界）。
	MaxFountainBlocks = 128
	// MaxFountainPending 为喷泉码解码器待消元液滴队列上限（高于合法最大帧数 192 并与 Android 端 256 对齐）。
	MaxFountainPending    = 256
	maxFountainTotalBytes = int64(MaxBundleBytes) + 4 + int64(MaxFountainBlocks)
)

// FountainFrame 表示单帧解析后的 RPSF2 喷泉码液滴。
type FountainFrame struct {
	SID8 string
	K    int
	Seed uint32
	Data []byte
}

func fountainPRNGInit(k, seed uint32) uint32 {
	h := seed ^ (k * 0x9E3779B9) ^ 0x51F2A6B3
	h ^= h >> 16
	h *= 0x85EBCA6B
	h ^= h >> 13
	h *= 0xC2B2AE35
	h ^= h >> 16
	if h == 0 {
		h = 0x6D2B79F5
	}
	return h
}

func fountainPRNGNext(state *uint32) uint32 {
	x := *state
	x ^= x << 13
	x ^= x >> 17
	x ^= x << 5
	*state = x
	return x
}

func fountainPRNGBound(state *uint32, n uint32) uint32 {
	if n <= 1 {
		return 0
	}
	return fountainPRNGNext(state) % n
}

// FountainBlockIndices 根据 (k, seed) 确定性生成该液滴异或包含的源块索引列表（升序且无重复）。
// 前 k 帧（seed < k）为系统块直接对应源块 [seed]，零漏帧时恰好 k 帧即解完；
// seed >= k 为确定性 LT 冗余液滴，与 Android Kotlin 端实现位级一致。
func FountainBlockIndices(k int, seed uint32) []int {
	if k <= 1 {
		return []int{0}
	}
	if seed < uint32(k) {
		return []int{int(seed)}
	}
	if k == 2 {
		return []int{0, 1}
	}

	st := fountainPRNGInit(uint32(k), seed)
	r := fountainPRNGBound(&st, 100)
	var deg int
	switch {
	case r < 50:
		deg = 2
	case r < 80:
		deg = 3
	case r < 93:
		deg = 4
	default:
		deg = k / 2
		if deg < 2 {
			deg = 2
		}
	}
	if deg > k {
		deg = k
	}

	pool := make([]int, k)
	for i := 0; i < k; i++ {
		pool[i] = i
	}
	indices := make([]int, deg)
	for i := 0; i < deg; i++ {
		j := i + int(fountainPRNGBound(&st, uint32(k-i)))
		pool[i], pool[j] = pool[j], pool[i]
		indices[i] = pool[i]
	}
	sort.Ints(indices)
	return indices
}

// FountainRedundancyCount 返回给定源块数 K 时额外发射的确定性冗余液滴数量（约 50%，最少 2 帧）。
func FountainRedundancyCount(k int) int {
	if k <= 1 {
		return 0
	}
	extra := (k + 1) / 2
	if extra < 2 {
		extra = 2
	}
	return extra
}

// EncodeFountainFrames 将二进制同步信封编码为 RPSF2 系统性优先 LT 喷泉码帧列表。
// 帧格式：RPSF2:<sid8>:<k>:<seed>:<base45>
func EncodeFountainFrames(rawEnvelope []byte, jti string) (frames []string, sourceBlocks int, err error) {
	if len(rawEnvelope) == 0 {
		return nil, 0, newSyncErr(CodeInvalidQRFormat, "待编码同步信封为空", nil)
	}
	if len(rawEnvelope) > MaxBundleBytes {
		return nil, 0, newSyncErr(CodePayloadTooLarge, "同步数据包超过安全上限，请使用局域网单码模式", nil)
	}

	// 前置 4 字节大端原始长度，确保异或补零后解码端能精确还原原始密文长度。
	totalLen := 4 + len(rawEnvelope)
	k := (totalLen + FountainBlockSize - 1) / FountainBlockSize
	if k < 1 {
		k = 1
	}
	if k > MaxFountainBlocks {
		return nil, 0, newSyncErr(CodePayloadTooLarge, fmt.Sprintf("离线二维码所需分片数（%d）超过安全上限（%d），请减少勾选网盘数量或改用局域网单码同步", k, MaxFountainBlocks), nil)
	}
	blockSize := (totalLen + k - 1) / k
	if blockSize < 4 {
		blockSize = 4
	}

	padded := make([]byte, k*blockSize)
	binary.BigEndian.PutUint32(padded[:4], uint32(len(rawEnvelope)))
	copy(padded[4:], rawEnvelope)

	blocks := make([][]byte, k)
	for i := 0; i < k; i++ {
		blocks[i] = padded[i*blockSize : (i+1)*blockSize]
	}

	sid8 := ShortJTI(jti)
	totalFrames := k + FountainRedundancyCount(k)
	frames = make([]string, 0, totalFrames)
	xorBuf := make([]byte, blockSize)

	for seed := 0; seed < totalFrames; seed++ {
		indices := FountainBlockIndices(k, uint32(seed))
		var payload []byte
		if len(indices) == 1 {
			payload = blocks[indices[0]]
		} else {
			for i := range xorBuf {
				xorBuf[i] = 0
			}
			for _, idx := range indices {
				blk := blocks[idx]
				for b := 0; b < blockSize; b++ {
					xorBuf[b] ^= blk[b]
				}
			}
			payload = xorBuf
		}
		encoded := EncodeBase45(payload)
		frames = append(frames, fmt.Sprintf("%s:%s:%d:%d:%s", FountainMagic, sid8, k, seed, encoded))
	}
	return frames, k, nil
}

// ParseFountainFrame 解析并校验单帧 RPSF2 喷泉码字符串。
func ParseFountainFrame(text string) (FountainFrame, error) {
	// 注意：RFC 9285 Base45 字符表包含空格字符 ' '（值 36），因此仅裁剪首尾换行符，严禁 TrimSpace 破坏 Base45 载荷。
	trimmed := strings.Trim(text, "\r\n")
	parts := strings.SplitN(trimmed, ":", 5)
	if len(parts) != 5 || strings.TrimSpace(parts[0]) != FountainMagic {
		return FountainFrame{}, newSyncErr(CodeInvalidQRFormat, "未识别为 RockPan RPSF2 喷泉码帧", nil)
	}
	sid8 := strings.ToUpper(strings.TrimSpace(parts[1]))
	if len(sid8) != 8 {
		return FountainFrame{}, newSyncErr(CodeInvalidQRFormat, "喷泉码会话标识长度非法", nil)
	}
	k, err := strconv.Atoi(strings.TrimSpace(parts[2]))
	if err != nil || k < 1 || k > MaxFountainBlocks {
		return FountainFrame{}, newSyncErr(CodeInvalidQRFormat, "喷泉码源块数量越界", err)
	}
	seed64, err := strconv.ParseUint(strings.TrimSpace(parts[3]), 10, 32)
	if err != nil {
		return FountainFrame{}, newSyncErr(CodeInvalidQRFormat, "喷泉码种子编号非法", err)
	}
	data, err := DecodeBase45(parts[4])
	if err != nil || len(data) == 0 {
		return FountainFrame{}, newSyncErr(CodeInvalidQRFormat, "喷泉码 Base45 载荷损坏", err)
	}
	if int64(k)*int64(len(data)) > maxFountainTotalBytes {
		return FountainFrame{}, newSyncErr(CodePayloadTooLarge, "喷泉码载荷总长度超过安全上限", nil)
	}
	return FountainFrame{
		SID8: sid8,
		K:    k,
		Seed: uint32(seed64),
		Data: data,
	}, nil
}

type fountainDroplet struct {
	neighbors map[int]struct{}
	data      []byte
}

// FountainDecoder 实现 RPSF2 系统性优先 LT 喷泉码的增量 Peeling/XOR 求解器。
type FountainDecoder struct {
	sid8      string
	k         int
	blockSize int
	solved    map[int][]byte
	pending   []*fountainDroplet
	seenSeeds map[uint32]struct{}
}

// NewFountainDecoder 创建新的喷泉码解码器实例。
func NewFountainDecoder() *FountainDecoder {
	return &FountainDecoder{
		solved:    make(map[int][]byte),
		seenSeeds: make(map[uint32]struct{}),
	}
}

// Reset 清空解码器内部状态。
func (d *FountainDecoder) Reset() {
	d.sid8 = ""
	d.k = 0
	d.blockSize = 0
	d.solved = make(map[int][]byte)
	d.pending = nil
	d.seenSeeds = make(map[uint32]struct{})
}

// SolvedCount 返回目前已解出的源块数量。
func (d *FountainDecoder) SolvedCount() int { return len(d.solved) }

// TotalBlocks 返回当前会话总源块数 K。
func (d *FountainDecoder) TotalBlocks() int { return d.k }

// ReceivedCount 返回目前已收集的唯一液滴帧数。
func (d *FountainDecoder) ReceivedCount() int { return len(d.seenSeeds) }

// IsComplete 返回全部 K 个源块是否已解出。
func (d *FountainDecoder) IsComplete() bool { return d.k > 0 && len(d.solved) == d.k }

// AddFrame 向解码器投喂一帧液滴，若成功解出全部 K 个源块则返回还原后的原始信封字节。
func (d *FountainDecoder) AddFrame(f FountainFrame) (assembled []byte, complete bool, err error) {
	if f.K < 1 || f.K > MaxFountainBlocks || len(f.SID8) != 8 || len(f.Data) == 0 {
		return nil, false, newSyncErr(CodeInvalidQRFormat, "喷泉码帧参数非法", nil)
	}
	if int64(f.K)*int64(len(f.Data)) > maxFountainTotalBytes {
		return nil, false, newSyncErr(CodePayloadTooLarge, "喷泉码载荷总长度超过安全上限", nil)
	}
	if d.sid8 == "" {
		d.sid8 = f.SID8
		d.k = f.K
		d.blockSize = len(f.Data)
	} else {
		if d.sid8 != f.SID8 || d.k != f.K {
			return nil, false, newSyncErr(CodeInvalidQRFormat, "检测到混合或不一致的同步分片，请重新扫码", nil)
		}
		if len(f.Data) != d.blockSize {
			return nil, false, newSyncErr(CodeInvalidQRFormat, "喷泉码分片长度不一致，请重新扫码", nil)
		}
	}
	if _, dup := d.seenSeeds[f.Seed]; dup {
		if d.IsComplete() {
			raw, aErr := d.assemble()
			return raw, aErr == nil, aErr
		}
		return nil, false, nil
	}
	d.seenSeeds[f.Seed] = struct{}{}

	buf := append([]byte(nil), f.Data...)
	neighbors := make(map[int]struct{})
	for _, idx := range FountainBlockIndices(f.K, f.Seed) {
		if solvedBlk, ok := d.solved[idx]; ok {
			xorBytesInPlace(buf, solvedBlk)
		} else {
			neighbors[idx] = struct{}{}
		}
	}

	type solvedPair struct {
		idx  int
		data []byte
	}
	var queue []solvedPair

	switch len(neighbors) {
	case 0:
		// 冗余信息，已完全被已知块线性表示。
	case 1:
		for onlyIdx := range neighbors {
			queue = append(queue, solvedPair{idx: onlyIdx, data: buf})
		}
	default:
		if len(d.pending) >= MaxFountainPending {
			delete(d.seenSeeds, f.Seed)
			return nil, false, newSyncErr(CodePayloadTooLarge, "喷泉码待消元队列已达安全上限，请重新扫码", nil)
		}
		d.pending = append(d.pending, &fountainDroplet{
			neighbors: neighbors,
			data:      buf,
		})
	}

	// Peeling 级联消元：每次新解出一个源块，立即从所有待消元液滴中异或剥离。
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if _, exists := d.solved[cur.idx]; exists {
			continue
		}
		d.solved[cur.idx] = cur.data

		kept := d.pending[:0]
		for _, p := range d.pending {
			if _, has := p.neighbors[cur.idx]; has {
				xorBytesInPlace(p.data, cur.data)
				delete(p.neighbors, cur.idx)
			}
			switch len(p.neighbors) {
			case 0:
				continue
			case 1:
				for onlyIdx := range p.neighbors {
					queue = append(queue, solvedPair{idx: onlyIdx, data: p.data})
				}
			default:
				kept = append(kept, p)
			}
		}
		d.pending = kept
	}

	if d.IsComplete() {
		raw, aErr := d.assemble()
		if aErr != nil {
			return nil, false, aErr
		}
		return raw, true, nil
	}
	return nil, false, nil
}

func (d *FountainDecoder) assemble() ([]byte, error) {
	if !d.IsComplete() {
		return nil, newSyncErr(CodeInvalidQRFormat, fmt.Sprintf("喷泉码尚未解完（已解出 %d/%d 块），请继续扫描", len(d.solved), d.k), nil)
	}
	totalBytes := d.k * d.blockSize
	if totalBytes < 4 {
		return nil, newSyncErr(CodeInvalidQRFormat, "喷泉码重组数据过短", nil)
	}
	buf := make([]byte, 0, totalBytes)
	for i := 0; i < d.k; i++ {
		buf = append(buf, d.solved[i]...)
	}
	origLen := int(binary.BigEndian.Uint32(buf[:4]))
	if origLen <= 0 || origLen > len(buf)-4 || origLen > MaxBundleBytes {
		return nil, newSyncErr(CodeInvalidQRFormat, "喷泉码原始长度头损坏", nil)
	}
	out := make([]byte, origLen)
	copy(out, buf[4:4+origLen])
	return out, nil
}

func xorBytesInPlace(dst, src []byte) {
	for i := range dst {
		dst[i] ^= src[i]
	}
}

// ReassembleFountainFrames 将收集到的 RPSF2 喷泉码帧列表求解还原为原始二进制信封。
func ReassembleFountainFrames(rawFrames []string) ([]byte, error) {
	if len(rawFrames) == 0 {
		return nil, newSyncErr(CodeInvalidQRFormat, "缺少同步二维码分片", nil)
	}
	dec := NewFountainDecoder()
	for _, rf := range rawFrames {
		frame, err := ParseFountainFrame(rf)
		if err != nil {
			return nil, err
		}
		assembled, done, err := dec.AddFrame(frame)
		if err != nil {
			return nil, err
		}
		if done {
			return assembled, nil
		}
	}
	return nil, newSyncErr(CodeInvalidQRFormat, fmt.Sprintf("动态码尚未收齐（已解出 %d/%d 块），请继续扫描", dec.SolvedCount(), dec.TotalBlocks()), nil)
}
