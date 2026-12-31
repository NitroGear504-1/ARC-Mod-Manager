// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"image"
	"math"
)

// Color is 0xRRGGBB.
type Color uint32

func mixColor(a, b Color, t float32) Color {
	k := uint32(max(0, min(1, t)) * 256)
	x, y := uint32(a), uint32(b)
	rb := (x&0xff00ff*(256-k) + y&0xff00ff*k) >> 8 & 0xff00ff
	g := (x&0xff00*(256-k) + y&0xff00*k) >> 8 & 0xff00
	return Color(rb | g)
}

type Rect struct{ X, Y, W, H int }

func (r Rect) Has(x, y int) bool { return x >= r.X && y >= r.Y && x < r.X+r.W && y < r.Y+r.H }
func (r Rect) Inset(n int) Rect  { return Rect{r.X + n, r.Y + n, max(0, r.W-2*n), max(0, r.H-2*n)} }
func (r Rect) Pad(x, y int) Rect { return Rect{r.X + x, r.Y + y, max(0, r.W-2*x), max(0, r.H-2*y)} }
func (r Rect) And(o Rect) Rect {
	x, y := max(r.X, o.X), max(r.Y, o.Y)
	return Rect{x, y, max(0, min(r.X+r.W, o.X+o.W)-x), max(0, min(r.Y+r.H, o.Y+o.H)-y)}
}

// These cut a piece off and leave the rest, without a gap of the given size.
func (r *Rect) Top(h, gap int) Rect {
	h = min(h, r.H)
	o := Rect{r.X, r.Y, r.W, h}
	r.Y += min(h+gap, r.H)
	r.H = max(0, r.H-h-gap)
	return o
}
func (r *Rect) Bottom(h, gap int) Rect {
	h = min(h, r.H)
	o := Rect{r.X, r.Y + r.H - h, r.W, h}
	r.H = max(0, r.H-h-gap)
	return o
}
func (r *Rect) Left(w, gap int) Rect {
	w = min(w, r.W)
	o := Rect{r.X, r.Y, w, r.H}
	r.X += min(w+gap, r.W)
	r.W = max(0, r.W-w-gap)
	return o
}
func (r *Rect) Right(w, gap int) Rect {
	w = min(w, r.W)
	o := Rect{r.X + r.W - w, r.Y, w, r.H}
	r.W = max(0, r.W-w-gap)
	return o
}

// Canvas is the picture of the window. Its pixels are what Windows wants.
type Canvas struct {
	W, H int
	Pix  []uint32
	clip Rect
	mute bool // Only work out what happens, and draw nothing.
}

func NewCanvas(w, h int) *Canvas {
	return &Canvas{W: w, H: h, Pix: make([]uint32, w*h), clip: Rect{0, 0, w, h}}
}

// Clip limits drawing to a part, until the function it returns is called.
func (c *Canvas) Clip(r Rect) func() {
	old := c.clip
	c.clip = old.And(r)
	return func() { c.clip = old }
}

func (c *Canvas) Fill(r Rect, col Color) {
	r = r.And(c.clip)
	if c.mute || r.W <= 0 || r.H <= 0 {
		return
	}
	first := c.Pix[r.Y*c.W+r.X : r.Y*c.W+r.X+r.W]
	for i := range first {
		first[i] = uint32(col)
	}
	for y := 1; y < r.H; y++ {
		copy(c.Pix[(r.Y+y)*c.W+r.X:], first)
	}
}

func (c *Canvas) FillA(r Rect, col Color, a float32) {
	r = r.And(c.clip)
	if c.mute {
		return
	}
	for y := r.Y; y < r.Y+r.H; y++ {
		row := c.Pix[y*c.W+r.X : y*c.W+r.X+r.W]
		for i, v := range row {
			row[i] = uint32(mixColor(Color(v), col, a))
		}
	}
}

func (c *Canvas) Border(r Rect, n int, col Color) {
	c.Fill(Rect{r.X, r.Y, r.W, n}, col)
	c.Fill(Rect{r.X, r.Y + r.H - n, r.W, n}, col)
	c.Fill(Rect{r.X, r.Y, n, r.H}, col)
	c.Fill(Rect{r.X + r.W - n, r.Y, n, r.H}, col)
}

func (c *Canvas) dot(x, y int, col Color, a float32) {
	if a > 0 && c.clip.Has(x, y) {
		p := &c.Pix[y*c.W+x]
		*p = uint32(mixColor(Color(*p), col, a))
	}
}

// Line draws a smooth line.
func (c *Canvas) Line(x0, y0, x1, y1, w float64, col Color) {
	if c.mute {
		return
	}
	dx, dy := x1-x0, y1-y0
	l := math.Hypot(dx, dy)
	if l < 1e-6 {
		return
	}
	r := w/2 + 1
	for y := int(min(y0, y1) - r); y <= int(max(y0, y1)+r); y++ {
		for x := int(min(x0, x1) - r); x <= int(max(x0, x1)+r); x++ {
			px, py := float64(x)+0.5-x0, float64(y)+0.5-y0
			t := max(0, min(1, (px*dx+py*dy)/(l*l)))
			c.dot(x, y, col, float32(w/2+0.5-math.Hypot(px-t*dx, py-t*dy)))
		}
	}
}

// Ring draws a circle, or a disc when the width is that of the radius.
func (c *Canvas) Ring(cx, cy, rad, w float64, col Color) {
	if c.mute {
		return
	}
	for y := int(cy - rad - 1); y <= int(cy+rad+1); y++ {
		for x := int(cx - rad - 1); x <= int(cx+rad+1); x++ {
			d := math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy)
			c.dot(x, y, col, float32(min(1, max(0, min(rad+0.5-d, d-(rad-w)+0.5)))))
		}
	}
}

// Image draws a picture with its left upper corner at x, y, z times as large.
func (c *Canvas) Image(im *image.NRGBA, x, y, z float64) {
	if c.mute || im == nil {
		return
	}
	W, H := im.Rect.Dx(), im.Rect.Dy()
	r := Rect{int(math.Floor(x)), int(math.Floor(y)), int(math.Ceil(float64(W)*z)) + 1, int(math.Ceil(float64(H)*z)) + 1}.And(c.clip)
	step := 1 / z
	n := max(1, min(8, int(math.Ceil(step)))) // Pixels to average when it is smaller.
	xs := make([]int, r.W)
	for i := range xs {
		xs[i] = int(math.Floor((float64(r.X+i) + 0.5 - x) * step))
	}
	parallel(r.H, func(a, b int) {
		for j := a; j < b; j++ {
			sy := int(math.Floor((float64(r.Y+j) + 0.5 - y) * step))
			if sy < 0 || sy >= H {
				continue
			}
			row := c.Pix[(r.Y+j)*c.W+r.X:]
			for i, sx := range xs {
				if sx < 0 || sx >= W {
					continue
				}
				var cr, cg, cb, ca, k uint32
				for v := sy; v < min(H, sy+n); v++ {
					for u := sx; u < min(W, sx+n); u++ {
						p := im.Pix[v*im.Stride+4*u:]
						al := uint32(p[3])
						cr += uint32(p[0]) * al
						cg += uint32(p[1]) * al
						cb += uint32(p[2]) * al
						ca += al
						k++
					}
				}
				if ca == 0 {
					continue
				}
				col := Color(cr/ca<<16 | cg/ca<<8 | cb/ca)
				if ca == 255*k {
					row[i] = uint32(col)
				} else {
					row[i] = uint32(mixColor(Color(row[i]), col, float32(ca)/float32(255*k)))
				}
			}
		}
	})
}

// Checks draws the pattern behind transparent pictures.
func (c *Canvas) Checks(r Rect, n int, a, b Color) {
	o := r
	r = r.And(c.clip)
	if c.mute {
		return
	}
	for y := r.Y; y < r.Y+r.H; y++ {
		for x := r.X; x < r.X+r.W; x++ {
			v := a
			if ((x-o.X)/n+(y-o.Y)/n)&1 == 1 {
				v = b
			}
			c.Pix[y*c.W+x] = uint32(v)
		}
	}
}

// rounded paints a fill or a one-pixel outline. Only the four small corner
// squares need per-pixel coverage. With cut set, paint outside the radius
// instead, so an already rendered preview can be framed without modifying it.
func (c *Canvas) rounded(r Rect, radius int, col Color, alpha float32, outline, cut bool) {
	if c.mute || r.W <= 0 || r.H <= 0 || r.And(c.clip).W == 0 || r.And(c.clip).H == 0 {
		return
	}
	d := max(0, min(radius, r.W/2, r.H/2))
	if d < 2 {
		if cut {
			return
		}
		if outline {
			c.Border(r, 1, col)
		} else if alpha == 1 {
			c.Fill(r, col)
		} else {
			c.FillA(r, col, alpha)
		}
		return
	}
	if !cut {
		if outline {
			c.Fill(Rect{r.X + d, r.Y, r.W - 2*d, 1}, col)
			c.Fill(Rect{r.X + d, r.Y + r.H - 1, r.W - 2*d, 1}, col)
			c.Fill(Rect{r.X, r.Y + d, 1, r.H - 2*d}, col)
			c.Fill(Rect{r.X + r.W - 1, r.Y + d, 1, r.H - 2*d}, col)
		} else {
			for _, b := range [...]Rect{r.Pad(0, d), {r.X + d, r.Y, r.W - 2*d, d}, {r.X + d, r.Y + r.H - d, r.W - 2*d, d}} {
				if alpha == 1 {
					c.Fill(b, col)
				} else if v := b.And(c.clip); v.W > 0 && v.H > 0 {
					c.FillA(v, col, alpha)
				}
			}
		}
	}
	for y := 0; y < d; y++ {
		dy := float64(d-y) - .5
		for x := 0; x < d; x++ {
			dx := float64(d-x) - .5
			t := float32(float64(d) + .5 - math.Sqrt(dx*dx+dy*dy))
			a := min(float32(1), max(float32(0), t))
			if cut {
				a = 1 - a
			} else if outline {
				a -= min(float32(1), max(float32(0), t-1))
			}
			if a > 0 {
				x0, x1 := r.X+x, r.X+r.W-1-x
				y0, y1 := r.Y+y, r.Y+r.H-1-y
				c.dot(x0, y0, col, a*alpha)
				c.dot(x1, y0, col, a*alpha)
				c.dot(x0, y1, col, a*alpha)
				c.dot(x1, y1, col, a*alpha)
			}
		}
	}
}
