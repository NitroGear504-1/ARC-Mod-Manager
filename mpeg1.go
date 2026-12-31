// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
)

// Video decodes MPEG-1 video, the pictures of films of the game. Any picture can
// be asked for. Asking for one after the other is the fastest.
type Video struct {
	W, H, Rate int // Rate is an index in mpRates.
	es         []byte
	mw, mh     int
	pics       []vidPic // In the order of the file.
	show       []int    // The place in pics for every picture in the order of time.
	heads      []vidHead
	ref        [2]*yuv
	refAt      [2]int
	b          *yuv
	bAt        int
	next       int // The first picture that was not decoded.
}

type vidHead struct {
	intra, inter [64]uint8
	fine         int // More bits for the first coefficient, as TMPGEnc does it.
}

type vidPic struct {
	at, end int
	kind    uint8 // 1 is a whole picture, 2 uses the one before, 3 the one after as well.
	start   bool  // A group of pictures starts here.
	head    int
}

// yuv is a picture with one color sample for four pixels.
type yuv struct {
	y, u, v []byte
	w, h    int // Of y. They can be divided by 16.
}

func newYUV(mw, mh int) *yuv {
	n := mw * mh * 64
	b := make([]byte, n*6)
	return &yuv{b[: n*4 : n*4], b[n*4 : n*5 : n*5], b[n*5:], mw * 16, mh * 16}
}

var errVideo = errors.New("the film has no video that can be read")

// nextCode finds the next start code. It gives the place after the 0 0 1.
func nextCode(b []byte, at int) int {
	i := bytes.Index(b[min(at, len(b)):], []byte{0, 0, 1})
	if i < 0 || at+i+3 >= len(b) {
		return -1
	}
	return at + i + 3
}

func NewVideo(es []byte) (*Video, error) {
	n := len(es)
	es = append(es[:n:n], make([]byte, 16)...) // So that reading ahead is safe.
	d := &Video{es: es}
	var group []int // By temporal reference.
	flush := func() {
		for _, p := range group {
			if p >= 0 {
				d.show = append(d.show, p)
			}
		}
		group = nil
	}
	start := false
	for at := nextCode(es[:n], 0); at >= 0; at = nextCode(es[:n], at) {
		if c := es[at]; (c == 0 || c == 0xb3 || c == 0xb7 || c == 0xb8) && len(d.pics) > 0 && d.pics[len(d.pics)-1].end == 0 {
			d.pics[len(d.pics)-1].end = at - 3
		}
		switch es[at] {
		case 0xb3:
			if at+140 > len(es) {
				return nil, errVideo
			}
			b := es[at+1:]
			w, h := int(b[0])<<4|int(b[1])>>4, int(b[1]&15)<<8|int(b[2])
			if len(d.heads) == 0 {
				d.W, d.H, d.Rate = w, h, int(b[3]&15)
				if w == 0 || h == 0 || w > 4096 || h > 4096 || d.Rate == 0 || d.Rate > 8 {
					return nil, errVideo
				}
				d.mw, d.mh = (w+15)/16, (h+15)/16
			} else if w != d.W || h != d.H {
				return nil, errors.New("the size of the film changes in the middle")
			}
			hd := vidHead{intra: mpIntra}
			for i := range hd.inter {
				hd.inter[i] = 16
			}
			r := vidBits{es, (at+1)*8 + 62}
			for _, m := range []*[64]uint8{&hd.intra, &hd.inter} {
				if r.get(1) == 1 {
					for _, z := range mpZigzag {
						m[z] = uint8(r.get(8))
					}
				}
			}
			if k := len(d.heads); k == 0 || d.heads[k-1] != hd {
				d.heads = append(d.heads, hd)
			}
			start = true
		case 0xb8:
			start = true
		case 0xb2:
			if b := es[at+1 : min(n, at+100)]; len(d.heads) > 0 && len(d.pics) == 0 && bytes.Contains(b, []byte("TMPGEXS\x00")) {
				hd := &d.heads[len(d.heads)-1]
				hd.fine = 3
				if i := bytes.Index(b, []byte("IDCPREC\x00")); i >= 0 && i+24 <= len(b) {
					hd.fine = int(b[i+23]-'0') & 3
				}
			}
		case 0:
			if len(d.heads) == 0 || at+6 > n {
				break
			}
			ref, kind := int(es[at+1])<<2|int(es[at+2])>>6, es[at+2]>>3&7
			if kind == 0 || kind > 3 {
				return nil, errVideo
			}
			if start {
				flush()
			}
			for len(group) <= ref {
				group = append(group, -1)
			}
			group[ref] = len(d.pics)
			d.pics = append(d.pics, vidPic{at: at + 1, kind: kind, start: start, head: len(d.heads) - 1})
			start = false
		}
	}
	flush()
	if len(d.pics) == 0 || d.pics[0].kind != 1 {
		return nil, errVideo
	}
	if p := &d.pics[len(d.pics)-1]; p.end == 0 {
		p.end = n
	}
	for i := range d.ref {
		d.ref[i], d.refAt[i] = newYUV(d.mw, d.mh), -1
	}
	d.b, d.bAt = newYUV(d.mw, d.mh), -1
	return d, nil
}

func (d *Video) Len() int { return len(d.show) }

func (d *Video) FPS() float64 { return mpRates[d.Rate] }

// Frame gives a picture. It is only good until the next call.
func (d *Video) Frame(n int) (*yuv, error) {
	if n < 0 || n >= len(d.show) {
		return nil, errors.New("the film has no such picture")
	}
	c := d.show[n]
	have := func() *yuv {
		for i, at := range d.refAt {
			if at == c {
				return d.ref[i]
			}
		}
		if d.bAt == c {
			return d.b
		}
		return nil
	}
	if f := have(); f != nil {
		return f, nil
	}
	// Where decoding can start: at a whole picture. The ones shown before it need
	// the group before as well.
	from, whole := c, d.pics[c].kind == 3
	for from > 0 && d.pics[from].kind != 1 {
		from--
	}
	if whole {
		refs := 0
		for i := from; i < c; i++ {
			if d.pics[i].kind != 3 {
				refs++
			}
		}
		if refs < 2 && from > 0 {
			for from--; from > 0 && d.pics[from].kind != 1; {
				from--
			}
		}
	}
	if d.next > c || d.next < from {
		d.next = from
		d.refAt, d.bAt = [2]int{-1, -1}, -1
	}
	for ; d.next <= c; d.next++ {
		if p := d.pics[d.next]; p.kind == 3 && d.next != c {
			continue
		}
		d.decode(d.next)
	}
	return have(), nil
}

func (d *Video) decode(n int) {
	p := d.pics[n]
	r := vidBits{d.es, p.at*8 + 29}
	t := vidSlice{d: d, kind: p.kind, head: &d.heads[p.head]}
	if p.kind >= 2 {
		t.full[0], t.size[0] = r.get(1) == 1, max(0, int(r.get(3))-1)
	}
	if p.kind == 3 {
		t.full[1], t.size[1] = r.get(1) == 1, max(0, int(r.get(3))-1)
		t.out, d.bAt = d.b, n
		t.ref = [2]*yuv{d.ref[0], d.ref[1]}
	} else {
		d.ref[0], d.ref[1] = d.ref[1], d.ref[0]
		d.refAt[0], d.refAt[1] = d.refAt[1], n
		t.out = d.ref[1]
		t.ref[0] = d.ref[0]
	}
	var slices []int
	for at := nextCode(d.es[:p.end], p.at); at >= 0; at = nextCode(d.es[:p.end], at) {
		if c := d.es[at]; c >= 1 && c <= 0xaf {
			slices = append(slices, at)
		}
	}
	parallel(len(slices), func(a, b int) {
		for i := a; i < b; i++ {
			s := t
			s.r = vidBits{d.es, slices[i]*8 + 8}
			s.end = p.end * 8
			if i+1 < len(slices) {
				s.end = (slices[i+1] - 3) * 8
			}
			s.run(int(d.es[slices[i]]) - 1)
		}
	})
}

type vidBits struct {
	b  []byte
	at int // In bits.
}

func (r *vidBits) peek(n int) uint32 {
	i := r.at >> 3
	if i+8 > len(r.b) {
		return 0
	}
	return uint32(binary.BigEndian.Uint64(r.b[i:]) << (r.at & 7) >> (64 - n))
}

func (r *vidBits) get(n int) uint32 { v := r.peek(n); r.at += n; return v }

// code reads with a table of lookup. It gives -1 for a code that does not exist.
func (r *vidBits) code(t []uint16, n int) int {
	e := t[r.peek(n)]
	if e == 0 {
		return -1
	}
	r.at += int(e & 31)
	return int(e >> 5)
}

type vidSlice struct {
	d    *Video
	r    vidBits
	end  int
	kind uint8
	head *vidHead
	full [2]bool
	size [2]int
	out  *yuv
	ref  [2]*yuv
	q    int
	dc   [3]int
	mv   [2][2]int
	blk  [64]int32
	tmp  [2][384]byte
}

// run decodes a row of blocks. What cannot be read stays as it was.
func (s *vidSlice) run(row int) {
	d, r := s.d, &s.r
	s.q = int(r.get(5))
	for r.get(1) == 1 && r.at < s.end {
		r.at += 8
	}
	reset := [3]int{128 << s.head.fine, 128 << s.head.fine, 128 << s.head.fine}
	s.dc = reset
	at, first, last := row*d.mw-1, true, uint8(0)
	total := d.mw * d.mh
	for r.at < s.end && r.peek(23) != 0 {
		step := 0
		for {
			k := r.code(tabStep, 11)
			if k < 0 {
				return
			}
			if k == 34 {
				continue
			}
			if k == 33 {
				step += 33
				continue
			}
			step += k + 1
			break
		}
		if first {
			at += step
			first = false
		} else {
			for ; step > 1; step-- { // These are like the picture before.
				at++
				if at >= total {
					return
				}
				s.dc = reset
				if s.kind == 2 {
					s.mv[0] = [2]int{}
					s.predict(at, mbFwd)
				} else if s.kind == 3 {
					s.predict(at, last)
				}
			}
			at++
		}
		if at >= total {
			return
		}
		k := r.code(tabKind[s.kind], 6)
		if k < 0 {
			return
		}
		if k&mbQuant != 0 {
			s.q = int(r.get(5))
		}
		for i, bit := range [2]int{mbFwd, mbBack} {
			if k&bit == 0 {
				continue
			}
			for c := range 2 {
				m := r.code(tabMotion, 10)
				if m < 0 {
					return
				}
				if m == 0 {
					continue
				}
				neg := r.get(1) == 1
				v := m
				if s.size[i] > 0 {
					v = (m-1)<<s.size[i] + int(r.get(s.size[i])) + 1
				}
				if neg {
					v = -v
				}
				lim := 16 << s.size[i]
				v += s.mv[i][c]
				if v < -lim {
					v += 2 * lim
				} else if v >= lim {
					v -= 2 * lim
				}
				s.mv[i][c] = v
			}
		}
		if k&mbIntra != 0 {
			s.mv = [2][2]int{}
			for b := range 6 {
				if !s.whole(at, b) {
					return
				}
			}
			last = 0
			continue
		}
		s.dc = reset
		dirs := uint8(k) & (mbFwd | mbBack)
		if s.kind == 2 && dirs == 0 {
			s.mv[0] = [2]int{}
			dirs = mbFwd
		}
		s.predict(at, dirs)
		last = dirs
		if k&mbCoded == 0 {
			continue
		}
		cbp := r.code(tabCBP, 9)
		if cbp < 0 {
			return
		}
		for b := range 6 {
			if cbp&(32>>b) != 0 && !s.change(at, b) {
				return
			}
		}
	}
}

// place gives where a block of 8 pixels goes.
func (f *yuv) place(at, b int) ([]byte, int) {
	mw := f.w / 16
	x, y := at%mw, at/mw
	switch b {
	case 4:
		return f.u[y*8*(f.w/2)+x*8:], f.w / 2
	case 5:
		return f.v[y*8*(f.w/2)+x*8:], f.w / 2
	}
	return f.y[(y*16+b>>1*8)*f.w+x*16+b&1*8:], f.w
}

func clampByte(v int32) byte {
	if uint32(v) > 255 {
		if v < 0 {
			return 0
		}
		return 255
	}
	return byte(v)
}

func (s *vidSlice) whole(at, b int) bool {
	r := &s.r
	n, c := 0, 0
	if b < 4 {
		n = r.code(tabDCY, 9)
	} else {
		n, c = r.code(tabDCC, 10), b-3
	}
	if n < 0 {
		return false
	}
	if n > 0 {
		v := int(r.get(n))
		if v < 1<<(n-1) {
			v += 1 - 1<<n
		}
		s.dc[c] += v
	}
	s.blk = [64]int32{int32(s.dc[c] * 8 >> s.head.fine)}
	last, ok := s.levels(0, &s.head.intra, 0)
	if !ok {
		return false
	}
	out, w := s.out.place(at, b)
	if last == 0 {
		v := clampByte((s.blk[0] + 4) >> 3)
		for y := range 8 {
			l := out[y*w:][:8]
			for x := range l {
				l[x] = v
			}
		}
		return true
	}
	idct(&s.blk)
	for y := range 8 {
		l, v := out[y*w:][:8], s.blk[y*8:][:8]
		for x := range l {
			l[x] = clampByte(v[x])
		}
	}
	return true
}

func (s *vidSlice) change(at, b int) bool {
	s.blk = [64]int32{}
	first := -1
	if s.r.peek(1) == 1 { // The first one has a shorter code for 0, 1.
		v := int32(3 * s.q * int(s.head.inter[0]) >> 4)
		v = (v - 1) | 1
		if s.r.get(2)&1 == 1 {
			v = -v
		}
		s.blk[0] = v
		first = 0
	}
	if _, ok := s.levels(first, &s.head.inter, 1); !ok {
		return false
	}
	idct(&s.blk)
	out, w := s.out.place(at, b)
	for y := range 8 {
		l, v := out[y*w:][:8], s.blk[y*8:][:8]
		for x := range l {
			l[x] = clampByte(int32(l[x]) + v[x])
		}
	}
	return true
}

// levels reads the coefficients after the one at i. It gives the place of the last.
func (s *vidSlice) levels(i int, m *[64]uint8, add int) (int, bool) {
	r := &s.r
	for {
		v := r.peek(17)
		e := tabAC10[v>>7]
		if v>>7 < 16 {
			e = tabAC16[v>>1]
		}
		var level int
		if e.level == 0 {
			if e.n == 0 {
				return i, false
			}
			r.at += 6
			w := r.get(14)
			i += int(w>>8) + 1
			level = int(int8(w))
			if level == 0 {
				level = int(r.get(8))
			} else if level == -128 {
				level = int(r.get(8)) - 256
			}
		} else {
			r.at += int(e.n)
			if e.run == 64 {
				return i, true
			}
			i += int(e.run) + 1
			level = int(e.level)
			if v>>(17-uint(e.n))&1 == 1 {
				level = -level
			}
		}
		if i > 63 || r.at > s.end {
			return i, false
		}
		z := mpZigzag[i]
		neg := level < 0
		if neg {
			level = -level
		}
		c := ((2*level + add) * s.q * int(m[z])) >> 4
		if c > 0 {
			c = min((c-1)|1, 2047)
		}
		if neg {
			c = -c
		}
		s.blk[z] = int32(c)
	}
}

// predict copies a block of 16 pixels from other pictures.
func (s *vidSlice) predict(at int, dirs uint8) {
	mw := s.out.w / 16
	x, y := at%mw*16, at/mw*16
	n := 0
	for i, bit := range [2]uint8{mbFwd, mbBack} {
		if dirs&bit == 0 {
			continue
		}
		mx, my := s.mv[i][0], s.mv[i][1]
		if s.full[i] {
			mx, my = mx*2, my*2
		}
		copyMB(&s.tmp[n], s.ref[i], x, y, mx, my)
		n++
	}
	if n == 0 {
		return
	}
	t := &s.tmp[0]
	if n == 2 {
		for i, v := range &s.tmp[1] {
			t[i] = byte((int(t[i]) + int(v) + 1) >> 1)
		}
	}
	storeMB(s.out, x, y, t)
}

func storeMB(f *yuv, x, y int, t *[384]byte) {
	for i := range 16 {
		copy(f.y[(y+i)*f.w+x:][:16], t[i*16:])
	}
	for i := range 8 {
		copy(f.u[(y/2+i)*f.w/2+x/2:][:8], t[256+i*8:])
		copy(f.v[(y/2+i)*f.w/2+x/2:][:8], t[320+i*8:])
	}
}

// copyMB takes the 16 pixels at x, y, moved by half pixels.
func copyMB(t *[384]byte, f *yuv, x, y, mx, my int) {
	copyHalf(t[:256], 16, f.y, f.w, f.h, x*2+mx, y*2+my)
	mx, my = mx/2, my/2
	copyHalf(t[256:320], 8, f.u, f.w/2, f.h/2, x+mx, y+my)
	copyHalf(t[320:], 8, f.v, f.w/2, f.h/2, x+mx, y+my)
}

func copyHalf(t []byte, n int, p []byte, w, h, x, y int) {
	x, y = max(0, min(x, (w-n)*2)), max(0, min(y, (h-n)*2))
	hx, hy := x&1, y&1
	at := y>>1*w + x>>1
	for j := range n {
		o := t[j*n:][:n]
		a := p[at+j*w:][:n+hx]
		switch {
		case hx+hy == 0:
			copy(o, a)
		case hy == 0:
			for i := range o {
				o[i] = byte((int(a[i]) + int(a[i+1]) + 1) >> 1)
			}
		case hx == 0:
			b := p[at+(j+1)*w:][:n]
			for i := range o {
				o[i] = byte((int(a[i]) + int(b[i]) + 1) >> 1)
			}
		default:
			b := p[at+(j+1)*w:][:n+1]
			for i := range o {
				o[i] = byte((int(a[i]) + int(a[i+1]) + int(b[i]) + int(b[i+1]) + 2) >> 2)
			}
		}
	}
}

// idct turns coefficients into pixels.
func idct(b *[64]int32) {
	const w1, w2, w3, w4, w5, w6, w7 = 22725, 21407, 19266, 16383, 12873, 8867, 4520
	for i := 0; i < 64; i += 8 {
		r := (*[8]int32)(b[i:])
		if r[1]|r[2]|r[3]|r[4]|r[5]|r[6]|r[7] == 0 {
			v := r[0] << 3
			*r = [8]int32{v, v, v, v, v, v, v, v}
			continue
		}
		a := w4*r[0] + 1<<10
		a0, a1, a2, a3 := a+w2*r[2]+w4*r[4]+w6*r[6], a+w6*r[2]-w4*r[4]-w2*r[6], a-w6*r[2]-w4*r[4]+w2*r[6], a-w2*r[2]+w4*r[4]-w6*r[6]
		b0, b1 := w1*r[1]+w3*r[3]+w5*r[5]+w7*r[7], w3*r[1]-w7*r[3]-w1*r[5]-w5*r[7]
		b2, b3 := w5*r[1]-w1*r[3]+w7*r[5]+w3*r[7], w7*r[1]-w5*r[3]+w3*r[5]-w1*r[7]
		*r = [8]int32{(a0 + b0) >> 11, (a1 + b1) >> 11, (a2 + b2) >> 11, (a3 + b3) >> 11, (a3 - b3) >> 11, (a2 - b2) >> 11, (a1 - b1) >> 11, (a0 - b0) >> 11}
	}
	for i := range 8 {
		r1, r2, r3, r4, r5, r6, r7 := b[i+8], b[i+16], b[i+24], b[i+32], b[i+40], b[i+48], b[i+56]
		a := w4 * (b[i] + 32)
		a0, a1, a2, a3 := a+w2*r2+w4*r4+w6*r6, a+w6*r2-w4*r4-w2*r6, a-w6*r2-w4*r4+w2*r6, a-w2*r2+w4*r4-w6*r6
		b0, b1 := w1*r1+w3*r3+w5*r5+w7*r7, w3*r1-w7*r3-w1*r5-w5*r7
		b2, b3 := w5*r1-w1*r3+w7*r5+w3*r7, w7*r1-w5*r3+w3*r5-w1*r7
		b[i], b[i+8], b[i+16], b[i+24] = (a0+b0)>>20, (a1+b1)>>20, (a2+b2)>>20, (a3+b3)>>20
		b[i+32], b[i+40], b[i+48], b[i+56] = (a3-b3)>>20, (a2-b2)>>20, (a1-b1)>>20, (a0-b0)>>20
	}
}

// Paint writes the picture as RGB.
func (f *yuv) Paint(im *image.NRGBA) {
	W, H := im.Rect.Dx(), im.Rect.Dy()
	parallel(H, func(a, b int) {
		for y := a; y < b; y++ {
			o, l := im.Pix[y*im.Stride:][:W*4], f.y[y*f.w:]
			u, v := f.u[y/2*f.w/2:], f.v[y/2*f.w/2:]
			for x := 0; x < W; x++ {
				c, d, e := 76309*(int32(l[x])-16)+32768, int32(u[x>>1])-128, int32(v[x>>1])-128
				p := o[x*4:][:4]
				p[0] = clampByte((c + 104597*e) >> 16)
				p[1] = clampByte((c - 25675*d - 53279*e) >> 16)
				p[2] = clampByte((c + 132201*d) >> 16)
				p[3] = 255
			}
		}
	})
}
