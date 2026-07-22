package chart

import (
	"bytes"
	"image/png"
	"testing"
	"time"

	"servmon-bot/internal/history"
)

func TestRenderPNG(t *testing.T) {
	now := time.Now()
	b, err := Render([]history.Point{{At: now, Value: 10}, {At: now.Add(time.Minute), Value: 20}}, true)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds().Dx() != width || img.Bounds().Dy() != height {
		t.Fatalf("bounds = %v", img.Bounds())
	}
}
