package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lcq3327/rockpan/core/vault"
)

func TestCSharedExportsRoundTripAndMemoryCleanup(t *testing.T) {
	vault.ClearAndroidHardwareKEK()
	t.Cleanup(func() {
		_ = invokeStopForTest()
		vault.ClearAndroidHardwareKEK()
	})

	// 1. 未启动状态下可直接查询 ROM 保活向导。
	guideRaw := invokeCallForTest(`{"op":"rom_guide","hints":{"manufacturer":"OPPO","brand":"ColorOS"}}`)
	if !strings.Contains(guideRaw, `"vendor_key":"oppo"`) {
		t.Fatalf("C 导出桥查询 OPPO 保活向导失败: %s", guideRaw)
	}

	// 2. 启动 -> ping 健康自愈探针 -> 优雅停止。
	seedB64 := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x7e}, 32))
	cfgBytes, _ := json.Marshal(map[string]any{
		"data_dir":          filepath.Join(t.TempDir(), "android-cshared"),
		"keystore_seed_b64": seedB64,
	})
	startOut := invokeStartForTest(string(cfgBytes))
	if !strings.Contains(startOut, `"ok":true`) {
		t.Fatalf("RockPanStart 返回异常: %s", startOut)
	}

	pingOut := invokeCallForTest(`{"op":"ping"}`)
	if !strings.Contains(pingOut, `"alive":true`) {
		t.Fatalf("RockPanCall(ping) 返回异常: %s", pingOut)
	}

	stopOut := invokeStopForTest()
	if !strings.Contains(stopOut, `"stopped":true`) {
		t.Fatalf("RockPanStop 返回异常: %s", stopOut)
	}
}
