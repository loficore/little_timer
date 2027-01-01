//go:build windows

// Windows 平台的子进程属性与结束方式：
//
//   - HideWindow —— 窗口二进制与核心是同一个 cmd/server 编出来的控制台
//     程序；不让 Windows 给它分配控制台窗口（否则会闪一个黑框）。真正的
//     UI 是窗口进程里的 WebView2 自己建的。
//   - CREATE_NEW_PROCESS_GROUP —— 窗口进程自成进程组，不从核心继承
//     控制台 Ctrl-C。

package desktop

import (
	"os"
	"os/exec"
	"syscall"
)

// configureWindowProcess 设置窗口子进程的平台属性。
func configureWindowProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP,
	}
}

// terminateProcess 结束窗口进程：Windows 上没有可用的 SIGTERM，直接 Kill。
func terminateProcess(p *os.Process) error {
	return p.Kill()
}

// uiBinaryNames 是窗口二进制的候选文件名（按查找顺序）：打包产物是
// LittleTimerUI.exe（与 LittleTimer.exe 并列）；小写名留给手工摆放。
func uiBinaryNames() []string {
	return []string{"LittleTimerUI.exe", "little-timer-ui.exe"}
}
