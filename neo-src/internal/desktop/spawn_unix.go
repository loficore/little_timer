//go:build !windows

// 非 Windows 平台的子进程属性与信号：
//
//   - Setpgid —— 窗口进程自成进程组。核心从终端收到的 Ctrl-C 不会连带
//     打到窗口上；核心要结束窗口也只给窗口发信号。
//   - Pdeathsig —— 核心进程死亡（含被 SIGKILL）时窗口进程跟着退出，
//     不留下指向死掉服务器的孤儿窗口。该字段是 Linux（与 FreeBSD）
//     特有，单独放在 pdeathsig_*.go，其它 unix 平台仍能编译。

package desktop

import (
	"os"
	"os/exec"
	"syscall"
)

// configureWindowProcess 设置窗口子进程的平台属性。
func configureWindowProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	applyParentDeathSignal(cmd)
}

// terminateProcess 请求窗口进程关闭：SIGTERM，窗口进程自己安全关窗
// （它的信号处理器见 internal/webview 的 signals_unix.go）。
func terminateProcess(p *os.Process) error {
	return p.Signal(syscall.SIGTERM)
}

// uiBinaryNames 是窗口二进制的候选文件名（按查找顺序）。
func uiBinaryNames() []string { return []string{"little-timer-ui"} }
