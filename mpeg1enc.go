// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"image"
	"math"
)

// VideoMaker writes MPEG-1 video like that in the films of the game: every 15th
// picture is whole, and the others only have what changed.
type VideoMaker struct {
	w, h, mw, mh int
	rate         int // An index in mpRates.
	out          []byte
	n            int
	prev, rec    *yuv
	moved, moves [][2]int // The motion of every block, before and now.
	size, most   int      // Bytes for a picture, on the whole and at most.
	left         float64  // Bytes for the rest of the group.
	hard         [3]float64
}

const vidGroup = 15

func NewVideoMaker(w, h, rate int) *VideoMaker {
	e := &VideoMaker{w: w, h: h, mw: (w + 15) / 16, mh: (h + 15) / 16, rate: rate}
	e.prev, e.rec = newYUV(e.mw, e.mh), newYUV(e.mw, e.mh)
	e.moved, e.moves = make([][2]int, e.mw*e.mh), make([][2]int, e.mw*e.mh)
	e.size, e.most = 22000, 110000
	if w*h <= 300*500 {
		e.size, e.most = 19500, 60000 // Like the films in the suit menu.
	}
	var b bitMaker
	b.put(0x1b3, 32)
	b.put(w, 12)
	b.put(h, 12)
	b.put(12, 4)
	b.put(rate, 4)
	b.put(0x3ffff, 18)
	b.put(1, 1)
	b.put(104, 10)
	b.put(0, 1)
	b.put(1, 1)
	for _, z := range mpZigzag {
		b.put(int(mpIntra[z]), 8)
	}
	b.put(1, 1)
	for range 64 {
		b.put(16, 8)
	}
	e.out = b.end()
	return e
}

// bitMaker writes bits.
type bitMaker struct {
	b   []byte
	v   uint64
	has int
}

func (b *bitMaker) put(v, n int) {
	b.v = b.v<<n | uint64(v)&(1<<n-1)
	for b.has += n; b.has >= 8; b.has -= 8 {
		b.b = append(b.b, byte(b.v>>(b.has-8)))
	}
}

func (b *bitMaker) code(c vlc) { b.put(int(c.code), int(c.n)) }

func (b *bitMaker) end() []byte {
	if b.has > 0 {
		b.put(0, 8-b.has)
	}
	return b.b
}

// Add appends a picture, which has to have the size of the film.
func (e *VideoMaker) Add(im *image.NRGBA) {
	src := newYUV(e.mw, e.mh)
	src.take(im)
	at := e.n % vidGroup
	kind := 2
	if at == 0 {
		kind = 1
		e.left = min(e.left, float64(e.size)*2) + float64(e.size*vidGroup)
	}
	// Share what is left by how hard the pictures were so far.
	rest := float64(vidGroup - at)
	want := e.left / rest
	if kind == 1 && e.hard[1] > 0 {
		want = e.left / (1 + (rest-1)*e.hard[2]/e.hard[1])
	} else if kind == 1 {
		want = float64(e.most)
	}
	want = max(1000, min(want, float64(e.most)*.9))
	q := 6
	if e.hard[kind] > 0 {
		q = max(2, min(31, int(math.Round(e.hard[kind]/want))))
	}
	var rows [][]byte
	total := 0
	for try := 0; ; try++ {
		rows = make([][]byte, e.mh)
		parallelAll(8, func(k int) {
			for y := e.mh * k / 8; y < e.mh*(k+1)/8; y++ {
				rows[y] = e.row(src, y, kind, q)
			}
		})
		total = 0
		for _, r := range rows {
			total += len(r)
		}
		e.hard[kind] = float64(total * q)
		next := max(2, min(31, int(math.Ceil(float64(total*q)/want))))
		if total > e.most && q < 31 {
			next = max(next, q+1)
		} else if try > 1 || e.hard[1] > 0 && e.n > 0 || next >= q && float64(total) < want*1.3 || next == q {
			break
		}
		q = next
	}
	var b bitMaker
	if kind == 1 {
		s := int(float64(e.n) / mpRates[e.rate])
		b.put(0x1b8, 32)
		b.put(0, 1)
		b.put(s/3600%24, 5)
		b.put(s/60%60, 6)
		b.put(1, 1)
		b.put(s%60, 6)
		b.put(e.n-int(math.Ceil(float64(s)*mpRates[e.rate])), 6)
		b.put(2, 2)
		b.end()
	}
	b.put(0x100, 32)
	b.put(at, 10)
	b.put(kind, 3)
	b.put(0xffff, 16)
	if kind == 2 {
		b.put(0, 1)
		b.put(vidReach+1, 3)
	}
	b.put(0, 1)
	b.end()
	b.b = append(b.b, "\x00\x00\x01\xb2<SUDPS_><000006>02ANPP"...)
	e.out = append(e.out, b.b...)
	for y, r := range rows {
		e.out = append(e.out, 0, 0, 1, byte(y+1))
		e.out = append(e.out, r...)
	}
	e.left -= float64(total)
	e.prev, e.rec = e.rec, e.prev
	e.moved, e.moves = e.moves, e.moved
	e.n++
}

func (e *VideoMaker) End() []byte { return append(e.out, 0, 0, 1, 0xb7) }

const vidReach = 2 // Motion goes up to 32 pixels, as 5 + vidReach bits of half pixels.

// row writes a row of blocks.
func (e *VideoMaker) row(src *yuv, y, kind, q int) []byte {
	var b bitMaker
	b.put(q, 5)
	b.put(0, 1)
	dc := [3]int{128, 128, 128}
	mv := [2]int{}
	step := 0
	stepTo := func() {
		for step++; step > 33; step -= 33 {
			b.code(mpStep[33])
		}
		b.code(mpStep[step-1])
		step = 0
	}
	kinds := func(k uint8) {
		for _, x := range mpKinds[kind] {
			if x.kind == k {
				b.code(x.vlc)
			}
		}
	}
	var lv [6][64]int
	var pre, now [384]byte
	for x := range e.mw {
		at := y*e.mw + x
		for i := range 16 {
			copy(now[i*16:][:16], src.y[(y*16+i)*src.w+x*16:])
		}
		for i := range 8 {
			copy(now[256+i*8:][:8], src.u[(y*8+i)*src.w/2+x*8:])
			copy(now[320+i*8:][:8], src.v[(y*8+i)*src.w/2+x*8:])
		}
		whole := kind == 1
		var m [2]int
		if !whole {
			var near [2]int
			if x > 0 {
				near = e.moves[at-1]
			}
			cost := 0
			m, cost = e.search(&now, x*16, y*16, near, e.moved[at])
			mean, dev := 0, 0
			for _, v := range now[:256] {
				mean += int(v)
			}
			mean /= 256
			for _, v := range now[:256] {
				dev += max(int(v)-mean, mean-int(v))
			}
			whole = cost > dev+400
		}
		e.moves[at] = m
		if whole {
			e.moves[at] = [2]int{}
			stepTo()
			kinds(mbIntra)
			mv = [2]int{}
			for i := range 6 {
				var bl [64]float32
				blockOf(&bl, &now, nil, i)
				fdct(&bl)
				c := max(0, i-3)
				d := max(0, min(255, int(math.Round(float64(bl[0])/8))))
				diff := d - dc[c]
				dc[c] = d
				n := bitLen(diff)
				if i < 4 {
					b.code(mpDCY[n])
				} else {
					b.code(mpDCC[n])
				}
				if diff < 0 {
					diff += 1<<n - 1
				}
				b.put(diff, n)
				l := &lv[i]
				l[0] = 0
				for k := 1; k < 64; k++ {
					z := mpZigzag[k]
					v := bl[z] * 8 / float32(q*int(mpIntra[z]))
					if v < 0 {
						l[k] = max(-255, -int(.4-v))
					} else {
						l[k] = min(255, int(v+.4))
					}
				}
				b.levels(l, 1)
				var o [64]int32
				o[0] = int32(d * 8)
				unlevel(&o, l, q, &mpIntra, 0)
				idct(&o)
				out, w := e.rec.place(at, i)
				for k, v := range o {
					out[k>>3*w+k&7] = clampByte(v)
				}
			}
			continue
		}
		copyMB(&pre, e.prev, x*16, y*16, m[0], m[1])
		cbp := 0
		for i := range 6 {
			var bl [64]float32
			blockOf(&bl, &now, &pre, i)
			fdct(&bl)
			l := &lv[i]
			sum := 0
			for k := range 64 {
				v := bl[mpZigzag[k]] / float32(2*q)
				l[k] = max(-255, min(255, int(v)))
				sum += max(l[k], -l[k]) * (1 + 63/(k+8)/4)
			}
			if sum > 1 { // A single small change is not worth its bits.
				cbp |= 32 >> i
			}
		}
		dc = [3]int{128, 128, 128}
		storeMB(e.rec, x*16, y*16, &pre)
		still := m == [2]int{}
		if still && cbp == 0 && x > 0 && x < e.mw-1 {
			step++
			mv = [2]int{}
			continue
		}
		stepTo()
		switch {
		case still && cbp != 0:
			kinds(mbCoded)
			mv = [2]int{}
		case cbp != 0:
			kinds(mbFwd | mbCoded)
		default:
			kinds(mbFwd)
		}
		if !still || cbp == 0 {
			for c := range 2 {
				d := m[c] - mv[c]
				const lim = 16 << vidReach
				if d < -lim {
					d += 2 * lim
				} else if d >= lim {
					d -= 2 * lim
				}
				if d == 0 {
					b.code(mpMotion[0])
					continue
				}
				a, s := d-1, 0
				if d < 0 {
					a, s = -d-1, 1
				}
				b.code(mpMotion[a>>vidReach+1])
				b.put(s, 1)
				b.put(a, vidReach)
			}
			mv = m
		}
		if cbp == 0 {
			continue
		}
		b.code(mpCBP[cbp])
		for i := range 6 {
			if cbp&(32>>i) == 0 {
				continue
			}
			b.levels(&lv[i], 0)
			var o [64]int32
			unlevel(&o, &lv[i], q, nil, 1)
			idct(&o)
			out, w := e.rec.place(at, i)
			for k, v := range o {
				p := &out[k>>3*w+k&7]
				*p = clampByte(int32(*p) + v)
			}
		}
	}
	return b.end()
}

// levels writes coefficients from the one at i on.
func (b *bitMaker) levels(l *[64]int, i int) {
	run, first := 0, i == 0
	for ; i < 64; i++ {
		v := l[i]
		if v == 0 {
			run++
			continue
		}
		a, s := v, 0
		if v < 0 {
			a, s = -v, 1
		}
		switch {
		case first && run == 0 && a == 1:
			b.put(2|s, 2)
		case a <= len(mpAC[min(run, 31)]) && run < 32:
			b.code(mpAC[run][a-1])
			b.put(s, 1)
		default:
			b.put(1, 6)
			b.put(run, 6)
			if a > 127 {
				b.put(s<<7, 8)
			}
			b.put(v, 8)
		}
		run, first = 0, false
	}
	b.put(2, 2)
}

// unlevel does what the decoder does with the coefficients.
func unlevel(o *[64]int32, l *[64]int, q int, m *[64]uint8, add int) {
	for k, v := range l {
		if v == 0 {
			continue
		}
		z, w := mpZigzag[k], 16
		if m != nil {
			w = int(m[z])
		}
		c := ((2*max(v, -v) + add) * q * w) >> 4
		if c > 0 {
			c = min((c-1)|1, 2047)
		}
		if v < 0 {
			c = -c
		}
		o[z] = int32(c)
	}
}

func blockOf(o *[64]float32, now, pre *[384]byte, i int) {
	at, w := 256+(i-4)*64, 8
	if i < 4 {
		at, w = i>>1*128+i&1*8, 16
	}
	for y := range 8 {
		for x := range 8 {
			v := float32(now[at+y*w+x])
			if pre != nil {
				v -= float32(pre[at+y*w+x])
			}
			o[y*8+x] = v
		}
	}
}

var dctTable = func() (t [8][8]float32) {
	for u := range t {
		k := .5
		if u == 0 {
			k = math.Sqrt(.125)
		}
		for x := range t[u] {
			t[u][x] = float32(k * math.Cos(float64(2*x+1)*float64(u)*math.Pi/16))
		}
	}
	return
}()

func fdct(b *[64]float32) {
	for range 2 { // The rows, turned around, and once more.
		var o [64]float32
		for y := range 8 {
			r := (*[8]float32)(b[y*8:])
			a := [4]float32{r[0] + r[7], r[1] + r[6], r[2] + r[5], r[3] + r[4]}
			d := [4]float32{r[0] - r[7], r[1] - r[6], r[2] - r[5], r[3] - r[4]}
			for u := range 8 {
				t, v := &dctTable[u], &a
				if u&1 == 1 {
					v = &d
				}
				o[u*8+y] = v[0]*t[0] + v[1]*t[1] + v[2]*t[2] + v[3]*t[3]
			}
		}
		*b = o
	}
}

// search looks for the block in the picture before. The motion is in half pixels.
func (e *VideoMaker) search(now *[384]byte, x, y int, tries ...[2]int) ([2]int, int) {
	f := e.prev
	const lim = 16<<vidReach - 2
	ok := func(m [2]int) bool {
		return m[0] >= -lim && m[0] <= lim && m[1] >= -lim && m[1] <= lim &&
			x*2+m[0] >= 0 && y*2+m[1] >= 0 && x*2+m[0] <= (f.w-16)*2 && y*2+m[1] <= (f.h-16)*2
	}
	var t [256]byte
	cost := func(m [2]int, stop int) int {
		p, w := f.y[(y+m[1]>>1)*f.w+x+m[0]>>1:], f.w
		if m[0]&1|m[1]&1 != 0 {
			copyHalf(t[:], 16, f.y, f.w, f.h, x*2+m[0], y*2+m[1])
			p, w = t[:], 16
		}
		sum := 0
		for j := 0; j < 16; j++ {
			a, b := now[j*16:][:16], p[j*w:][:16]
			for i, v := range a {
				d := int(v) - int(b[i])
				if d < 0 {
					d = -d
				}
				sum += d
			}
			if sum >= stop {
				break
			}
		}
		return sum
	}
	best := [2]int{}
	least := cost(best, math.MaxInt) - 64 // Not moving takes the fewest bits.
	try := func(m [2]int) bool {
		if !ok(m) {
			return false
		}
		if c := cost(m, least); c < least {
			best, least = m, c
			return true
		}
		return false
	}
	if least < 128 {
		return best, least + 64
	}
	for _, m := range tries {
		try([2]int{m[0] &^ 1, m[1] &^ 1})
	}
	for _, s := range [4]int{16, 8, 4, 2} {
		for more := 0; more < 12; more++ {
			c, found := best, false
			for _, d := range [8][2]int{{s, 0}, {-s, 0}, {0, s}, {0, -s}, {s, s}, {-s, -s}, {s, -s}, {-s, s}} {
				found = try([2]int{c[0] + d[0], c[1] + d[1]}) || found
			}
			if !found {
				break
			}
		}
	}
	c := best
	for _, d := range [8][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}, {1, 1}, {-1, -1}, {1, -1}, {-1, 1}} {
		try([2]int{c[0] + d[0], c[1] + d[1]})
	}
	return best, least
}

// take is the opposite of Paint. The edge is repeated to fill the last blocks.
func (f *yuv) take(im *image.NRGBA) {
	W, H := im.Rect.Dx(), im.Rect.Dy()
	parallel(f.h/2, func(from, to int) {
		for y := from; y < to; y++ {
			for x := 0; x < f.w/2; x++ {
				var r, g, b int
				for k := range 4 {
					px, py := min(W-1, x*2+k&1), min(H-1, y*2+k>>1)
					p := im.Pix[py*im.Stride+px*4:][:3]
					R, G, B := int(p[0]), int(p[1]), int(p[2])
					f.y[(y*2+k>>1)*f.w+x*2+k&1] = byte((16829*R + 33039*G + 6416*B + 16<<16 + 32768) >> 16)
					r, g, b = r+R, g+G, b+B
				}
				i := y*f.w/2 + x
				f.u[i] = byte((-9714*r - 19070*g + 28784*b + 4*(128<<16+32768)) >> 18)
				f.v[i] = byte((28784*r - 24103*g - 4681*b + 4*(128<<16+32768)) >> 18)
			}
		}
	})
}
