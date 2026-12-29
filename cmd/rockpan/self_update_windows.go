//go:build windows

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/lcq3327/rockpan/core/api"
)

const (
	winCreateNoWindow          = 0x08000000
	winCreateNewProcessGroup   = 0x00000200
	winDetachedProcess         = 0x00000008
)

func desktopSelfUpdateSupported() bool {
	return true
}

func checkCurrentExeDirWritable() error {
	exePath, err := os.Executable()
	if err != nil {
		return err
	}
	return checkDirWritable(filepath.Dir(exePath))
}

func applyDesktopSelfUpdate(dataDir, defaultDataDir string, req api.SelfUpdateApplyRequest) error {
	exePath, err := os.Executable()
	if err != nil {
		return err
	}
	if req.StagedExePath == "" {
		return errors.New("缺少待应用的新版本可执行文件")
	}
	scriptDir := filepath.Join(dataDir, "staging", "updates")
	if err := os.MkdirAll(scriptDir, 0o700); err != nil {
		return err
	}
	scriptPath := filepath.Join(scriptDir, "apply-update.ps1")
	scriptBody := buildWindowsSelfUpdateScript(windowsSelfUpdateSpec{
		ParentPID:      os.Getpid(),
		TargetExe:      exePath,
		StagedExe:      req.StagedExePath,
		ExpectedSHA256: req.ExpectedExeSHA256,
		BundleDir:      req.BundleDir,
		StagedDir:      req.StagedDir,
		RelaunchArgs:   buildSelfUpdateRelaunchArgs(dataDir, defaultDataDir),
	})
	// 写入 UTF-8 BOM 以兼容 Windows PowerShell 5.1 解析含中文用户名路径。
	payload := append([]byte{0xEF, 0xBB, 0xBF}, []byte(scriptBody)...)
	if err := os.WriteFile(scriptPath, payload, 0o600); err != nil {
		return err
	}

	cmd := exec.Command(
		"powershell.exe",
		"-NoProfile",
		"-NonInteractive",
		"-WindowStyle", "Hidden",
		"-ExecutionPolicy", "Bypass",
		"-File", scriptPath,
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: winCreateNoWindow | winCreateNewProcessGroup | winDetachedProcess,
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	time.AfterFunc(250*time.Millisecond, requestDesktopQuit)
	return nil
}
