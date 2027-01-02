package tray

import (
	"bytes"
	_ "embed"
	"image/color"
	"image/png"
)

// iconPNG 是内嵌的托盘中图标（来自 android/app/src/main/res/mipmap-mdpi/ic_launcher.png）。
//
//go:embed assets/little-timer.png
var iconPNG []byte

// iconPixmap 对应 SNI 的 IconPixmap 结构 (iiay)。
//
// 字段必须导出：godbus 通过反射从导出字段生成 D-Bus 结构签名。
type iconPixmap struct {
	Width  int32
	Height int32
	Pixels []byte
}

// iconPixmaps 把内嵌 PNG 解码成 SNI 的 IconPixmap 数组。
//
// SNI 要求像素为 ARGB32、网络字节序：每像素 4 字节 A,R,G,B。PNG 解码失败时
// 返回 nil（内嵌资源不应失败，调用方仍能照常建托盘）。
func iconPixmaps() []iconPixmap {
	img, err := png.Decode(bytes.NewReader(iconPNG))
	if err != nil {
		return nil
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	pixels := make([]byte, 0, w*h*4)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			pixels = append(pixels, c.A, c.R, c.G, c.B)
		}
	}
	return []iconPixmap{{
		Width:  int32(w),
		Height: int32(h),
		Pixels: pixels,
	}}
}
