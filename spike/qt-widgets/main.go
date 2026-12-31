package main

import (
	"fmt"
	"os"

	qt "github.com/mappu/miqt/qt6"
)

func main() {
	qt.NewQApplication(os.Args)

	win := qt.NewQWidget2()
	defer win.Delete()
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
	qt.QApplication_Exec()
}
