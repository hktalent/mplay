//go:build windows

package update

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// scheduleWindows：Windows 上运行中的 exe 不能被覆盖，写成 .cmd 让它在
// 本进程退出后再 copy → 启动。启动参数沿用原来的。
func (m *Manager) scheduleWindows(exe, newBin string, relaunch bool) error {
	script := filepath.Join(m.CacheDir, "update", fmt.Sprintf("relaunch-%d.cmd", time.Now().UnixNano()))
	if err := os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("@echo off\r\n")
	b.WriteString("setlocal\r\n")
	b.WriteString(":wait\r\n")
	b.WriteString("timeout /t 1 /nobreak >nul\r\n")
	b.WriteString("tasklist /FI \"PID eq " + strconv.Itoa(os.Getpid()) + "\" 2>nul | find \"" + strconv.Itoa(os.Getpid()) + "\" >nul && goto wait\r\n")
	b.WriteString("copy /Y \"" + newBin + "\" \"" + exe + "\"\r\n")
	if relaunch {
		b.WriteString("start \"\" \"" + exe + "\"")
		for _, a := range os.Args[1:] {
			b.WriteString(" \"" + strings.ReplaceAll(a, "\"", "\"\"") + "\"")
		}
		b.WriteString("\r\n")
	}
	b.WriteString("del \"%~f0\"\r\n")
	if err := os.WriteFile(script, []byte(b.String()), 0o644); err != nil {
		return err
	}
	cmd := exec.Command("cmd.exe", "/c", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000008} // DETACHED_PROCESS
	cmd.Dir = filepath.Dir(exe)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("安排重启失败: %w", err)
	}
	return nil
}

// scheduleUnix 是 Unix 构建里的实现，这里给桩只为让 runtime 分支能编译。
func (m *Manager) scheduleUnix(exe string) error {
	return fmt.Errorf("Unix 自更新分支不适用于 Windows")
}
