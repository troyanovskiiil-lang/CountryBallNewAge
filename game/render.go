package main

import (
	"image"
	"image/color"
	"math"

	"github.com/hajimehoshi/ebiten/v2"
)

const chunkSize = 512

// level to jeden poziom szczegółowości: pełna mapa, 1/2, 1/4, ...
type level struct {
	w, h   int
	cols   int
	pix    []byte
	chunks []*ebiten.Image
	dirty  []bool
}

type MapRenderer struct {
	levels []*level
	buf    []byte
}

func newLevel(w, h int) *level {
	l := &level{w: w, h: h, cols: (w + chunkSize - 1) / chunkSize}
	rows := (h + chunkSize - 1) / chunkSize
	l.pix = make([]byte, w*h*4)
	l.chunks = make([]*ebiten.Image, l.cols*rows)
	l.dirty = make([]bool, l.cols*rows)
	for i := range l.chunks {
		r := l.rect(i)
		l.chunks[i] = ebiten.NewImage(r.Dx(), r.Dy())
		l.dirty[i] = true
	}
	return l
}

func (l *level) rect(i int) image.Rectangle {
	x, y := (i%l.cols)*chunkSize, (i/l.cols)*chunkSize
	return image.Rect(x, y, min(x+chunkSize, l.w), min(y+chunkSize, l.h))
}

func newMapRenderer(w, h int) *MapRenderer {
	m := &MapRenderer{buf: make([]byte, chunkSize*chunkSize*4)}
	for {
		m.levels = append(m.levels, newLevel(w, h))
		if w <= 1024 {
			return m
		}
		w, h = (w+1)/2, (h+1)/2
	}
}

// Set zmienia jeden piksel; GPU dostanie go przy najbliższym Flush
func (m *MapRenderer) Set(x, y int, c color.RGBA) {
	l := m.levels[0]
	i := (y*l.w + x) * 4
	l.pix[i], l.pix[i+1], l.pix[i+2], l.pix[i+3] = c.R, c.G, c.B, 255
	l.dirty[(y/chunkSize)*l.cols+x/chunkSize] = true
}

// Flush wysyła tylko zmienione kafelki i odświeża mniejsze poziomy
func (m *MapRenderer) Flush() {
	for n, l := range m.levels {
		for i, d := range l.dirty {
			if !d {
				continue
			}
			l.dirty[i] = false
			r := l.rect(i)
			row := r.Dx() * 4
			for y := r.Min.Y; y < r.Max.Y; y++ {
				src := (y*l.w + r.Min.X) * 4
				copy(m.buf[(y-r.Min.Y)*row:], l.pix[src:src+row])
			}
			l.chunks[i].WritePixels(m.buf[:row*r.Dy()])
			if n+1 < len(m.levels) {
				downsample(l, m.levels[n+1], r)
			}
		}
	}
}

func downsample(src, dst *level, r image.Rectangle) {
	for y := r.Min.Y / 2; y < (r.Max.Y+1)/2; y++ {
		for x := r.Min.X / 2; x < (r.Max.X+1)/2; x++ {
			x1, y1 := min(x*2+1, src.w-1), min(y*2+1, src.h-1)
			a, b := (y*2*src.w+x*2)*4, (y*2*src.w+x1)*4
			c, d := (y1*src.w+x*2)*4, (y1*src.w+x1)*4
			o := (y*dst.w + x) * 4
			for k := 0; k < 4; k++ {
				dst.pix[o+k] = byte((int(src.pix[a+k]) + int(src.pix[b+k]) + int(src.pix[c+k]) + int(src.pix[d+k])) / 4)
			}
			dst.dirty[(y/chunkSize)*dst.cols+x/chunkSize] = true
		}
	}
}

// Draw rysuje tylko widoczne kafelki z poziomu pasującego do zoomu
func (m *MapRenderer) Draw(screen *ebiten.Image, scale, offX, offY float64) {
	n := 0
	if scale < 1 {
		n = min(int(math.Floor(math.Log2(1/scale))), len(m.levels)-1)
	}
	l := m.levels[n]
	s := scale * float64(int(1)<<n)
	sw, sh := float64(screen.Bounds().Dx()), float64(screen.Bounds().Dy())
	for i, img := range l.chunks {
		r := l.rect(i)
		x0, y0 := offX+float64(r.Min.X)*s, offY+float64(r.Min.Y)*s
		if x0 > sw || y0 > sh || x0+float64(r.Dx())*s < 0 || y0+float64(r.Dy())*s < 0 {
			continue
		}
		op := &ebiten.DrawImageOptions{Filter: ebiten.FilterNearest}
		if scale < 1 {
			op.Filter = ebiten.FilterLinear
		}
		op.GeoM.Scale(s, s)
		op.GeoM.Translate(x0, y0)
		screen.DrawImage(img, op)
	}
}
