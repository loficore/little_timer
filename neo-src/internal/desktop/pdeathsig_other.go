//go:build !linux && !windows

package desktop

import "os/exec"

// applyParentDeathSignal：非 Linux 的 unix 上没有父死子亡的等价机制，
// 留空（桌面形态本轮只做 Linux / Windows）。
func applyParentDeathSignal(cmd *exec.Cmd) {}
