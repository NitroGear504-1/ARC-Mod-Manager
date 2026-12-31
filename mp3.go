// SPDX-License-Identifier: LGPL-2.1-or-later
// MP3 decoder for MPEG-1 layer 3, which is all that the game uses. The tables and
// parts of the logic are from FFmpeg. Copyright (c) 2002 Fabrice Bellard

package main

import (
	"errors"
	"math"
	"sync"
)

type mp3Granule struct {
	size, bigValues, gain, compress  int
	block, tables                    [3]int
	kind, region0, region1           int
	mixed, preflag, scale2, quadType bool
	sub                              [3]int
	long, short                      int // Bands of each kind.
	sf                               [40]int
	x                                [576]float32
	last                             int // Values from here on are 0.
}

type mp3Tables struct {
	huff   [16]*huffman
	quad   [2]*huffman
	pow43  [8207]float32
	cs, ca [8]float32
	win    [4][36]float32
	cos36  [36][18]float32
	cos12  [12][6]float32
	cos64  [64][32]float32
	synth  [512]float32
}

var mp3T mp3Tables
var mp3Once sync.Once

func mp3Init() {
	t := &mp3T
	at := 0
	for i, n := range mp3HuffSizes {
		h := &huffman{}
		lens := mp3HuffLens[at : at+n]
		for _, l := range lens {
			h.maxBits = max(h.maxBits, int(l))
		}
		h.table = make([]uint32, 1<<h.maxBits)
		code := 0
		for k, l := range lens {
			for c := 0; c < 1<<(h.maxBits-int(l)); c++ {
				h.table[code] = uint32(mp3HuffSyms[at+k])<<8 | uint32(l)
				code++
			}
		}
		t.huff[i+1] = h
		at += n
	}
	for i := range t.quad {
		t.quad[i] = newHuffman(mp3QuadCodes[16*i:16*i+16], mp3QuadBits[16*i:16*i+16])
	}
	for i := range t.pow43 {
		t.pow43[i] = float32(math.Pow(float64(i), 4.0/3))
	}
	for i, c := range []float64{-0.6, -0.535, -0.33, -0.185, -0.095, -0.041, -0.0142, -0.0037} {
		t.cs[i], t.ca[i] = float32(1/math.Sqrt(1+c*c)), float32(c/math.Sqrt(1+c*c))
	}
	for i := 0; i < 36; i++ {
		s := math.Sin(math.Pi / 36 * (float64(i) + 0.5))
		t.win[0][i] = float32(s)
		switch {
		case i < 18:
			t.win[1][i] = float32(s)
		case i < 24:
			t.win[1][i] = 1
		case i < 30:
			t.win[1][i] = float32(math.Sin(math.Pi / 12 * (float64(i-18) + 0.5)))
		}
		t.win[3][35-i] = t.win[1][i]
		for k := 0; k < 18; k++ {
			t.cos36[i][k] = float32(math.Cos(math.Pi / 72 * float64((2*i+1+18)*(2*k+1))))
		}
	}
	for i := 0; i < 36; i++ {
		t.win[3][35-i] = t.win[1][i]
	}
	for i := 0; i < 12; i++ {
		t.win[2][i] = float32(math.Sin(math.Pi / 12 * (float64(i) + 0.5)))
		for k := 0; k < 6; k++ {
			t.cos12[i][k] = float32(math.Cos(math.Pi / 24 * float64((2*i+1+6)*(2*k+1))))
		}
	}
	for i := 0; i < 64; i++ {
		for k := 0; k < 32; k++ {
			t.cos64[i][k] = float32(math.Cos(math.Pi / 64 * float64((16+i)*(2*k+1))))
		}
	}
	for i, v := range mp3Window {
		f := float32(v) / 65536
		t.synth[i] = f
		if i&63 != 0 {
			f = -f
		}
		if i != 0 {
			t.synth[512-i] = f
		}
	}
}

type mp3Decoder struct {
	res   []byte // Data of the last frames, which later ones go back to.
	gr    [2][2]mp3Granule
	over  [2][576]float32
	v     [2][1024]float32
	vAt   [2]int
	rate  int
	bands [23]int
}

func (g *mp3Granule) side(r *bitReader, d *mp3Decoder) bool {
	g.size = int(r.bits(12))
	g.bigValues = int(r.bits(9)) * 2
	g.gain = int(r.bits(8))
	g.compress = int(r.bits(4))
	g.kind, g.mixed, g.sub = 0, false, [3]int{}
	if r.bit() {
		g.kind = int(r.bits(2))
		g.mixed = r.bit()
		g.tables = [3]int{int(r.bits(5)), int(r.bits(5)), 0}
		for i := range g.sub {
			g.sub[i] = int(r.bits(3))
		}
		if g.kind == 0 {
			return false
		}
		g.region0, g.region1 = 36, 576
	} else {
		for i := range g.tables {
			g.tables[i] = int(r.bits(5))
		}
		a, b := int(r.bits(4)), int(r.bits(3))
		g.region0, g.region1 = d.bands[min(a+1, 22)], d.bands[min(a+b+2, 22)]
	}
	g.long, g.short = 22, 13
	if g.kind == 2 {
		g.long, g.short = 0, 0
		if g.mixed {
			g.long, g.short = 8, 3
		}
	}
	g.preflag, g.scale2, g.quadType = r.bit(), r.bit(), r.bit()
	return g.bigValues <= 576
}

func (d *mp3Decoder) scale(r *bitReader, g, first *mp3Granule, share int) {
	a, b := mp3Slen[g.compress], mp3Slen[16+g.compress]
	j := 0
	put := func(n, bits int) {
		for ; n > 0; n-- {
			g.sf[j] = int(r.bits(bits))
			j++
		}
	}
	if g.kind == 2 {
		n := 18
		if g.mixed {
			n = 17
		}
		put(n, a)
		put(18, b)
		put(3, 0)
		return
	}
	for k := 0; k < 4; k++ {
		n, bits := 5, b
		if k == 0 {
			n = 6
		}
		if k < 2 {
			bits = a
		}
		if share&(8>>k) == 0 {
			put(n, bits)
		} else {
			copy(g.sf[j:j+n], first.sf[j:j+n])
			j += n
		}
	}
	g.sf[j] = 0
}

func (d *mp3Decoder) values(r *bitReader, g *mp3Granule, end int) {
	// How loud each value is.
	var loud [576]float32
	at := 0
	mul := 2
	if g.scale2 {
		mul = 4
	}
	fill := func(n, e int) {
		f := float32(math.Exp2(float64(e) / 4))
		for ; n > 0 && at < 576; n-- {
			loud[at] = f
			at++
		}
	}
	for i := 0; i < g.long; i++ {
		s := g.sf[i]
		if g.preflag {
			s += mp3Pretab[22+i]
		}
		fill(mp3Long[22*d.rate+i], g.gain-210-s*mul)
	}
	k := g.long
	for i := g.short; i < 13; i++ {
		for l := 0; l < 3; l++ {
			fill(mp3Short[13*d.rate+i], g.gain-210-8*g.sub[l]-g.sf[k]*mul)
			k++
		}
	}
	x := 0
	one := func(v, linbits int) float32 {
		if v == 15 && linbits > 0 {
			v += int(r.bits(linbits))
		}
		if v == 0 {
			return 0
		}
		f := mp3T.pow43[min(v, len(mp3T.pow43)-1)]
		if r.bit() {
			return -f
		}
		return f
	}
	for x < g.bigValues && r.at < end {
		t := g.tables[2]
		if x < g.region0 {
			t = g.tables[0]
		} else if x < g.region1 {
			t = g.tables[1]
		}
		h, lin := mp3T.huff[mp3HuffData[2*t]], int(mp3HuffData[2*t+1])
		if h == nil {
			g.x[x], g.x[x+1] = 0, 0
			x += 2
			continue
		}
		s := r.symbol(h)
		g.x[x] = one(s>>4, lin) * loud[x]
		g.x[x+1] = one(s&15, lin) * loud[x+1]
		x += 2
	}
	q := mp3T.quad[0]
	if g.quadType {
		q = mp3T.quad[1]
	}
	for x <= 572 && r.at < end {
		s := r.symbol(q)
		if r.at > end {
			break
		}
		for k := 0; k < 4; k++ {
			f := float32(0)
			if s&(8>>k) != 0 {
				f = loud[x+k]
				if r.bit() {
					f = -f
				}
			}
			g.x[x+k] = f
		}
		x += 4
		if r.at > end {
			x -= 4
			break
		}
	}
	g.last = x
	for ; x < 576; x++ {
		g.x[x] = 0
	}
}

func (d *mp3Decoder) stereo(a, b *mp3Granule, ext int) {
	ms := func(from, to int) {
		if ext&2 == 0 {
			return
		}
		for i := from; i < to; i++ {
			x, y := a.x[i], b.x[i]
			a.x[i], b.x[i] = (x+y)*math.Sqrt2/2, (x-y)*math.Sqrt2/2
		}
	}
	if ext&1 == 0 {
		ms(0, 576)
		return
	}
	band := func(from, n, sf int, found *bool) {
		if !*found {
			for i := from; i < from+n; i++ {
				*found = *found || b.x[i] != 0
			}
		}
		if *found || sf >= 7 {
			ms(from, from+n)
			return
		}
		v := float32(1)
		if sf < 6 {
			t := math.Tan(float64(sf) * math.Pi / 12)
			v = float32(t / (1 + t))
		}
		for i := from; i < from+n; i++ {
			a.x[i], b.x[i] = a.x[i]*v, a.x[i]*(1-v)
		}
	}
	at := 576
	var found [3]bool
	k := (13-b.short)*3 + b.long - 3
	for i := 12; i >= b.short; i-- {
		if i != 11 {
			k -= 3
		}
		n := mp3Short[13*d.rate+i]
		for l := 2; l >= 0; l-- {
			at -= n
			band(at, n, b.sf[k+l], &found[l])
		}
	}
	any := found[0] || found[1] || found[2]
	for i := b.long - 1; i >= 0; i-- {
		n := mp3Long[22*d.rate+i]
		at -= n
		band(at, n, b.sf[min(i, 20)], &any)
	}
}

func (d *mp3Decoder) finish(c int, g *mp3Granule, out []float32) {
	t := &mp3T
	if g.kind == 2 {
		// The three short blocks take turns.
		at := 0
		if g.mixed {
			at = 36
		}
		var tmp [576]float32
		for i := g.short; i < 13; i++ {
			n := mp3Short[13*d.rate+i]
			for k := 0; k < n; k++ {
				for l := 0; l < 3; l++ {
					tmp[3*k+l] = g.x[at+l*n+k]
				}
			}
			copy(g.x[at:at+3*n], tmp[:3*n])
			at += 3 * n
		}
	}
	if g.kind != 2 || g.mixed {
		n := 32
		if g.kind == 2 {
			n = 2
		}
		for s := 1; s < n; s++ {
			for i := 0; i < 8; i++ {
				x, y := g.x[18*s-1-i], g.x[18*s+i]
				g.x[18*s-1-i], g.x[18*s+i] = x*t.cs[i]-y*t.ca[i], y*t.cs[i]+x*t.ca[i]
			}
		}
	}
	var sub [18][32]float32
	for s := 0; s < 32; s++ {
		in := g.x[18*s : 18*s+18]
		var o [36]float32
		kind := g.kind
		if g.mixed && s < 2 {
			kind = 0
		}
		zero := true
		for _, v := range in {
			if v != 0 {
				zero = false
				break
			}
		}
		if zero {
		} else if kind == 2 {
			for l := 0; l < 3; l++ {
				for i := 0; i < 12; i++ {
					v := float32(0)
					for k := 0; k < 6; k++ {
						v += in[3*k+l] * t.cos12[i][k]
					}
					o[6+6*l+i] += v * t.win[2][i]
				}
			}
		} else {
			for i := range o {
				v := float32(0)
				for k, x := range in {
					v += x * t.cos36[i][k]
				}
				o[i] = v * t.win[kind][i]
			}
		}
		for i := 0; i < 18; i++ {
			v := o[i] + d.over[c][18*s+i]
			d.over[c][18*s+i] = o[18+i]
			if s&i&1 == 1 {
				v = -v
			}
			sub[i][s] = v
		}
	}
	for i := range sub {
		d.vAt[c] = (d.vAt[c] - 64) & 1023
		v := d.v[c][d.vAt[c]:]
		for k := 0; k < 64; k++ {
			f := float32(0)
			cos := &t.cos64[k]
			for s, x := range sub[i] {
				f += cos[s] * x
			}
			v[k] = f
		}
		for k := 0; k < 32; k++ {
			f := float32(0)
			for j := 0; j < 8; j++ {
				f += d.v[c][(d.vAt[c]+128*j+k)&1023]*t.synth[64*j+k] + d.v[c][(d.vAt[c]+128*j+96+k)&1023]*t.synth[64*j+32+k]
			}
			out[32*i+k] = f
		}
	}
}

func (d *mp3Decoder) frame(b []byte, channels int, out [][]float32) {
	head := be.Uint32(b)
	d.rate = int(head >> 10 & 3)
	for i, at := 0, 0; i < 23; i++ {
		d.bands[i] = at
		if i < 22 {
			at += mp3Long[22*d.rate+i]
		}
	}
	ext := 0
	if head>>6&3 == 1 {
		ext = int(head >> 4 & 3)
	}
	at := 4
	if head>>16&1 == 0 {
		at += 2
	}
	sideSize := 32
	if channels == 1 {
		sideSize = 17
	}
	if at+sideSize > len(b) {
		return
	}
	r := &bitReader{b: b, at: at * 8, end: len(b) * 8}
	back := int(r.bits(9))
	r.bits(5 - 2*(channels-1))
	var share [2]int
	for c := 0; c < channels; c++ {
		share[c] = int(r.bits(4))
	}
	ok := true
	for g := range d.gr {
		for c := 0; c < channels; c++ {
			ok = d.gr[g][c].side(r, d) && ok
		}
	}
	have := len(d.res)
	d.res = append(d.res, b[at+sideSize:]...)
	ok = ok && back <= have
	m := &bitReader{b: d.res, at: (have - back) * 8, end: len(d.res) * 8}
	for g := range d.gr {
		if !ok {
			break
		}
		for c := 0; c < channels; c++ {
			x := &d.gr[g][c]
			end := min(m.at+x.size, m.end)
			s := 0
			if g == 1 {
				s = share[c]
			}
			d.scale(m, x, &d.gr[0][c], s)
			d.values(m, x, end)
			m.at = end
		}
		if channels == 2 && ext != 0 {
			d.stereo(&d.gr[g][0], &d.gr[g][1], ext)
		}
		for c := 0; c < channels; c++ {
			d.finish(c, &d.gr[g][c], out[c][576*g:576*g+576])
		}
	}
	if n := len(d.res); n > 511 {
		d.res = append(d.res[:0], d.res[n-511:]...)
	}
}

// DecodeMP3 decodes frames that follow each other.
func DecodeMP3(b []byte) (out [][]float32, rate int, err error) {
	mp3Once.Do(mp3Init)
	d := &mp3Decoder{}
	ch := 0
	for at := 0; at < len(b); {
		f, ok := mp3Header(b[at:])
		if !ok || f.samples != 1152 || ch != 0 && f.channels != ch || at+f.size > len(b) {
			at++
			continue
		}
		if ch == 0 {
			ch, rate = f.channels, f.rate
			out = make([][]float32, ch)
		}
		var part [2][]float32
		for c := range out {
			out[c] = append(out[c], make([]float32, 1152)...)
			part[c] = out[c][len(out[c])-1152:]
		}
		d.frame(b[at:at+f.size], ch, part[:ch])
		at += f.size
	}
	if ch == 0 {
		return nil, 0, errors.New("the sound is damaged")
	}
	return out, rate, nil
}
