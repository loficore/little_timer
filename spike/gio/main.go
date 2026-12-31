package main

import (
	"fmt"
	"log"
	"os"

	"gioui.org/app"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// The Gio counterpart of spike/qt-widgets: the same minimal window
// (big "00:00" counter, one start button, three labels) so the PSS
// numbers of the two toolkits are comparable.
func main() {
	go func() {
		w := new(app.Window)
		w.Option(app.Title("Little Timer"), app.Size(unit.Dp(800), unit.Dp(600)))
		if err := run(w); err != nil {
			log.Fatal(err)
		}
		os.Exit(0)
	}()
	app.Main()
}

func run(w *app.Window) error {
	var ops op.Ops
	th := material.NewTheme()
	var start widget.Clickable
	seconds := 0

	for {
		switch e := w.Event().(type) {
		case app.DestroyEvent:
			return e.Err
		case app.FrameEvent:
			gtx := app.NewContext(&ops, e)

			for start.Clicked(gtx) {
				seconds++
			}

			label := func(txt string) layout.Widget {
				return func(gtx layout.Context) layout.Dimensions {
					return material.Label(th, unit.Sp(20), txt).Layout(gtx)
				}
			}
			status := "点击「开始」启动计时器"
			if seconds > 0 {
				status = "计时中…"
			}

			layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return material.H1(th, fmt.Sprintf("%02d:%02d", seconds/60, seconds%60)).Layout(gtx)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return material.Button(th, &start, "开始").Layout(gtx)
				}),
				layout.Rigid(label(status)),
				layout.Rigid(label("最小 Gio spike（gioui.org）")),
				layout.Rigid(label("Linux 桌面内存实测占位页面")),
			)

			e.Frame(gtx.Ops)
		}
	}
}
