//go:build linux

package desktop

import (
	"os/exec"
	"syscall"
)

// applyParentDeathSignal 让核心进程死亡（包括被 SIGKILL）时内核给窗口进程
// 发 SIGTERM —— 不留下指向死掉服务器的孤儿窗口。
//
// Pdeathsig 的触发条件是「创建子进程的那个线程」死亡；Go 运行时的 M 线程
// 在进程存活期间不会退出，所以只要核心活着就不会误触发。
func applyParentDeathSignal(cmd *exec.Cmd) {
	cmd.SysProcAttr.Pdeathsig = syscall.SIGTERM
}
