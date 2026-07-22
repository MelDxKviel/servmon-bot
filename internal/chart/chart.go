// Package chart renders lightweight PNG trend charts without GUI dependencies.
package chart

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"

	"servmon-bot/internal/history"
)

const (
	width  = 1000
	height = 500
)

// Render creates a dark-theme sparkline. Percent metrics use a fixed 0..100
// range; other metrics use their observed range.
func Render(points []history.Point, percent bool) ([]byte, error) {
	if len(points) < 2 {
		return nil, fmt.Errorf("at least two history points are required")
	}
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(img, img.Bounds(), &image.Uniform{C: color.RGBA{R: 15, G: 23, B: 42, A: 255}}, image.Point{}, draw.Src)

	left, right, top, bottom := 52, width-28, 24, height-42
	grid := color.RGBA{R: 51, G: 65, B: 85, A: 255}
	for i := 0; i <= 4; i++ {
		y := top + (bottom-top)*i/4
		line(img, left, y, right, y, grid)
	}
	for i := 0; i <= 6; i++ {
		x := left + (right-left)*i/6
		line(img, x, top, x, bottom, grid)
	}

	minV, maxV := points[0].Value, points[0].Value
	for _, p := range points[1:] {
		minV = math.Min(minV, p.Value)
		maxV = math.Max(maxV, p.Value)
	}
	if percent {
		minV, maxV = 0, 100
	} else if maxV-minV < 0.001 {
		padding := math.Max(1, math.Abs(maxV)*0.1)
		minV -= padding
		maxV += padding
	} else {
		padding := (maxV - minV) * 0.08
		minV -= padding
		maxV += padding
	}

	start, end := points[0].At, points[len(points)-1].At
	span := end.Sub(start).Seconds()
	if span <= 0 {
		span = float64(len(points) - 1)
	}
	coords := make([]image.Point, len(points))
	for i, p := range points {
		xRatio := p.At.Sub(start).Seconds() / span
		if end.Equal(start) {
			xRatio = float64(i) / float64(len(points)-1)
		}
		yRatio := (p.Value - minV) / (maxV - minV)
		coords[i] = image.Pt(
			left+int(xRatio*float64(right-left)),
			bottom-int(yRatio*float64(bottom-top)),
		)
	}

	fill := color.RGBA{R: 14, G: 165, B: 233, A: 45}
	for i := 1; i < len(coords); i++ {
		fillSegment(img, coords[i-1], coords[i], bottom, fill)
	}
	cyan := color.RGBA{R: 56, G: 189, B: 248, A: 255}
	for i := 1; i < len(coords); i++ {
		thickLine(img, coords[i-1], coords[i], cyan, 3)
	}
	for _, p := range []image.Point{coords[0], coords[len(coords)-1]} {
		circle(img, p.X, p.Y, 5, color.RGBA{R: 224, G: 242, B: 254, A: 255})
	}

	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func line(img *image.RGBA, x0, y0, x1, y1 int, c color.RGBA) {
	dx, sx := abs(x1-x0), -1
	if x0 < x1 {
		sx = 1
	}
	dy, sy := -abs(y1-y0), -1
	if y0 < y1 {
		sy = 1
	}
	err := dx + dy
	for {
		if image.Pt(x0, y0).In(img.Bounds()) {
			img.SetRGBA(x0, y0, c)
		}
		if x0 == x1 && y0 == y1 {
			break
		}
		e2 := 2 * err
		if e2 >= dy {
			err += dy
			x0 += sx
		}
		if e2 <= dx {
			err += dx
			y0 += sy
		}
	}
}

func thickLine(img *image.RGBA, a, b image.Point, c color.RGBA, radius int) {
	for dx := -radius / 2; dx <= radius/2; dx++ {
		for dy := -radius / 2; dy <= radius/2; dy++ {
			line(img, a.X+dx, a.Y+dy, b.X+dx, b.Y+dy, c)
		}
	}
}

func fillSegment(img *image.RGBA, a, b image.Point, bottom int, c color.RGBA) {
	if a.X > b.X {
		a, b = b, a
	}
	span := b.X - a.X
	if span == 0 {
		span = 1
	}
	for x := a.X; x <= b.X; x++ {
		y := a.Y + (b.Y-a.Y)*(x-a.X)/span
		for yy := y; yy <= bottom; yy++ {
			blend(img, x, yy, c)
		}
	}
}

func blend(img *image.RGBA, x, y int, c color.RGBA) {
	if !image.Pt(x, y).In(img.Bounds()) {
		return
	}
	old := img.RGBAAt(x, y)
	a := uint16(c.A)
	inv := uint16(255 - c.A)
	img.SetRGBA(x, y, color.RGBA{
		R: uint8((uint16(c.R)*a + uint16(old.R)*inv) / 255),
		G: uint8((uint16(c.G)*a + uint16(old.G)*inv) / 255),
		B: uint8((uint16(c.B)*a + uint16(old.B)*inv) / 255), A: 255,
	})
}

func circle(img *image.RGBA, cx, cy, r int, c color.RGBA) {
	for y := -r; y <= r; y++ {
		for x := -r; x <= r; x++ {
			if x*x+y*y <= r*r && image.Pt(cx+x, cy+y).In(img.Bounds()) {
				img.SetRGBA(cx+x, cy+y, c)
			}
		}
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
