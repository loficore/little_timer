//go:build !linux && !windows

package tray

import "errors"

// newTray：其它平台（macOS 等）本轮不做托盘。
func newTray() (Tray, error) {
	return nil, errors.New("tray: not supported on this platform")
}
