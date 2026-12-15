//go:build !windows

package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "probe-mount 仅用于 Windows 宿主机挂载环境探针检测")
	os.Exit(1)
}
