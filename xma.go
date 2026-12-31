// SPDX-License-Identifier: LGPL-2.1-or-later
// XMA decoder, after wmaprodec.c of FFmpeg.
// Copyright (c) 2007 Baptiste Coudurier, Benjamin Larsson, Ulion
// Copyright (c) 2008 - 2011 Sascha Sommer, Benjamin Larsson

package main

import (
	"errors"
	"math"
	"math/bits"
	"math/cmplx"
	"sync"
)

const (
	xmaPacket   = 2048
	xmaFrame    = 512
	xmaMinBlock = 128
	xmaBands    = 29
	xmaLenBits  = 15
)

var errXMA = errors.New("the sound is damaged")

// ---- Bits ------------------------------------------------------------------------

type bitReader struct {
	b    []byte
	at   int
	end  int
	over bool
}

func (r *bitReader) bits(n int) uint32 {
	v := uint32(0)
	for n > 0 {
		if r.at >= r.end {
			r.over = true
			return v << n
		}
		left := 8 - r.at&7
		k := min(left, n)
		v = v<<k | uint32(r.b[r.at>>3])>>(left-k)&(1<<k-1)
		r.at += k
		n -= k
	}
	return v
}

func (r *bitReader) bit() bool { return r.bits(1) == 1 }

func (r *bitReader) large() uint32 {
	n := 8
	if r.bit() {
		n = 16
		if r.bit() {
			n = 24
			if r.bit() {
				n = 31
			}
		}
	}
	return r.bits(n)
}

// ---- Codes -------------------------------------------------------------------------

type huffman struct {
	maxBits int
	table   []uint32 // Symbol and length, for every value of the longest code.
}

func newHuffman[T uint16 | uint32](codes []T, lengths []uint8) *huffman {
	h := &huffman{}
	for _, l := range lengths {
		h.maxBits = max(h.maxBits, int(l))
	}
	h.table = make([]uint32, 1<<h.maxBits)
	for i, l := range lengths {
		if l == 0 {
			continue
		}
		first := uint32(codes[i]) << (h.maxBits - int(l))
		for k := uint32(0); k < 1<<(h.maxBits-int(l)); k++ {
			h.table[first+k] = uint32(i)<<8 | uint32(l)
		}
	}
	return h
}

func (r *bitReader) symbol(h *huffman) int {
	v, at := uint32(0), r.at
	for n := h.maxBits; n > 0; {
		left := 8 - at&7
		k := min(left, n)
		c := uint32(0)
		if at < r.end {
			c = uint32(r.b[at>>3])
		}
		v = v<<k | c>>(left-k)&(1<<k-1)
		at += k
		n -= k
	}
	e := h.table[v]
	r.at += int(e & 255)
	if r.at > r.end || e&255 == 0 {
		r.over = true
	}
	return int(e >> 8)
}

type xmaTables struct {
	sf, sfRL, vec4, vec2, vec1 *huffman
	coef                       [2]*huffman
	windows                    [3][]float32 // Of 512, 256 and 128 samples.
	mdct                       [3]*imdct
}

var xmaT xmaTables
var xmaOnce sync.Once

func xmaInit() {
	t := &xmaT
	t.sf = newHuffman(xmaScaleHuffcodes[:], xmaScaleHuffbits[:])
	t.sfRL = newHuffman(xmaScaleRlHuffcodes[:], xmaScaleRlHuffbits[:])
	t.vec4 = newHuffman(xmaVec4Huffcodes[:], xmaVec4Huffbits[:])
	t.vec2 = newHuffman(xmaVec2Huffcodes[:], xmaVec2Huffbits[:])
	t.vec1 = newHuffman(xmaVec1Huffcodes[:], xmaVec1Huffbits[:])
	t.coef[0] = newHuffman(xmaCoef0Huffcodes[:], xmaCoef0Huffbits[:])
	t.coef[1] = newHuffman(xmaCoef1Huffcodes[:], xmaCoef1Huffbits[:])
	for i := range t.windows {
		n := xmaFrame >> i
		w := make([]float32, n)
		for k := range w {
			w[k] = float32(math.Sin((float64(k) + 0.5) * math.Pi / (2 * float64(n))))
		}
		t.windows[i] = w
		t.mdct[i] = newIMDCT(n, 2/float64(n)/32768)
	}
}

// ---- Transform -----------------------------------------------------------------------

// imdct gives the middle half of the inverse transform of n numbers.
type imdct struct {
	n     int
	scale float64
	twist []complex128 // Before the Fourier transform,
	after []complex128 // and after it.
	roots []complex128
	buf   []complex128
}

func newIMDCT(n int, scale float64) *imdct {
	m := &imdct{n: n, scale: scale}
	h := n / 2
	for k := 0; k < h; k++ {
		m.twist = append(m.twist, cmplx.Rect(1, -math.Pi*(4*float64(k)+1)/(4*float64(n))))
		m.after = append(m.after, cmplx.Rect(1, -math.Pi*float64(k)/float64(n)))
		m.roots = append(m.roots, cmplx.Rect(1, -2*math.Pi*float64(k)/float64(h)))
	}
	return m
}

func (m *imdct) run(out, in []float32) {
	n, h := m.n, m.n/2
	z := make([]complex128, h)
	shift := 64 - bits.TrailingZeros(uint(h))
	for k := 0; k < h; k++ {
		z[bits.Reverse64(uint64(k))>>shift] = complex(float64(in[2*k]), float64(in[n-1-2*k])) * m.twist[k]
	}
	for size := 2; size <= h; size *= 2 {
		step := h / size
		for s := 0; s < h; s += size {
			for k := 0; k < size/2; k++ {
				a, b := z[s+k], z[s+k+size/2]*m.roots[k*step]
				z[s+k], z[s+k+size/2] = a+b, a-b
			}
		}
	}
	// This is a cosine transform of the fourth kind, backwards.
	for k := 0; k < h; k++ {
		v := z[k] * m.after[k]
		out[n-1-2*k] = float32(real(v) * m.scale)
		out[2*k] = float32(-imag(v) * m.scale)
	}
}

// ---- Decoder ---------------------------------------------------------------------------

type xmaChannel struct {
	prevLen, vecCoeffs, quant, step, maxSF int
	lens                                   []int
	cur, decoded, tableIdx, sfIdx          int
	grouped, transmit, reuse               bool
	saved                                  [2][xmaBands]int
	sf                                     *[xmaBands]int
	out                                    [xmaFrame + xmaFrame/2]float32
	at                                     int // Of the coefficients in `out`.
}

type xmaDecoder struct {
	r        *bitReader
	ch       []*xmaChannel
	sfb      [3][]int
	sfOff    [3][3][xmaBands]int
	bands    int
	table    int
	subLen   int
	escLen   int
	now      []int
	vecNum   bool
	couple   bool
	coupled  [xmaBands]bool
	tmp      [xmaFrame]float32
	frameEnd int
}

func newXMA(channels, rate int) *xmaDecoder {
	xmaOnce.Do(xmaInit)
	d := &xmaDecoder{}
	switch {
	case rate > 44100:
		rate = 48000
	case rate > 32000:
		rate = 44100
	case rate > 24000:
		rate = 32000
	default:
		rate = 24000
	}
	for i := range d.sfb {
		n := xmaFrame >> i
		l := []int{0}
		for x := 0; x < xmaBands-1 && l[len(l)-1] < n; x++ {
			o := (n*2*int(xmaCriticalFreq[x])/rate + 2) &^ 3
			if o > l[len(l)-1] {
				l = append(l, o)
			}
			if o >= n {
				break
			}
		}
		l[len(l)-1] = n
		d.sfb[i] = l
	}
	for i := range d.sfb {
		for b := 0; b+1 < len(d.sfb[i]); b++ {
			o := ((d.sfb[i][b] + d.sfb[i][b+1] - 1) << i) >> 1
			for x := range d.sfb {
				v := 0
				for d.sfb[x][v+1]<<x < o {
					v++
				}
				d.sfOff[i][x][b] = v
			}
		}
	}
	for c := 0; c < channels; c++ {
		d.ch = append(d.ch, &xmaChannel{prevLen: xmaFrame})
	}
	return d
}

func (d *xmaDecoder) tiles() error {
	r := d.r
	var have [2]int
	for _, c := range d.ch {
		c.lens = c.lens[:0]
	}
	fixed := r.bit()
	at, active := 0, len(d.ch)
	for at < xmaFrame {
		var has [2]bool
		for c := range d.ch {
			if have[c] == at {
				has[c] = fixed || active == 1 || at == xmaFrame-xmaMinBlock || r.bit()
			}
		}
		n := xmaMinBlock
		if at != xmaFrame-xmaMinBlock {
			shift := 0
			if r.bit() {
				shift = 1 + int(r.bits(1))
			}
			n = xmaFrame >> shift
		}
		at += n
		for c, ch := range d.ch {
			if has[c] {
				ch.lens = append(ch.lens, n)
				have[c] += n
				if have[c] > xmaFrame || len(ch.lens) > 32 {
					return errXMA
				}
			} else if have[c] <= at {
				if have[c] < at {
					active = 0
					at = have[c]
				}
				active++
			}
		}
		if r.over {
			return errXMA
		}
	}
	return nil
}

func (d *xmaDecoder) transform() error {
	d.couple = false
	if len(d.ch) < 2 {
		return nil
	}
	r := d.r
	if r.bit() {
		return errXMA
	}
	if len(d.now) != 2 {
		return nil
	}
	if r.bit() {
		if r.bit() {
			return errXMA
		}
		return nil
	}
	d.couple = true
	if r.bit() {
		for i := range d.coupled {
			d.coupled[i] = true
		}
		return nil
	}
	for i := 0; i < d.bands; i++ {
		d.coupled[i] = r.bit()
	}
	return nil
}

func (d *xmaDecoder) scaleFactors() error {
	r := d.r
	for _, c := range d.now {
		ch := d.ch[c]
		ch.sf = &ch.saved[1-ch.sfIdx]
		if ch.reuse {
			for b := 0; b < d.bands; b++ {
				ch.sf[b] = ch.saved[ch.sfIdx][d.sfOff[d.table][ch.tableIdx][b]]
			}
		}
		if ch.cur == 0 || r.bit() {
			if !ch.reuse {
				ch.step = int(r.bits(2)) + 1
				v := 45 / ch.step
				for b := 0; b < d.bands; b++ {
					v += r.symbol(xmaT.sf) - 60
					ch.sf[b] = v
				}
			} else {
				for i := 0; i < d.bands; i++ {
					idx := r.symbol(xmaT.sfRL)
					var skip, val int
					var plus bool
					if idx == 0 {
						code := r.bits(14)
						val, plus, skip = int(code>>6), code&1 == 1, int(code&0x3f)>>1
					} else if idx == 1 {
						break
					} else {
						skip, val = int(xmaScaleRlRun[idx]), int(xmaScaleRlLevel[idx])
						plus = r.bit()
					}
					i += skip
					if i >= d.bands || r.over {
						return errXMA
					}
					if !plus {
						val = -val
					}
					ch.sf[i] += val
				}
			}
			ch.sfIdx = 1 - ch.sfIdx
			ch.tableIdx = d.table
			ch.reuse = true
		}
		ch.maxSF = ch.sf[0]
		for b := 1; b < d.bands; b++ {
			ch.maxSF = max(ch.maxSF, ch.sf[b])
		}
	}
	return nil
}

func (d *xmaDecoder) coefficients(ch *xmaChannel) error {
	r := d.r
	out := ch.out[ch.at : ch.at+d.subLen]
	run, level, vlc := xmaCoef0Run[:], xmaCoef0Level[:], xmaT.coef[0]
	if r.bit() {
		run, level, vlc = xmaCoef1Run[:], xmaCoef1Level[:], xmaT.coef[1]
	}
	cur, zeros, rl := 0, 0, false
	for (d.vecNum || !rl) && cur+3 < ch.vecCoeffs {
		var v [4]uint32
		if i := r.symbol(xmaT.vec4); i == len(xmaVec4Huffbits)-1 {
			for k := 0; k < 4; k += 2 {
				if i := r.symbol(xmaT.vec2); i == len(xmaVec2Huffbits)-1 {
					for j := 0; j < 2; j++ {
						v[k+j] = uint32(r.symbol(xmaT.vec1))
						if v[k+j] == uint32(len(xmaVec1Huffbits)-1) {
							v[k+j] += r.large()
						}
					}
				} else {
					v[k], v[k+1] = uint32(xmaSymbolToVec2[i]>>4), uint32(xmaSymbolToVec2[i]&15)
				}
			}
		} else {
			s := uint32(xmaSymbolToVec4[i])
			v = [4]uint32{s >> 12, s >> 8 & 15, s >> 4 & 15, s & 15}
		}
		if r.over {
			return errXMA
		}
		for _, x := range v {
			out[cur] = 0
			if x != 0 {
				out[cur] = float32(x)
				if !r.bit() {
					out[cur] = -out[cur]
				}
				zeros = 0
			} else {
				zeros++
				rl = rl || zeros > d.subLen>>8
			}
			cur++
		}
	}
	if cur >= d.subLen {
		return nil
	}
	for i := cur; i < d.subLen; i++ {
		out[i] = 0
	}
	for ; cur < d.subLen; cur++ {
		code := r.symbol(vlc)
		if r.over {
			return errXMA
		}
		v := float32(0)
		if code == 1 {
			break
		} else if code > 1 {
			cur += int(run[code])
			v = level[code]
		} else {
			v = float32(r.large())
			if r.bit() {
				if r.bit() {
					if r.bit() {
						return errXMA
					}
					cur += int(r.bits(d.escLen)) + 4
				} else {
					cur += int(r.bits(2)) + 1
				}
			}
		}
		if !r.bit() {
			v = -v
		}
		out[cur&(d.subLen-1)] = v
	}
	if cur > d.subLen {
		return errXMA
	}
	return nil
}

func (d *xmaDecoder) subframe() (done bool, err error) {
	r := d.r
	at, n := xmaFrame, xmaFrame
	for _, c := range d.ch {
		if at > c.decoded {
			at = c.decoded
			if c.cur >= len(c.lens) {
				return false, errXMA
			}
			n = c.lens[c.cur]
		}
	}
	d.now = d.now[:0]
	left := 0
	for i, c := range d.ch {
		if at == c.decoded && c.cur < len(c.lens) && n == c.lens[c.cur] {
			c.decoded += n
			c.at = at + xmaFrame/2
			d.now = append(d.now, i)
		}
		left += xmaFrame - c.decoded
	}
	d.table = bits.TrailingZeros(uint(xmaFrame / n))
	d.bands = len(d.sfb[d.table]) - 1
	d.subLen = n
	d.escLen = bits.Len(uint(n - 1))
	if r.bit() {
		fill := int(r.bits(2))
		if fill == 0 {
			fill = int(r.bits(int(r.bits(4)))) + 1
		}
		r.at += fill
	}
	if r.bit() || r.at > r.end {
		return false, errXMA
	}
	if err := d.transform(); err != nil {
		return false, err
	}
	any := false
	for _, c := range d.now {
		d.ch[c].transmit = r.bit()
		any = any || d.ch[c].transmit
	}
	if any {
		quant := 90
		d.vecNum = r.bit()
		for _, c := range d.now {
			d.ch[c].vecCoeffs = n
			if d.vecNum {
				d.ch[c].vecCoeffs = int(r.bits(bits.Len(uint((n+3)/4)))) << 2
				if d.ch[c].vecCoeffs > n {
					return false, errXMA
				}
			}
		}
		step := int(int32(r.bits(6)<<26) >> 26)
		quant += step
		if step == -32 || step == 31 {
			q, s := 0, 0
			for r.at+5 < d.frameEnd {
				if s = int(r.bits(5)); s != 31 {
					break
				}
				q += 31
			}
			if step == 31 {
				quant += q + s
			} else {
				quant -= q + s
			}
		}
		if len(d.now) == 1 {
			d.ch[d.now[0]].quant = quant
		} else {
			m := int(r.bits(3))
			for _, c := range d.now {
				d.ch[c].quant = quant
				if r.bit() {
					d.ch[c].quant += int(r.bits(m)) + 1
				}
			}
		}
		if err := d.scaleFactors(); err != nil {
			return false, err
		}
	}
	for _, c := range d.now {
		ch := d.ch[c]
		if ch.transmit && r.at < d.frameEnd {
			if err := d.coefficients(ch); err != nil {
				return false, err
			}
		} else {
			for i := 0; i < n; i++ {
				ch.out[ch.at+i] = 0
			}
		}
	}
	if any {
		sfb := d.sfb[d.table]
		if d.couple {
			a, b := d.ch[0], d.ch[1]
			for k := 0; k < d.bands; k++ {
				for i := sfb[k]; i < sfb[k+1]; i++ {
					x, y := &a.out[a.at+i], &b.out[b.at+i]
					if d.coupled[k] {
						*x, *y = *x-*y, *x+*y
					} else {
						*x, *y = *x*(181.0/128), *y*(181.0/128)
					}
				}
			}
		}
		for _, c := range d.now {
			ch := d.ch[c]
			co := ch.out[ch.at : ch.at+n]
			for b := 0; b < d.bands; b++ {
				e := ch.quant - (ch.maxSF-ch.sf[b])*ch.step
				q := float32(math.Pow(10, float64(e)/20))
				for i := sfb[b]; i < sfb[b+1]; i++ {
					d.tmp[i] = co[i] * q
				}
			}
			xmaT.mdct[d.table].run(co, d.tmp[:n])
		}
	}
	for _, c := range d.now {
		ch := d.ch[c]
		win := ch.prevLen
		start := ch.at - win/2
		if n < win {
			start += (win - n) / 2
			win = n
		}
		w := xmaT.windows[bits.TrailingZeros(uint(xmaFrame/win))]
		s := ch.out[start : start+win]
		for i, j := 0, win-1; i < j; i, j = i+1, j-1 {
			a, b := s[i], s[j]
			s[i], s[j] = a*w[win/2+win/2-1-i]-b*w[i], a*w[i]+b*w[win/2+win/2-1-i]
		}
		ch.prevLen = n
		ch.cur++
	}
	return left == 0, nil
}

func (d *xmaDecoder) frame(out [][]float32) error {
	r := d.r
	if err := d.tiles(); err != nil {
		return err
	}
	if len(d.ch) > 1 && r.bit() && r.bit() {
		r.bits(4 * len(d.ch) * len(d.ch))
	}
	r.bits(8) // The gain, which is not used.
	if r.bit() {
		if r.bit() {
			r.bits(10)
		}
		if r.bit() {
			r.bits(10)
		}
	}
	for _, c := range d.ch {
		c.decoded, c.cur, c.reuse = 0, 0, false
	}
	for done := false; !done; {
		var err error
		if done, err = d.subframe(); err != nil {
			return err
		}
	}
	for i, c := range d.ch {
		out[i] = append(out[i], c.out[:xmaFrame]...)
		copy(c.out[:xmaFrame/2], c.out[xmaFrame:])
	}
	return nil
}

// DecodeXMA decodes packets of one stream with one or two channels.
func DecodeXMA(data []byte, channels, rate, samples int) (out [][]float32, err error) {
	if channels < 1 || channels > 2 {
		return nil, errors.New("this number of channels is not supported")
	}
	d := newXMA(channels, rate)
	out = make([][]float32, channels)
	// The content of the packets, one after the other.
	body := make([]byte, 0, len(data))
	var first []int
	for at := 0; at+xmaPacket <= len(data); at += xmaPacket {
		h := be.Uint32(data[at:])
		first = append(first, len(body)*8+int(h>>11&0x7fff))
		body = append(body, data[at+4:at+xmaPacket]...)
	}
	size := (xmaPacket - 4) * 8
	lost := 0
	for i, at := range first {
		end := (i + 1) * size
		for at < end {
			r := &bitReader{b: body, at: at, end: len(body) * 8}
			n := int(r.bits(xmaLenBits))
			if n <= xmaLenBits || n == 0x7fff || at+n > r.end {
				break
			}
			r.end = at + n
			d.r, d.frameEnd = r, at+n
			if e := d.frame(out); e != nil {
				lost++
				for c := range out {
					have := len(out[0]) / xmaFrame * xmaFrame
					out[c] = append(out[c][:have], make([]float32, xmaFrame)...)
				}
				if lost > 20 && lost*4 > len(out[0])/xmaFrame {
					return nil, errXMA
				}
			}
			at += n
			last := bitReader{b: body, at: at - 1, end: at}
			if !last.bit() {
				break
			}
		}
	}
	const delay = xmaFrame + 64 // Of every encoder.
	for c := range out {
		if len(out[c]) > 2*delay {
			out[c] = out[c][delay:]
		}
		if samples > 0 && len(out[c]) > samples {
			out[c] = out[c][:samples]
		}
	}
	if len(out[0]) == 0 {
		return nil, errXMA
	}
	return out, nil
}
