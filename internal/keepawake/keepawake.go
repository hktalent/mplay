// Package keepawake 让 macOS 在 mplay 运行期间不进入屏幕保护、不休眠。
//
// 锁屏本身不会杀死后台进程（Aqua 登录会话还在），真正会让服务断掉的是
// 系统睡眠：合盖/空闲睡眠时进程被挂起，端口不再应答，公网反向代理就会 502。
// 所以这里用系统自带的 caffeinate 持有电源断言：
//
//	-d 屏幕不休眠（顺带不让屏保启动，屏保一起就锁屏）
//	-i 系统空闲不休眠
//	-m 磁盘不休眠
//	-s 接电源时不进入系统睡眠
//	-u 声明用户正在操作，屏保/锁屏的闲置计时器不会触发
//
// 其他平台（Linux/Windows/Android）没有对应语义，Set 返回 ErrUnsupported，
// 调用方按「不支持」处理即可，不影响主流程。
package keepawake

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"sync"
)

// ErrUnsupported 表示当前平台无法阻止锁屏/休眠。
var ErrUnsupported = errors.New("当前平台不支持防锁屏/休眠")

var caffeinateArgs = []string{"-d", "-i", "-m", "-s", "-u"}

// Keeper 负责按需拉起/停止 caffeinate。零值不可用，必须用 New。
type Keeper struct {
	mu      sync.Mutex
	cancel  context.CancelFunc
	gen     int
	active  bool
	lastErr string
}

// New 返回一个未激活的 Keeper。
func New() *Keeper { return &Keeper{} }

// Supported 报告当前平台是否支持防锁屏/休眠。
func Supported() bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	_, err := exec.LookPath("caffeinate")
	return err == nil
}

// Set 打开或关闭防锁屏/休眠。重复调用同一状态是幂等的。
func (k *Keeper) Set(on bool) error {
	if !Supported() {
		return ErrUnsupported
	}

	k.mu.Lock()
	defer k.mu.Unlock()

	if on {
		if k.active {
			return nil
		}
		path, err := exec.LookPath("caffeinate")
		if err != nil {
			k.lastErr = err.Error()
			return err
		}
		ctx, cancel := context.WithCancel(context.Background())
		// -w <本进程 pid>：mplay 被 kill -9 或崩溃时 caffeinate 自己退出，
		// 不会留下孤儿进程把整台机器永远撑着不睡。
		args := append(append([]string{}, caffeinateArgs...), "-w", strconv.Itoa(os.Getpid()))
		cmd := exec.CommandContext(ctx, path, args...)
		if err := cmd.Start(); err != nil {
			cancel()
			k.lastErr = err.Error()
			return fmt.Errorf("启动 caffeinate 失败: %w", err)
		}
		k.gen++
		gen := k.gen
		k.cancel = cancel
		k.active = true
		k.lastErr = ""
		go k.wait(gen, cmd)
		log.Printf("[mplay] 已开启防锁屏/休眠（caffeinate -dimsu, pid %d）", cmd.Process.Pid)
		return nil
	}

	if !k.active {
		return nil
	}
	// gen 自增后 wait 会把这次退出认成「主动关闭」，不再报失效。
	k.gen++
	if k.cancel != nil {
		k.cancel()
	}
	k.cancel = nil
	k.active = false
	log.Printf("[mplay] 已关闭防锁屏/休眠")
	return nil
}

// wait 等 caffeinate 退出；只有「仍是当前那一个」的异常退出才记错误，
// 主动关闭或被新实例替换时静默。
func (k *Keeper) wait(gen int, cmd *exec.Cmd) {
	err := cmd.Wait()

	k.mu.Lock()
	current := k.gen == gen
	if current {
		k.active = false
		k.cancel = nil
		if err != nil {
			k.lastErr = err.Error()
		} else {
			k.lastErr = "caffeinate 自行退出"
		}
	}
	k.mu.Unlock()

	if !current {
		return
	}
	if err != nil {
		log.Printf("[mplay] caffeinate 退出（防休眠失效）: %v", err)
		return
	}
	log.Printf("[mplay] caffeinate 已退出，防休眠失效")
}

// Close 停止断言，进程退出前调用。
func (k *Keeper) Close() { _ = k.Set(false) }

// State 返回是否真的持有断言，以及最近一次错误（正常时为空）。
func (k *Keeper) State() (bool, string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.active, k.lastErr
}
