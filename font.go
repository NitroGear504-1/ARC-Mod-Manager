// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"errors"
	"math"
	"os"
)

// Font is a TrueType font. Windows has the ones we use.
type Font struct {
	b                []byte
	loca, glyf, hmtx int
	units            float64
	longLoca         bool
	glyphs, metrics  int
	ascent, descent  float64
	chars            map[rune]int
	cmap4, cmap12    int
}

func loadFont(paths ...string) (*Font, error) {
	for _, p := range paths {
		if b, err := os.ReadFile(p); err == nil {
			if f, err := parseFont(b); err == nil {
				return f, nil
			}
		}
	}
	return nil, errors.New("none of the fonts can be read")
}

func parseFont(b []byte) (f *Font, err error) {
	defer func() {
		if recover() != nil {
			f, err = nil, errors.New("the font is damaged")
		}
	}()
	if v := be.Uint32(b); v != 0x10000 && v != 0x74727565 {
		return nil, errors.New("not a TrueType font")
	}
	f = &Font{b: b, chars: map[rune]int{}}
	t := map[string]int{}
	for i := 0; i < int(be.Uint16(b[4:])); i++ {
		t[string(b[12+16*i:16+16*i])] = int(be.Uint32(b[20+16*i:]))
	}
	for _, n := range []string{"cmap", "glyf", "head", "hhea", "hmtx", "loca", "maxp"} {
		if t[n] == 0 {
			return nil, errors.New("the font has no " + n)
		}
	}
	f.loca, f.glyf, f.hmtx = t["loca"], t["glyf"], t["hmtx"]
	f.units = float64(be.Uint16(b[t["head"]+18:]))
	f.longLoca = be.Uint16(b[t["head"]+50:]) == 1
	f.ascent = float64(int16(be.Uint16(b[t["hhea"]+4:])))
	f.descent = -float64(int16(be.Uint16(b[t["hhea"]+6:])))
	f.metrics = int(be.Uint16(b[t["hhea"]+34:]))
	f.glyphs = int(be.Uint16(b[t["maxp"]+4:]))
	c := t["cmap"]
	for i := 0; i < int(be.Uint16(b[c+2:])); i++ {
		at := c + int(be.Uint32(b[c+8+8*i:]))
		switch be.Uint16(b[at:]) {
		case 4:
			f.cmap4 = at
		case 12:
			f.cmap12 = at
		}
	}
	if f.cmap4 == 0 && f.cmap12 == 0 {
		return nil, errors.New("the font has no characters")
	}
	return f, nil
}

func (f *Font) index(r rune) int {
	if g, ok := f.chars[r]; ok {
		return g
	}
	g := f.find(r)
	f.chars[r] = g
	return g
}

func (f *Font) find(r rune) (g int) {
	defer func() {
		if recover() != nil {
			g = 0
		}
	}()
	b := f.b
	if f.cmap4 != 0 && r < 0x10000 {
		at := f.cmap4
		n := int(be.Uint16(b[at+6:])) // Twice the number of segments.
		for i := 0; i < n; i += 2 {
			if int(be.Uint16(b[at+14+i:])) < int(r) {
				continue
			}
			start := int(be.Uint16(b[at+16+n+i:]))
			if start > int(r) {
				break
			}
			delta := int(be.Uint16(b[at+16+2*n+i:]))
			place := at + 16 + 3*n + i
			off := int(be.Uint16(b[place:]))
			if off == 0 {
				return (int(r) + delta) & 0xffff
			}
			if g := int(be.Uint16(b[place+off+2*(int(r)-start):])); g != 0 {
				return (g + delta) & 0xffff
			}
			break
		}
	}
	if f.cmap12 != 0 {
		at := f.cmap12
		for i := 0; i < int(be.Uint32(b[at+12:])); i++ {
			e := b[at+16+12*i:]
			if lo, hi := rune(be.Uint32(e)), rune(be.Uint32(e[4:])); r >= lo && r <= hi {
				return int(be.Uint32(e[8:])) + int(r-lo)
			}
		}
	}
	return 0
}

func (f *Font) advance(g int) float64 {
	return float64(be.Uint16(f.b[f.hmtx+4*min(g, f.metrics-1):]))
}

type outline struct {
	x, y float64
	on   bool
}

// contours gives the outlines of a glyph in the units of the font.
func (f *Font) contours(g, depth int) (out [][]outline) {
	if g < 0 || g >= f.glyphs || depth > 5 {
		return nil
	}
	at, end := 0, 0
	if f.longLoca {
		at, end = int(be.Uint32(f.b[f.loca+4*g:])), int(be.Uint32(f.b[f.loca+4*g+4:]))
	} else {
		at, end = 2*int(be.Uint16(f.b[f.loca+2*g:])), 2*int(be.Uint16(f.b[f.loca+2*g+2:]))
	}
	if at == end {
		return nil
	}
	b := f.b[f.glyf+at:]
	n := int(int16(be.Uint16(b)))
	s16 := func(i int) float64 { return float64(int16(be.Uint16(b[i:]))) }
	if n < 0 {
		for i := 10; ; {
			flags, part := be.Uint16(b[i:]), int(be.Uint16(b[i+2:]))
			i += 4
			var dx, dy float64
			if flags&1 != 0 {
				dx, dy = s16(i), s16(i+2)
				i += 4
			} else {
				dx, dy = float64(int8(b[i])), float64(int8(b[i+1]))
				i += 2
			}
			m := [4]float64{1, 0, 0, 1}
			switch {
			case flags&8 != 0:
				m[0] = s16(i) / 16384
				m[3] = m[0]
				i += 2
			case flags&0x40 != 0:
				m[0], m[3] = s16(i)/16384, s16(i+2)/16384
				i += 4
			case flags&0x80 != 0:
				m = [4]float64{s16(i) / 16384, s16(i+2) / 16384, s16(i+4) / 16384, s16(i+6) / 16384}
				i += 8
			}
			for _, c := range f.contours(part, depth+1) {
				for k, p := range c {
					c[k].x, c[k].y = p.x*m[0]+p.y*m[2]+dx, p.x*m[1]+p.y*m[3]+dy
				}
				out = append(out, c)
			}
			if flags&0x20 == 0 {
				return out
			}
		}
	}
	ends := make([]int, n)
	for i := range ends {
		ends[i] = int(be.Uint16(b[10+2*i:]))
	}
	if n == 0 {
		return nil
	}
	i := 10 + 2*n
	i += 2 + int(be.Uint16(b[i:]))
	pts := make([]outline, ends[n-1]+1)
	flags := make([]byte, len(pts))
	for k := 0; k < len(pts); k++ {
		v := b[i]
		i++
		flags[k] = v
		if v&8 != 0 {
			for c := int(b[i]); c > 0 && k+1 < len(pts); c-- {
				k++
				flags[k] = v
			}
			i++
		}
	}
	read := func(short, same byte, set func(k int, v float64)) {
		v := 0.0
		for k, fl := range flags {
			if fl&short != 0 {
				if fl&same != 0 {
					v += float64(b[i])
				} else {
					v -= float64(b[i])
				}
				i++
			} else if fl&same == 0 {
				v += s16(i)
				i += 2
			}
			set(k, v)
		}
	}
	read(2, 16, func(k int, v float64) { pts[k].x, pts[k].on = v, flags[k]&1 != 0 })
	read(4, 32, func(k int, v float64) { pts[k].y = v })
	from := 0
	for _, e := range ends {
		out = append(out, append([]outline(nil), pts[from:e+1]...))
		from = e + 1
	}
	return out
}

// Glyph is a character ready to be drawn.
type Glyph struct {
	x, y, w, h int // Place from the start of the line.
	a          []float32
}

type glyphKey struct {
	r    rune
	size float32
	sub  uint8
}

// Face draws text with a font.
type Face struct {
	f     *Font
	cache map[glyphKey]*Glyph
}

func newFace(f *Font) *Face { return &Face{f, map[glyphKey]*Glyph{}} }

func (c *Face) glyph(r rune, size float32, sub uint8) (g *Glyph) {
	k := glyphKey{r, size, sub}
	if g := c.cache[k]; g != nil {
		return g
	}
	if len(c.cache) > 8000 {
		c.cache = map[glyphKey]*Glyph{}
	}
	g = &Glyph{}
	c.cache[k] = g
	defer func() {
		if recover() != nil {
			*g = Glyph{}
		}
	}()
	s := float64(size) / c.f.units
	shapes := c.f.contours(c.f.index(r), 0)
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, l := range shapes {
		for i := range l {
			l[i].x = l[i].x*s + float64(sub)/4
			l[i].y = -l[i].y * s
			x0, y0, x1, y1 = min(x0, l[i].x), min(y0, l[i].y), max(x1, l[i].x), max(y1, l[i].y)
		}
	}
	if x1 < x0 {
		return g
	}
	g.x, g.y = int(math.Floor(x0)), int(math.Floor(y0))
	g.w, g.h = int(math.Ceil(x1))-g.x+1, int(math.Ceil(y1))-g.y+1
	// Each line adds to the cells right of it how much of them it covers.
	acc := make([]float64, g.w*g.h+2)
	line := func(ax, ay, bx, by float64) {
		ax, ay, bx, by = ax-float64(g.x), ay-float64(g.y), bx-float64(g.x), by-float64(g.y)
		if ay == by {
			return
		}
		dir := 1.0
		if ay > by {
			dir, ax, ay, bx, by = -1, bx, by, ax, ay
		}
		dxdy := (bx - ax) / (by - ay)
		x := ax
		for y := int(ay); y < min(g.h, int(math.Ceil(by))); y++ {
			dy := min(float64(y+1), by) - max(float64(y), ay)
			xn := x + dxdy*dy
			d := dy * dir
			l, r := x, xn
			if l > r {
				l, r = r, l
			}
			li, ri := int(math.Floor(l)), int(math.Ceil(r))
			row := y * g.w
			if ri <= li+1 {
				m := (l+r)/2 - float64(li)
				acc[row+li] += d * (1 - m)
				acc[row+li+1] += d * m
			} else {
				w := 1 / (r - l)
				f := l - float64(li)
				a0 := w * (1 - f) * (1 - f) / 2
				e := r - float64(ri) + 1
				am := w * e * e / 2
				acc[row+li] += d * a0
				if ri == li+2 {
					acc[row+li+1] += d * (1 - a0 - am)
				} else {
					a1 := w * (1.5 - f)
					acc[row+li+1] += d * (a1 - a0)
					for k := li + 2; k < ri-1; k++ {
						acc[row+k] += d * w
					}
					a2 := a1 + float64(ri-li-3)*w
					acc[row+ri-1] += d * (1 - a2 - am)
				}
				acc[row+ri] += d * am
			}
			x = xn
		}
	}
	curve := func(a, b, c outline) {
		const n = 5
		px, py := a.x, a.y
		for i := 1; i <= n; i++ {
			t := float64(i) / n
			x := (1-t)*(1-t)*a.x + 2*t*(1-t)*b.x + t*t*c.x
			y := (1-t)*(1-t)*a.y + 2*t*(1-t)*b.y + t*t*c.y
			line(px, py, x, y)
			px, py = x, y
		}
	}
	mid := func(a, b outline) outline { return outline{(a.x + b.x) / 2, (a.y + b.y) / 2, true} }
	for _, l := range shapes {
		n := len(l)
		if n < 2 {
			continue
		}
		start := l[0]
		if !start.on {
			if start = l[n-1]; !start.on {
				start = mid(l[0], l[n-1])
			}
		}
		at := start
		var ctl *outline
		for i := 0; i <= n; i++ {
			p := l[i%n]
			if i == n {
				p = start
			}
			switch {
			case p.on && ctl == nil:
				line(at.x, at.y, p.x, p.y)
				at = p
			case p.on:
				curve(at, *ctl, p)
				at, ctl = p, nil
			case ctl == nil:
				q := p
				ctl = &q
			default:
				m := mid(*ctl, p)
				curve(at, *ctl, m)
				at = m
				q := p
				ctl = &q
			}
		}
	}
	g.a = make([]float32, g.w*g.h)
	for y := 0; y < g.h; y++ {
		sum := 0.0
		for x := 0; x < g.w; x++ {
			sum += acc[y*g.w+x]
			// A little stronger than it is, as small thin lines look weak.
			g.a[y*g.w+x] = float32(math.Pow(min(1, math.Abs(sum)), 0.82))
		}
	}
	return g
}

// Width of a text.
func (c *Face) Width(s string, size float32) float64 {
	w := 0.0
	for _, r := range s {
		w += c.step(r, size)
	}
	return w
}

func (c *Face) step(r rune, size float32) float64 {
	if r == '\t' {
		return 4 * c.step(' ', size)
	}
	return c.f.advance(c.f.index(r)) * float64(size) / c.f.units
}

// Text draws a line of text on its base line and tells where it ends.
func (c *Canvas) Text(f *Face, s string, x float64, base int, size float32, col Color) float64 {
	for _, r := range s {
		if !c.mute && r > ' ' && x < float64(c.clip.X+c.clip.W) && x > float64(c.clip.X)-3*float64(size) {
			fx := math.Floor(x)
			g := f.glyph(r, size, uint8((x-fx)*4))
			for gy := 0; gy < g.h; gy++ {
				y := base + g.y + gy
				if y < c.clip.Y || y >= c.clip.Y+c.clip.H {
					continue
				}
				for gx := 0; gx < g.w; gx++ {
					if a := g.a[gy*g.w+gx]; a > 0.01 {
						px := int(fx) + g.x + gx
						if px >= c.clip.X && px < c.clip.X+c.clip.W {
							p := &c.Pix[y*c.W+px]
							*p = uint32(mixColor(Color(*p), col, a))
						}
					}
				}
			}
		}
		x += f.step(r, size)
	}
	return x
}
