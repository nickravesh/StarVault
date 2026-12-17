package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"runtime"
	"sync"
)

// Tray icons are drawn at startup rather than shipped as files: a star,
// with a dot when something needs the user (Needs your OK, Can't update)
// and pause bars when updates are paused (spec §2). macOS gets template
// images, which the menu bar tints for light and dark; Windows and Linux
// get a coloured star.

const (
	trayNormal    = "normal"
	trayAttention = "attention"
	trayPaused    = "paused"
)

var isMac = runtime.GOOS == "darwin"

var (
	iconMu    sync.Mutex
	iconCache = map[string][2][]byte{}
)

// trayIcons returns the template and coloured PNGs for a kind of icon.
func trayIcons(kind string) (template, colour []byte) {
	iconMu.Lock()
	defer iconMu.Unlock()
	if c, ok := iconCache[kind]; ok {
		return c[0], c[1]
	}
	c := [2][]byte{drawTray(kind, true, 44), drawTray(kind, false, 64)}
	iconCache[kind] = c
	return c[0], c[1]
}

func drawTray(kind string, template bool, size int) []byte {
	s := float64(size)
	star := starPolygon(s/2, s/2+s*0.03, s*0.47, s*0.2)
	dot := func(x, y float64) bool { return math.Hypot(x-s*0.8, y-s*0.2) <= s*0.17 }
	gapDot := func(x, y float64) bool { return math.Hypot(x-s*0.8, y-s*0.2) <= s*0.25 }
	bars := func(x, y float64) bool {
		return y >= s*0.58 && y <= s*0.98 && ((x >= s*0.62 && x <= s*0.73) || (x >= s*0.84 && x <= s*0.95))
	}
	gapBars := func(x, y float64) bool { return y >= s*0.52 && x >= s*0.56 }

	ink := color.NRGBA{0, 0, 0, 255}
	starInk, markInk := ink, ink
	if !template {
		starInk = color.NRGBA{0xE8, 0xA3, 0x17, 255}
		markInk = color.NRGBA{0xD9, 0x3B, 0x30, 255}
		if kind == trayPaused {
			starInk, markInk = color.NRGBA{0x9A, 0x9A, 0x9A, 255}, color.NRGBA{0x5A, 0x5A, 0x5A, 255}
		}
	}
	starAlpha := 1.0
	if kind == trayPaused {
		starAlpha = 0.45
	}

	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	const ss = 4 // supersampling per axis, for smooth edges
	for py := 0; py < size; py++ {
		for px := 0; px < size; px++ {
			var starCov, markCov float64
			for sy := 0; sy < ss; sy++ {
				for sx := 0; sx < ss; sx++ {
					x, y := float64(px)+(float64(sx)+0.5)/ss, float64(py)+(float64(sy)+0.5)/ss
					var mark, gap bool
					switch kind {
					case trayAttention:
						mark, gap = dot(x, y), gapDot(x, y)
					case trayPaused:
						mark, gap = bars(x, y), gapBars(x, y)
					}
					switch {
					case mark:
						markCov++
					case !gap && inPolygon(star, x, y):
						starCov++
					}
				}
			}
			starCov, markCov = starCov/(ss*ss)*starAlpha, markCov/(ss*ss)
			if a := starCov + markCov; a > 0 {
				c := starInk
				if markCov > starCov {
					c = markInk
				}
				c.A = uint8(math.Min(a, 1) * 255)
				img.SetNRGBA(px, py, c)
			}
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

// starPolygon is a five-pointed star centred on (cx, cy), point up.
func starPolygon(cx, cy, outer, inner float64) [][2]float64 {
	pts := make([][2]float64, 0, 10)
	for i := 0; i < 10; i++ {
		r := outer
		if i%2 == 1 {
			r = inner
		}
		a := -math.Pi/2 + float64(i)*math.Pi/5
		pts = append(pts, [2]float64{cx + r*math.Cos(a), cy + r*math.Sin(a)})
	}
	return pts
}

// inPolygon is the even-odd rule.
func inPolygon(p [][2]float64, x, y float64) bool {
	in := false
	for i, j := 0, len(p)-1; i < len(p); j, i = i, i+1 {
		if (p[i][1] > y) != (p[j][1] > y) && x < (p[j][0]-p[i][0])*(y-p[i][1])/(p[j][1]-p[i][1])+p[i][0] {
			in = !in
		}
	}
	return in
}
