// Package xfer 实现并发连接预算受控的分片断点续传队列与本地→网盘单向增量备份引擎（遵循 D-003 与 D-013）：
// 1. 数据流一律使用空闲超时（默认 30s 无字节进展才中断），严禁用短总超时掐断正常大文件传输；
// 2. 下载任务落地 `.part` 临时文件并支持暂停/进程重启后按已有字节偏移发起 Range 断点续传；
// 3. 单向备份仅对比大小与修改时间把新增或变更的本地文件推入上传队列，不做双向冲突合并。
package xfer

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
)

const (
	defaultWorkerPool  = 8
	defaultIdleTimeout = 30 * time.Second
	defaultChunkSize   = 8 * 1024 * 1024 // 8 MiB 兜底逻辑分片粒度（未绑定挂载点时使用）
)

var errTaskPaused = errors.New("xfer: task paused by user")

// Config 定义传输引擎参数。
type Config struct {
	Store         *store.Store
	VFS           *vfs.VFS
	MaxConcurrent int
	IdleTimeout   time.Duration
	ChunkSize     int64
}

type runningEntry struct {
	cancel      context.CancelFunc
	paused      bool
	mountPrefix string
}

// Engine 调度上传与断点下载工作协程池。
type Engine struct {
	st             *store.Store
	vfs            *vfs.VFS
	maxConc        int
	fixedMaxConc   bool
	idleTimeout    time.Duration
	chunkSize      int64
	fixedChunkSize bool

	wakeCh chan struct{}
	stopCh chan struct{}
	wg     sync.WaitGroup

	mu      sync.Mutex
	running map[string]*runningEntry
	closed  bool
}

// NewEngine 创建并初始化断点传输调度引擎。
func NewEngine(cfg Config) *Engine {
	fixedConc := cfg.MaxConcurrent > 0
	conc := cfg.MaxConcurrent
	if conc <= 0 {
		conc = defaultWorkerPool
	}
	idle := cfg.IdleTimeout
	if idle <= 0 {
		idle = defaultIdleTimeout
	}
	fixedChunk := cfg.ChunkSize > 0
	cSize := cfg.ChunkSize
	if cSize <= 0 {
		cSize = defaultChunkSize
	}
	return &Engine{
		st:             cfg.Store,
		vfs:            cfg.VFS,
		maxConc:        conc,
		fixedMaxConc:   fixedConc,
		idleTimeout:    idle,
		chunkSize:      cSize,
		fixedChunkSize: fixedChunk,
		wakeCh:         make(chan struct{}, 1),
		stopCh:         make(chan struct{}),
		running:        make(map[string]*runningEntry),
	}
}

// ResolveTaskBudget 按目标虚拟路径所属挂载点的场景配置档（§23.2）动态计算并发预算、分片粒度与重试次数。
func (e *Engine) ResolveTaskBudget(vfsPath string) (maxConn int, chunkBytes int64, maxRetries int, mountPrefix string) {
	maxConn = e.maxConc
	chunkBytes = e.chunkSize
	maxRetries = 1

	if e.vfs != nil && vfsPath != "" {
		if binding, _, err := e.vfs.Resolve(vfsPath); err == nil {
			mountPrefix = binding.Mount.VFSPath
			spec := vfs.LookupProfile(binding.Mount.Profile)
			if !e.fixedMaxConc && spec.MaxConnections > 0 {
				maxConn = spec.MaxConnections
			}
			if !e.fixedChunkSize && spec.ChunkBytes > 0 {
				chunkBytes = spec.ChunkBytes
			}
			if spec.MaxRetries > 1 {
				maxRetries = spec.MaxRetries
			}
		}
	}
	return maxConn, chunkBytes, maxRetries, mountPrefix
}

// Start 重置上次未退出的中断任务并启动后台受预算限制的工作协程组。
func (e *Engine) Start(ctx context.Context) error {
	if e.st != nil {
		_ = e.st.ResetInterruptedXferTasks(ctx)
	}
	for i := 0; i < e.maxConc; i++ {
		e.wg.Add(1)
		go e.workerLoop()
	}
	e.notifyWake()
	return nil
}

// Close 优雅停止全部工作协程。
func (e *Engine) Close() {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	e.closed = true
	close(e.stopCh)
	for _, r := range e.running {
		r.cancel()
	}
	e.mu.Unlock()
	e.wg.Wait()
}

func (e *Engine) notifyWake() {
	select {
	case e.wakeCh <- struct{}{}:
	default:
	}
}

// Enqueue 提交一条新的上传或下载任务进入队列并唤醒调度器。
func (e *Engine) Enqueue(ctx context.Context, accountID, direction, localPath, vfsPath string) (store.XferTask, error) {
	if direction != "upload" && direction != "download" {
		return store.XferTask{}, errs.WrapWithDetail(errs.ErrNotSupported, "xfer", "enqueue", "bad_direction", "传输方向必须为 upload 或 download", nil)
	}
	if localPath == "" || vfsPath == "" {
		return store.XferTask{}, errs.WrapWithDetail(errs.ErrNotSupported, "xfer", "enqueue", "empty_path", "本地路径与网盘挂载路径均不能为空", nil)
	}

	var total int64
	if direction == "upload" {
		fi, err := os.Stat(localPath)
		if err != nil {
			return store.XferTask{}, errs.WrapWithDetail(errs.ErrNotFound, "xfer", "enqueue", "local_not_found", "待上传的本地文件不存在: "+err.Error(), err)
		}
		if fi.IsDir() {
			return store.XferTask{}, errs.WrapWithDetail(errs.ErrIsDir, "xfer", "enqueue", "local_is_dir", "单文件任务不支持直接传目录，目录请使用单向备份规则", nil)
		}
		total = fi.Size()
	} else {
		metaCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		ent, err := e.vfs.Stat(metaCtx, vfsPath)
		cancel()
		if err != nil {
			return store.XferTask{}, err
		}
		if ent.IsDir {
			return store.XferTask{}, errs.Wrap(errs.ErrIsDir, "xfer", "enqueue", nil)
		}
		total = ent.Size
	}

	taskID := newXferID("xf")
	task := store.XferTask{
		ID:         taskID,
		AccountID:  accountID,
		Direction:  direction,
		LocalPath:  localPath,
		VFSPath:    vfsPath,
		TotalBytes: total,
		DoneBytes:  0,
		Status:     "queued",
	}
	if err := e.st.SaveXferTask(ctx, task); err != nil {
		return store.XferTask{}, err
	}

	if total > 0 {
		_, effChunk, _, _ := e.ResolveTaskBudget(vfsPath)
		if effChunk <= 0 {
			effChunk = e.chunkSize
		}
		var chunks []store.XferChunk
		for idx, off := 0, int64(0); off < total; idx, off = idx+1, off+effChunk {
			ln := effChunk
			if off+ln > total {
				ln = total - off
			}
			chunks = append(chunks, store.XferChunk{
				TaskID:      taskID,
				ChunkIdx:    idx,
				OffsetBytes: off,
				LengthBytes: ln,
			})
		}
		_ = e.st.SaveXferChunks(ctx, chunks)
	}

	e.notifyWake()
	return task, nil
}

// Pause 暂停正在排队或传输中的任务（保留下载 `.part` 断点文件供后续 Resume）。
func (e *Engine) Pause(ctx context.Context, taskID string) error {
	e.mu.Lock()
	if r, ok := e.running[taskID]; ok {
		r.paused = true
		r.cancel()
		e.mu.Unlock()
		return e.st.UpdateXferStatus(ctx, taskID, "paused", "")
	}
	e.mu.Unlock()
	return e.st.UpdateXferStatus(ctx, taskID, "paused", "")
}

// Resume 恢复已暂停或失败的任务继续从断点传输。
func (e *Engine) Resume(ctx context.Context, taskID string) error {
	t, err := e.st.GetXferTask(ctx, taskID)
	if err != nil {
		return err
	}
	if t.Status == "done" || t.Status == "running" {
		return nil
	}
	if err := e.st.UpdateXferStatus(ctx, taskID, "queued", ""); err != nil {
		return err
	}
	e.notifyWake()
	return nil
}

// Delete 取消并删除任务（若是未完成的下载任务则一并清理 `.part` 临时文件）。
func (e *Engine) Delete(ctx context.Context, taskID string) error {
	t, err := e.st.GetXferTask(ctx, taskID)
	if err != nil && !errors.Is(err, errs.ErrNotFound) {
		return err
	}
	e.mu.Lock()
	if r, ok := e.running[taskID]; ok {
		r.paused = true
		r.cancel()
	}
	e.mu.Unlock()

	if t.Direction == "download" && t.LocalPath != "" && t.Status != "done" {
		_ = os.Remove(t.LocalPath + ".part")
	}
	return e.st.DeleteXferTask(ctx, taskID)
}

func (e *Engine) workerLoop() {
	defer e.wg.Done()
	ticker := time.NewTicker(1200 * time.Millisecond)
	defer ticker.Stop()

	for {
		if !e.pickAndExecuteOne() {
			select {
			case <-e.stopCh:
				return
			case <-e.wakeCh:
			case <-ticker.C:
			}
		} else {
			select {
			case <-e.stopCh:
				return
			default:
			}
		}
	}
}

func (e *Engine) pickAndExecuteOne() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	tasks, err := e.st.ListXferTasks(ctx, 100)
	cancel()
	if err != nil {
		return false
	}

	var picked *store.XferTask
	var pickedMountPrefix string
	var pickedMaxRetries int
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return false
	}
	mountActive := make(map[string]int, len(e.running))
	for _, r := range e.running {
		if r.mountPrefix != "" {
			mountActive[r.mountPrefix]++
		}
	}
	for i := range tasks {
		t := &tasks[i]
		if t.Status != "queued" {
			continue
		}
		if _, busy := e.running[t.ID]; busy {
			continue
		}
		mntConc, _, retries, mntPrefix := e.ResolveTaskBudget(t.VFSPath)
		if mntPrefix != "" && mntConc > 0 && mountActive[mntPrefix] >= mntConc {
			continue
		}
		picked = t
		pickedMountPrefix = mntPrefix
		pickedMaxRetries = retries
		break
	}
	if picked == nil {
		e.mu.Unlock()
		return false
	}

	taskCtx, taskCancel := context.WithCancel(context.Background())
	entry := &runningEntry{cancel: taskCancel, mountPrefix: pickedMountPrefix}
	e.running[picked.ID] = entry
	e.mu.Unlock()

	updCtx, updCancel := context.WithTimeout(context.Background(), 5*time.Second)
	_ = e.st.UpdateXferStatus(updCtx, picked.ID, "running", "")
	updCancel()

	if pickedMaxRetries < 1 {
		pickedMaxRetries = 1
	}
	var runErr error
	for attempt := 1; attempt <= pickedMaxRetries; attempt++ {
		if picked.Direction == "download" {
			runErr = e.executeDownload(taskCtx, *picked, entry)
		} else {
			runErr = e.executeUpload(taskCtx, *picked, entry)
		}
		if runErr == nil || errors.Is(runErr, errTaskPaused) || taskCtx.Err() != nil {
			break
		}
		if attempt < pickedMaxRetries {
			select {
			case <-taskCtx.Done():
			case <-e.stopCh:
			case <-time.After(time.Duration(attempt) * 200 * time.Millisecond):
			}
		}
	}

	e.mu.Lock()
	wasPaused := entry.paused
	delete(e.running, picked.ID)
	e.mu.Unlock()
	taskCancel()

	finCtx, finCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer finCancel()

	// 若任务已被外部 Delete 删除，则忽略状态回写。
	if _, getErr := e.st.GetXferTask(finCtx, picked.ID); errors.Is(getErr, errs.ErrNotFound) {
		return true
	}

	if wasPaused || errors.Is(runErr, errTaskPaused) {
		_ = e.st.UpdateXferStatus(finCtx, picked.ID, "paused", "")
		return true
	}
	if runErr != nil {
		_ = e.st.UpdateXferStatus(finCtx, picked.ID, "failed", runErr.Error())
		return true
	}
	_ = e.st.UpdateXferStatus(finCtx, picked.ID, "done", "")
	return true
}

func (e *Engine) executeDownload(ctx context.Context, task store.XferTask, entry *runningEntry) error {
	if err := os.MkdirAll(filepath.Dir(task.LocalPath), 0o700); err != nil {
		return err
	}
	partPath := task.LocalPath + ".part"

	var resumeOff int64
	if st, err := os.Stat(partPath); err == nil && !st.IsDir() {
		resumeOff = st.Size()
	}

	metaCtx, metaCancel := context.WithTimeout(ctx, 30*time.Second)
	lk, _, err := e.vfs.ResolveLink(metaCtx, task.VFSPath, make(http.Header))
	metaCancel()
	if err != nil {
		return err
	}

	total := task.TotalBytes
	if lk.ContentLength > 0 {
		total = lk.ContentLength
	}
	if resumeOff > total && total > 0 {
		resumeOff = 0
		_ = os.Remove(partPath)
	}

	if total > 0 && resumeOff == total {
		_ = os.Remove(task.LocalPath)
		if err := os.Rename(partPath, task.LocalPath); err != nil {
			return err
		}
		e.persistProgress(task.ID, total, total)
		return nil
	}

	rc, err := lk.OpenRange(ctx, resumeOff, -1)
	if err != nil {
		return err
	}
	defer rc.Close()

	flags := os.O_CREATE | os.O_WRONLY
	if resumeOff > 0 {
		flags |= os.O_APPEND
	} else {
		flags |= os.O_TRUNC
	}
	outFile, err := os.OpenFile(partPath, flags, 0o600)
	if err != nil {
		return err
	}

	done := resumeOff
	e.persistProgress(task.ID, done, total)

	wrappedR := newIdleWatchReader(ctx, rc, e.idleTimeout, func() bool {
		e.mu.Lock()
		p := entry.paused
		e.mu.Unlock()
		return p
	})

	buf := make([]byte, 128*1024)
	lastFlush := time.Now()
	for {
		n, rErr := wrappedR.Read(buf)
		if n > 0 {
			if _, wErr := outFile.Write(buf[:n]); wErr != nil {
				_ = outFile.Close()
				return wErr
			}
			done += int64(n)
			if time.Since(lastFlush) >= 300*time.Millisecond {
				e.persistProgress(task.ID, done, total)
				lastFlush = time.Now()
			}
		}
		if rErr != nil {
			if errors.Is(rErr, io.EOF) {
				break
			}
			_ = outFile.Close()
			return rErr
		}
	}

	if err := outFile.Close(); err != nil {
		return err
	}
	_ = os.Remove(task.LocalPath)
	if err := os.Rename(partPath, task.LocalPath); err != nil {
		return err
	}
	e.persistProgress(task.ID, done, total)
	return nil
}

func (e *Engine) executeUpload(ctx context.Context, task store.XferTask, entry *runningEntry) error {
	inFile, err := os.Open(task.LocalPath)
	if err != nil {
		return err
	}
	defer inFile.Close()

	fi, err := inFile.Stat()
	if err != nil {
		return err
	}
	total := fi.Size()

	wh, err := e.vfs.OpenWrite(ctx, task.VFSPath)
	if err != nil {
		return err
	}

	wrappedR := newIdleWatchReader(ctx, inFile, e.idleTimeout, func() bool {
		e.mu.Lock()
		p := entry.paused
		e.mu.Unlock()
		return p
	})

	var done int64
	buf := make([]byte, 128*1024)
	lastFlush := time.Now()
	for {
		n, rErr := wrappedR.Read(buf)
		if n > 0 {
			if _, wErr := wh.Write(buf[:n]); wErr != nil {
				_ = wh.Close()
				return wErr
			}
			done += int64(n)
			if time.Since(lastFlush) >= 300*time.Millisecond {
				e.persistProgress(task.ID, done, total)
				lastFlush = time.Now()
			}
		}
		if rErr != nil {
			if errors.Is(rErr, io.EOF) {
				break
			}
			_ = wh.Close()
			return rErr
		}
	}

	if err := wh.Close(); err != nil {
		return err
	}
	e.persistProgress(task.ID, total, total)
	return nil
}

func (e *Engine) persistProgress(taskID string, done, total int64) {
	pCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = e.st.UpdateXferProgress(pCtx, taskID, done, total)
	if done > 0 {
		_ = e.st.MarkXferChunkDone(pCtx, taskID, done)
	}
}

// idleWatchReader 执行 D-013 数据流空闲超时保护：每次成功读取字节即续期，仅当连续 idleTimeout 无任何进展时中断。
type idleWatchReader struct {
	ctx        context.Context
	r          io.Reader
	idle       time.Duration
	isPausedFn func() bool
}

func newIdleWatchReader(ctx context.Context, r io.Reader, idle time.Duration, isPausedFn func() bool) *idleWatchReader {
	return &idleWatchReader{
		ctx:        ctx,
		r:          r,
		idle:       idle,
		isPausedFn: isPausedFn,
	}
}

func (ir *idleWatchReader) Read(p []byte) (int, error) {
	if ir.isPausedFn != nil && ir.isPausedFn() {
		return 0, errTaskPaused
	}
	select {
	case <-ir.ctx.Done():
		if ir.isPausedFn != nil && ir.isPausedFn() {
			return 0, errTaskPaused
		}
		return 0, ir.ctx.Err()
	default:
	}

	type res struct {
		n   int
		err error
	}
	ch := make(chan res, 1)
	go func() {
		n, err := ir.r.Read(p)
		ch <- res{n: n, err: err}
	}()

	timer := time.NewTimer(ir.idle)
	defer timer.Stop()

	select {
	case out := <-ch:
		if ir.isPausedFn != nil && ir.isPausedFn() && out.err != nil {
			return out.n, errTaskPaused
		}
		return out.n, out.err
	case <-ir.ctx.Done():
		if ir.isPausedFn != nil && ir.isPausedFn() {
			return 0, errTaskPaused
		}
		return 0, ir.ctx.Err()
	case <-timer.C:
		return 0, errs.WrapWithDetail(
			errs.ErrNetwork,
			"xfer",
			"stream_idle",
			"idle_timeout",
			fmt.Sprintf("传输流连续 %s 无字节读写进展，已安全中断以便续传重试", ir.idle),
			context.DeadlineExceeded,
		)
	}
}

func newXferID(prefix string) string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return prefix + "-" + hex.EncodeToString(b[:])
}
