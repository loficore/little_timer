//go:build linux

package tray

// newTray 在 Linux 上走会话总线的 StatusNotifierItem + dbusmenu。
func newTray() (Tray, error) {
	return newSNITray()
}
