package main

import (
	"context"
	"testing"
	"time"
)

func TestHeadlessCoreSmokeAndReload(t *testing.T) {
	dataDir := t.TempDir()
	cfg := HeadlessConfig{
		DataDir:      dataDir,
		GWAddr:       "127.0.0.1:0",
		APIAddr:      "127.0.0.1:0",
		CleanupStale: true,
		SmokeTest:    true,
	}

	// 首次初始化 Vault / Store 并完成 WebDAV + API 冒烟自检。
	if err := runHeadless(context.Background(), cfg); err != nil {
		t.Fatalf("首次 runHeadless SmokeTest 失败: %v", err)
	}

	// 二次重启验证已有持久化 Vault 元数据可正常自动解封。
	if err := runHeadless(context.Background(), cfg); err != nil {
		t.Fatalf("二次重启 runHeadless 解锁失败: %v", err)
	}
}

func TestHeadlessCoreRejectsNonLoopbackByDefault(t *testing.T) {
	cfg := HeadlessConfig{
		DataDir:   t.TempDir(),
		GWAddr:    "192.168.1.100:8730",
		APIAddr:   "127.0.0.1:0",
		AllowLAN:  false,
		SmokeTest: true,
	}
	if err := runHeadless(context.Background(), cfg); err == nil {
		t.Fatalf("未开启 AllowLAN 时绑定非回环地址必须被拒绝（D-013）")
	}

	// 开启 AllowLAN 但口令不足 12 位同样必须拒绝启动。
	cfg.AllowLAN = true
	cfg.BasicAuthKey = "short"
	if err := runHeadless(context.Background(), cfg); err == nil {
		t.Fatalf("AllowLAN 搭配弱口令必须被拒绝（D-013）")
	}
}

func TestHeadlessCoreGracefulSignalExit(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)

	go func() {
		errCh <- runHeadless(ctx, HeadlessConfig{
			DataDir:      t.TempDir(),
			GWAddr:       "127.0.0.1:0",
			APIAddr:      "127.0.0.1:0",
			CleanupStale: false,
			SmokeTest:    false,
		})
	}()

	time.Sleep(250 * time.Millisecond)
	cancel()

	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("模拟信号取消后应优雅退出无报错，实际: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("等待无头守护进程优雅停机超时")
	}
}
