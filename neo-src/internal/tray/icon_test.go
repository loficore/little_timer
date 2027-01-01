package tray

import (
	"bytes"
	"image/png"
	"testing"
)

func TestIconPixmaps(t *testing.T) {
	pixmaps := iconPixmaps()
	if len(pixmaps) == 0 {
		t.Fatal("iconPixmaps returned no frames")
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(iconPNG))
	if err != nil {
		t.Fatalf("decode embedded PNG config: %v", err)
	}
	p := pixmaps[0]
	if p.Width != int32(cfg.Width) || p.Height != int32(cfg.Height) {
		t.Fatalf("pixmap size = %dx%d, want %dx%d from PNG", p.Width, p.Height, cfg.Width, cfg.Height)
	}
	want := int(p.Width) * int(p.Height) * 4
	if len(p.Pixels) != want {
		t.Fatalf("Pixels length = %d, want %d (w*h*4)", len(p.Pixels), want)
	}
	nonZero := false
	for _, b := range p.Pixels {
		if b != 0 {
			nonZero = true
			break
		}
	}
	if !nonZero {
		t.Fatal("Pixels is all zeros")
	}
}
