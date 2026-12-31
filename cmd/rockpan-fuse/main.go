package main

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	configFile := flag.String("config-file", "", "0600 临时配置文件路径（读取后自动删除）")
	keepConfig := flag.Bool("keep-config", false, "调试时保留配置文件不删除")
	flag.Parse()

	cfg, err := LoadConfigFromFile(*configFile, !*keepConfig)
	if err != nil {
		fmt.Fprintf(os.Stderr, "rockpan-fuse: 配置错误: %v\n", err)
		os.Exit(2)
	}

	dav := NewDAVClient(cfg.Endpoint, cfg.AuthUser, cfg.AuthKey, cfg.APIBaseURL, cfg.APIAuthKey)
	stage, err := NewStageManager(cfg.StagingDir, cfg.WriteCacheMB, cfg.SyncThresholdMB, int(cfg.UID), dav)
	if err != nil {
		fmt.Fprintf(os.Stderr, "rockpan-fuse: 初始化暂存目录失败: %v\n", err)
		os.Exit(3)
	}

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)

	if err := runFuseMount(cfg, dav, stage, sigCh); err != nil {
		fmt.Fprintf(os.Stderr, "rockpan-fuse: 挂载退出异常: %v\n", err)
		os.Exit(1)
	}
}
