package main

import (
	"fmt"
	"os"

	qt "github.com/mappu/miqt/qt6"
)

// buildUI creates the minimal Little Timer skeleton window:
// an LCD counter, a start button and three labels.
//
// It is shared by the desktop entrypoint (main.go) and the Android
// entrypoint (android_main.go), because Android needs the UI to be created
// from an exported function that the Qt for Android bootstrapper calls.
func buildUI() *qt.QWidget {
	win := qt.NewQWidget2()
	win.SetWindowTitle("Little Timer")
	win.Resize(800, 600)
	win.SetStyleSheet("QWidget { background: #f5f5f5; font-size: 20px; }")

	root := qt.NewQVBoxLayout(win)

	clock := qt.NewQLCDNumber(win)
	clock.Display("00:00")
	root.AddWidget(clock.QFrame.QWidget)

	seconds := 0
	status := qt.NewQLabel5("点击「开始」启动计时器", win)
	start := qt.NewQPushButton3("开始")
	start.OnClicked(func() {
		seconds++
		clock.Display(fmt.Sprintf("%02d:%02d", seconds/60, seconds%60))
		status.SetText("计时中…")
	})
	root.AddWidget(start.QWidget)

	root.AddWidget(status.QWidget)
	root.AddWidget(qt.NewQLabel5("最小 Qt Widgets spike（MIQT）", win).QWidget)
	root.AddWidget(qt.NewQLabel5("Linux 桌面内存实测占位页面", win).QWidget)

	win.Show()
	return win
}

// runApp boots a Qt application and enters the event loop.
func runApp() {
	qt.NewQApplication(os.Args)
	win := buildUI()
	defer win.Delete()
	qt.QApplication_Exec()
}
