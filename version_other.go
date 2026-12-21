//go:build !darwin

package duckpanel

import (
	"os"
	"runtime"
	"strings"
)

func osVersion() string {
	if runtime.GOOS == "linux" {
		data, _ := os.ReadFile("/proc/sys/kernel/osrelease")
		return strings.TrimSpace(string(data))
	}
	return ""
}
