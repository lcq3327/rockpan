//go:build windows

package main

import "testing"

func TestRunSelfBench(t *testing.T) {
	m, err := runSelfBench()
	if err != nil {
		t.Fatalf("runSelfBench 失败: %v", err)
	}
	if !m.LockConflictRejected {
		t.Fatalf("期望未持锁并发 PUT 返回 423 Locked")
	}
	if m.LargeFileTailBytes != 1024*1024 {
		t.Fatalf("期望读取 5GiB 末尾 1MiB，实际 %d 字节", m.LargeFileTailBytes)
	}
	if m.Propfind10kBytes < 1000000 {
		t.Fatalf("10000 条 PROPFIND XML 长度异常: %d", m.Propfind10kBytes)
	}
}
