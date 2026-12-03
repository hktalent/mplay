//go:build !windows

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

// scheduleUnix 覆盖完二进制后，写一个「等旧进程退出 → 起新进程」的脚本。
// 新进程直接用桌面启动器（launch-mplay / start-mplay.sh），这样 urlbox 窗口
// 会一起回来；找不到启动器就退回直接 exec 自己。
func (m *Manager) scheduleUnix(exe string) error {
	dir := filepath.Dir(exe)
	launcher := ""
	for _, name := range []string{"launch-mplay", "start-mplay.sh"} {
		p := filepath.Join(dir, name)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			launcher = p
			break
		}
	}
	if launcher == "" {
		launcher = exe
	}

	// 关掉旧窗口：urlbox 是当前进程的子进程，先收掉，避免更新后新旧两个窗口并存。
	_ = exec.Command("pkill", "-P", strconv.Itoa(os.Getpid())).Run()

	script := filepath.Join(m.CacheDir, "update", fmt.Sprintf("relaunch-%d.sh", time.Now().UnixNano()))
	if err := os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("#!/bin/sh\n")
	b.WriteString("# 由 mplay 自更新生成：等旧进程退出后启动新版本\n")
	b.WriteString("while kill -0 " + strconv.Itoa(os.Getpid()) + " 2>/dev/null; do sleep 0.2; done\n")
	b.WriteString("cd " + shellQuote(dir) + " || true\n")
	b.WriteString("exec " + shellQuote(launcher))
	for _, a := range os.Args[1:] {
		b.WriteString(" " + shellQuote(a))
	}
	b.WriteString("\n")
	if err := os.WriteFile(script, []byte(b.String()), 0o755); err != nil {
		return err
	}

	cmd := exec.Command("/bin/sh", script)
	cmd.Dir = dir
	cmd.Env = os.Environ()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stdout = nil
	cmd.Stderr = nil
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("安排重启失败: %w", err)
	}
	return nil
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// scheduleWindows 只存在于 Windows 构建；这里给出同名桩，保证 runtime 分支在
// 其它平台上也能编译（实际永远不会走到）。
func (m *Manager) scheduleWindows(exe, newBin string, relaunch bool) error {
	return fmt.Errorf("Windows 自更新分支不适用于 %s", "unix")
}
