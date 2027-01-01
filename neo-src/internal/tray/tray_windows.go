//go:build windows

package tray

import "errors"

// newTray：Windows 托盘后端尚未落地，先用明确的错误让调用方走「无托盘照常
// 常驻」的降级路径。
func newTray() (Tray, error) {
	return nil, errors.New("tray: Windows tray backend unavailable")
}
