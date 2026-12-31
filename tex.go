// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"math"
	"math/bits"
	"runtime"
	"sync"
)

// ---- LZF, the compression of textures ----------------------------------------

func lzfUnpack(in []byte, size int) ([]byte, error) {
	bad := errors.New("the texture data is damaged")
	out := make([]byte, 0, size)
	for i := 0; i < len(in); {
		c := int(in[i])
		i++
		if c < 32 {
			if i+c+1 > len(in) {
				return nil, bad
			}
			out = append(out, in[i:i+c+1]...)
			i += c + 1
			continue
		}
		n := c >> 5
		if n == 7 {
			if i >= len(in) {
				return nil, bad
			}
			n += int(in[i])
			i++
		}
		if i >= len(in) {
			return nil, bad
		}
		from := len(out) - ((c&31)<<8 + int(in[i]) + 1)
		i++
		if from < 0 || len(out)+n+2 > size {
			return nil, bad
		}
		for k := 0; k < n+2; k++ {
			out = append(out, out[from+k])
		}
	}
	if len(out) != size {
		return nil, bad
	}
	return out, nil
}

func lzfPack(in []byte) []byte {
	last := make([]int32, 1<<16)
	key := func(i int) uint32 {
		v := uint32(in[i])<<16 | uint32(in[i+1])<<8 | uint32(in[i+2])
		return (v * 0x9E3779B1) >> 16
	}
	out := make([]byte, 0, len(in)/2+64)
	lit := 0
	flush := func(end int) {
		for lit < end {
			n := min(32, end-lit)
			out = append(out, byte(n-1))
			out = append(out, in[lit:lit+n]...)
			lit += n
		}
	}
	i := 0
	for i+2 < len(in) {
		k := key(i)
		from := int(last[k]) - 1
		last[k] = int32(i + 1)
		if from < 0 || i-from > 8192 || in[from] != in[i] || in[from+1] != in[i+1] || in[from+2] != in[i+2] {
			i++
			continue
		}
		n := 3
		for n < 264 && i+n < len(in) && in[from+n] == in[i+n] {
			n++
		}
		flush(i)
		d, c := i-from-1, n-2
		if c < 7 {
			out = append(out, byte(c<<5|d>>8))
		} else {
			out = append(out, byte(7<<5|d>>8), byte(c-7))
		}
		out = append(out, byte(d))
		for j := i + 1; j < min(i+n, len(in)-2); j++ {
			last[key(j)] = int32(j + 1)
		}
		i += n
		lit = i
	}
	flush(len(in))
	return out
}

// ---- Layout --------------------------------------------------------------------

type texFormat struct {
	name         string
	block, bytes int
}

var texFormats = map[int]texFormat{
	0: {"DXT1", 4, 8}, 1: {"DXT3", 4, 16}, 2: {"DXT3A", 4, 8}, 3: {"DXT5", 4, 16}, 6: {"DXN", 4, 16},
	7: {"RGB565", 1, 2}, 14: {"ARGB8888", 1, 4}, 16: {"XRGB8888", 1, 4}, 18: {"ABGR8888", 1, 4},
}

func blocks(size, block int) int { return (size + block - 1) / block }

// tiled is where the console keeps block x, y of a texture `pitch` blocks wide.
func tiled(x, y, pitch, lb uint32) int {
	macro := ((x >> 5) + (y>>5)*(((pitch+31)&^31)>>5)) << (lb + 7)
	micro := ((x & 7) + ((y & 6) << 2)) << lb
	o := macro + ((micro &^ 15) << 1) + (micro & 15) + ((y & 8) << (3 + lb)) + ((y & 1) << 4)
	return int(((o &^ 0x1FF) << 3) + ((o & 0x1C0) << 2) + (o & 0x3F) + ((y & 16) << 7) +
		(((((y & 8) >> 2) + (x >> 3)) & 3) << 6))
}

type texLevel struct {
	W, H             int
	at, x, y, pitch  int
	blocksW, blocksH int
}

func log2ceil(v int) int { return bits.Len(uint(max(v, 1) - 1)) }

func texLevels(f texFormat, w, h, n int) ([]texLevel, int) {
	lw, lh := log2ceil(w), log2ceil(h)
	base := max(0, min(lw, lh)-4)
	at, tail, tailPitch := 0, -1, 0
	var out []texLevel
	for m := 0; m < n; m++ {
		W, H := w, h
		if m > 0 {
			W, H = max(1, 1<<lw>>m), max(1, 1<<lh>>m)
		}
		l := texLevel{W: W, H: H, blocksW: blocks(W, f.block), blocksH: blocks(H, f.block)}
		pitch := (l.blocksW + 31) &^ 31
		size := (pitch*((l.blocksH+31)&^31)*f.bytes + 4095) &^ 4095
		if n > 1 && min(lw, lh) <= 4+m {
			// The small levels share one tile.
			x, y, k := 0, 0, m-base
			switch {
			case k < 3 && lw > lh:
				y = 16 >> k
			case k < 3:
				x = 16 >> k
			case lw > lh:
				x = 1 << (lw - base) >> (k - 2)
			default:
				y = 1 << (lh - base) >> (k - 2)
			}
			if tail < 0 {
				tail, tailPitch = at, pitch
				at += size
			}
			l.at, l.pitch, l.x, l.y = tail, tailPitch, x/f.block, y/f.block
		} else {
			l.at, l.pitch = at, pitch
			at += size
		}
		out = append(out, l)
	}
	return out, at
}

func log2bytes(f texFormat) uint32 { return uint32(bits.TrailingZeros(uint(f.bytes))) }

// untile gives the blocks of a level in rows, with the byte order of a PC.
func untile(f texFormat, data []byte, l texLevel) ([]byte, error) {
	out := make([]byte, l.blocksW*l.blocksH*f.bytes)
	lb := log2bytes(f)
	for y := 0; y < l.blocksH; y++ {
		for x := 0; x < l.blocksW; x++ {
			from := l.at + tiled(uint32(x+l.x), uint32(y+l.y), uint32(l.pitch), lb)
			if from+f.bytes > len(data) {
				return nil, errors.New("the texture has an unknown layout")
			}
			to := out[(y*l.blocksW+x)*f.bytes:]
			if f.bytes == 4 {
				copy(to[:4], data[from:from+4])
				continue
			}
			for k := 0; k < f.bytes; k++ {
				to[k] = data[from+k^1]
			}
		}
	}
	return out, nil
}

func tile(f texFormat, out, from []byte, l texLevel) {
	lb := log2bytes(f)
	for y := 0; y < l.blocksH; y++ {
		for x := 0; x < l.blocksW; x++ {
			to := l.at + tiled(uint32(x+l.x), uint32(y+l.y), uint32(l.pitch), lb)
			b := from[(y*l.blocksW+x)*f.bytes:]
			if f.bytes == 4 {
				copy(out[to:to+4], b[:4])
				continue
			}
			for k := 0; k < f.bytes; k++ {
				out[to+k^1] = b[k]
			}
		}
	}
}

// ---- Pixels ----------------------------------------------------------------------

func rgb565(c uint32) [3]int {
	r, g, b := int(c>>11), int(c>>5&63), int(c&31)
	return [3]int{r<<3 | r>>2, g<<2 | g>>4, b<<3 | b>>2}
}

func decodeColor(b []byte, four bool, out *[16][4]uint8) {
	c0, c1 := uint32(le.Uint16(b)), uint32(le.Uint16(b[2:]))
	p0, p1 := rgb565(c0), rgb565(c1)
	var pal [4][4]uint8
	for k := 0; k < 3; k++ {
		pal[0][k], pal[1][k] = uint8(p0[k]), uint8(p1[k])
		if four || c0 > c1 {
			pal[2][k], pal[3][k] = uint8((2*p0[k]+p1[k])/3), uint8((p0[k]+2*p1[k])/3)
		} else {
			pal[2][k] = uint8((p0[k] + p1[k]) / 2)
		}
	}
	pal[0][3], pal[1][3], pal[2][3], pal[3][3] = 255, 255, 255, 255
	if !four && c0 <= c1 {
		pal[3][3] = 0
	}
	v := le.Uint32(b[4:])
	for i := range out {
		out[i] = pal[v>>(2*i)&3]
	}
}

func channelSteps(a, b int) [8]uint8 {
	s := [8]uint8{uint8(a), uint8(b)}
	if a > b {
		for k := 1; k < 7; k++ {
			s[k+1] = uint8(((7-k)*a + k*b) / 7)
		}
	} else {
		for k := 1; k < 5; k++ {
			s[k+1] = uint8(((5-k)*a + k*b) / 5)
		}
		s[7] = 255
	}
	return s
}

func decodeChannel(b []byte) (out [16]uint8) {
	s := channelSteps(int(b[0]), int(b[1]))
	v := uint64(b[2]) | uint64(b[3])<<8 | uint64(b[4])<<16 | uint64(b[5])<<24 | uint64(b[6])<<32 | uint64(b[7])<<40
	for i := range out {
		out[i] = s[v>>(3*i)&7]
	}
	return
}

// decodePixels turns the blocks of a level into an image.
func decodePixels(id int, data []byte, w, h int) *image.NRGBA {
	f := texFormats[id]
	im := image.NewNRGBA(image.Rect(0, 0, w, h))
	bw := blocks(w, f.block)
	if f.block == 1 {
		for i := 0; i < w*h; i++ {
			p := im.Pix[4*i:]
			b := data[i*f.bytes:]
			switch id {
			case 7:
				c := rgb565(uint32(le.Uint16(b)))
				p[0], p[1], p[2], p[3] = uint8(c[0]), uint8(c[1]), uint8(c[2]), 255
			case 14:
				p[0], p[1], p[2], p[3] = b[1], b[2], b[3], b[0]
			case 16:
				p[0], p[1], p[2], p[3] = b[1], b[2], b[3], 255
			case 18:
				p[0], p[1], p[2], p[3] = b[3], b[2], b[1], b[0]
			}
		}
		return im
	}
	for by := 0; by < blocks(h, 4); by++ {
		for bx := 0; bx < bw; bx++ {
			b := data[(by*bw+bx)*f.bytes:]
			var px [16][4]uint8
			switch id {
			case 0:
				decodeColor(b, false, &px)
			case 1:
				decodeColor(b[8:], true, &px)
				v := le.Uint64(b)
				for i := range px {
					px[i][3] = uint8(v>>(4*i)&15) * 17
				}
			case 2:
				v := le.Uint64(b)
				for i := range px {
					a := uint8(v>>(4*i)&15) * 17
					px[i] = [4]uint8{255, 255, 255, a}
				}
			case 3:
				decodeColor(b[8:], true, &px)
				a := decodeChannel(b)
				for i := range px {
					px[i][3] = a[i]
				}
			case 6:
				r, g := decodeChannel(b), decodeChannel(b[8:])
				for i := range px {
					x, y := float64(r[i])/127.5-1, float64(g[i])/127.5-1
					z := math.Sqrt(math.Max(0, 1-x*x-y*y))
					px[i] = [4]uint8{r[i], g[i], uint8(math.Round((z + 1) * 127.5)), 255}
				}
			}
			for i, c := range px {
				x, y := bx*4+i%4, by*4+i/4
				if x < w && y < h {
					copy(im.Pix[im.PixOffset(x, y):], c[:])
				}
			}
		}
	}
	return im
}

func encodeChannel(v [16]uint8, out []byte) {
	lo, hi := 255, 0
	for _, x := range v {
		lo, hi = min(lo, int(x)), max(hi, int(x))
	}
	s := channelSteps(hi, lo)
	var b uint64
	for i, x := range v {
		if hi == lo {
			break
		}
		best, far := 0, 1000
		for k, c := range s {
			d := int(c) - int(x)
			if d < 0 {
				d = -d
			}
			if d < far {
				best, far = k, d
			}
		}
		b |= uint64(best) << (3 * i)
	}
	out[0], out[1] = uint8(hi), uint8(lo)
	for k := 0; k < 6; k++ {
		out[2+k] = byte(b >> (8 * k))
	}
}

func to565(c [3]float64) uint32 {
	q := func(v float64, m float64) uint32 { return uint32(math.Round(math.Max(0, math.Min(255, v)) * m / 255)) }
	return q(c[0], 31)<<11 | q(c[1], 63)<<5 | q(c[2], 31)
}

// encodeColor fits a block of colors to a line, then improves its ends.
func encodeColor(px *[16][4]uint8, out []byte, cut bool) {
	var mean [3]float64
	n := 0.0
	use := [16]bool{}
	holes := false
	for i, c := range px {
		use[i] = !cut || c[3] >= 128
		if !use[i] {
			holes = true
			continue
		}
		n++
		for k := 0; k < 3; k++ {
			mean[k] += float64(c[k])
		}
	}
	if n == 0 {
		copy(out, []byte{0, 0, 255, 255, 255, 255, 255, 255})
		return
	}
	for k := range mean {
		mean[k] /= n
	}
	var cov [3][3]float64
	for i, c := range px {
		if use[i] {
			for a := 0; a < 3; a++ {
				for b := 0; b < 3; b++ {
					cov[a][b] += (float64(c[a]) - mean[a]) * (float64(c[b]) - mean[b])
				}
			}
		}
	}
	axis := [3]float64{1, 1, 1}
	for it := 0; it < 8; it++ {
		var v [3]float64
		for a := 0; a < 3; a++ {
			for b := 0; b < 3; b++ {
				v[a] += cov[a][b] * axis[b]
			}
		}
		l := math.Max(math.Abs(v[0]), math.Max(math.Abs(v[1]), math.Abs(v[2])))
		if l < 1e-9 {
			break
		}
		axis = [3]float64{v[0] / l, v[1] / l, v[2] / l}
	}
	lo, hi := math.Inf(1), math.Inf(-1)
	sq := axis[0]*axis[0] + axis[1]*axis[1] + axis[2]*axis[2]
	for i, c := range px {
		if use[i] {
			t := 0.0
			for k := 0; k < 3; k++ {
				t += (float64(c[k]) - mean[k]) * axis[k] / sq
			}
			lo, hi = math.Min(lo, t), math.Max(hi, t)
		}
	}
	end := func(t float64) (c [3]float64) {
		for k := range c {
			c[k] = mean[k] + t*axis[k]
		}
		return
	}
	a, b := end(hi), end(lo)
	bestErr := math.Inf(1)
	for it := 0; it < 3; it++ {
		c0, c1 := to565(a), to565(b)
		if holes != (c0 <= c1) && c0 != c1 {
			c0, c1 = c1, c0
		}
		var try [8]byte
		le.PutUint16(try[:], uint16(c0))
		le.PutUint16(try[2:], uint16(c1))
		p0, p1 := rgb565(c0), rgb565(c1)
		steps := 4
		w := [4]float64{1, 0, 2.0 / 3, 1.0 / 3}
		if holes {
			steps, w = 3, [4]float64{1, 0, 0.5, 0}
		} else if c0 == c1 {
			steps = 1
		}
		var idx uint32
		sum := 0.0
		var aa, bb, ab float64
		var ax, bx [3]float64
		for i, c := range px {
			if !use[i] {
				idx |= 3 << (2 * i)
				continue
			}
			best, far := 0, math.Inf(1)
			for s := 0; s < steps; s++ {
				d := 0.0
				for k := 0; k < 3; k++ {
					e := float64(p0[k])*w[s] + float64(p1[k])*(1-w[s]) - float64(c[k])
					d += e * e
				}
				if d < far {
					best, far = s, d
				}
			}
			sum += far
			idx |= uint32(best) << (2 * i)
			u := w[best]
			aa += u * u
			bb += (1 - u) * (1 - u)
			ab += u * (1 - u)
			for k := 0; k < 3; k++ {
				ax[k] += u * float64(c[k])
				bx[k] += (1 - u) * float64(c[k])
			}
		}
		le.PutUint32(try[4:], idx)
		if sum < bestErr {
			bestErr = sum
			copy(out, try[:])
		}
		det := aa*bb - ab*ab
		if math.Abs(det) < 1e-9 || sum == 0 {
			break
		}
		for k := 0; k < 3; k++ {
			a[k] = (ax[k]*bb - bx[k]*ab) / det
			b[k] = (bx[k]*aa - ax[k]*ab) / det
		}
	}
}

func encodePixels(id int, im *image.NRGBA) []byte {
	f := texFormats[id]
	w, h := im.Rect.Dx(), im.Rect.Dy()
	bw, bh := blocks(w, f.block), blocks(h, f.block)
	out := make([]byte, bw*bh*f.bytes)
	if f.block == 1 {
		for i := 0; i < w*h; i++ {
			p, b := im.Pix[4*i:], out[i*f.bytes:]
			switch id {
			case 7:
				le.PutUint16(b, uint16(to565([3]float64{float64(p[0]), float64(p[1]), float64(p[2])})))
			case 14:
				b[0], b[1], b[2], b[3] = p[3], p[0], p[1], p[2]
			case 16:
				b[0], b[1], b[2], b[3] = 255, p[0], p[1], p[2]
			case 18:
				b[0], b[1], b[2], b[3] = p[3], p[2], p[1], p[0]
			}
		}
		return out
	}
	var wg sync.WaitGroup
	rows := make(chan int, bh)
	for y := 0; y < bh; y++ {
		rows <- y
	}
	close(rows)
	for c := 0; c < runtime.NumCPU(); c++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for by := range rows {
				for bx := 0; bx < bw; bx++ {
					var px [16][4]uint8
					for i := range px {
						x, y := min(bx*4+i%4, w-1), min(by*4+i/4, h-1)
						copy(px[i][:], im.Pix[im.PixOffset(x, y):])
					}
					pick := func(k int) (v [16]uint8) {
						for i := range v {
							v[i] = px[i][k]
						}
						return
					}
					b := out[(by*bw+bx)*f.bytes:]
					alpha4 := func() {
						var v uint64
						for i := range px {
							v |= uint64((int(px[i][3])*15+127)/255) << (4 * i)
						}
						le.PutUint64(b, v)
					}
					switch id {
					case 0:
						encodeColor(&px, b, true)
					case 1:
						alpha4()
						encodeColor(&px, b[8:], false)
					case 2:
						alpha4()
					case 3:
						encodeChannel(pick(3), b)
						encodeColor(&px, b[8:], false)
					case 6:
						encodeChannel(pick(0), b)
						encodeChannel(pick(1), b[8:])
					}
				}
			}
		}()
	}
	wg.Wait()
	return out
}

// resample makes an image larger or smaller. Smaller ones are averages.
func resample(im *image.NRGBA, w, h int, normal bool) *image.NRGBA {
	W, H := im.Rect.Dx(), im.Rect.Dy()
	if W == w && H == h {
		return im
	}
	type tap struct {
		at int
		w  float32
	}
	taps := func(from, to int) [][]tap {
		out := make([][]tap, to)
		r := float64(from) / float64(to)
		for i := range out {
			if r <= 1 {
				c := (float64(i)+0.5)*r - 0.5
				f := math.Floor(c)
				t := float32(c - f)
				a, b := max(0, int(f)), min(from-1, int(f)+1)
				out[i] = []tap{{a, 1 - t}, {b, t}}
				continue
			}
			lo, hi := float64(i)*r, float64(i+1)*r
			for k := int(lo); k < from && float64(k) < hi; k++ {
				c := math.Min(hi, float64(k+1)) - math.Max(lo, float64(k))
				if c > 1e-6 {
					out[i] = append(out[i], tap{k, float32(c / r)})
				}
			}
		}
		return out
	}
	tx, ty := taps(W, w), taps(H, h)
	mid := make([]float32, w*H*4)
	parallel(H, func(from, to int) {
		for y := from; y < to; y++ {
			for x := 0; x < w; x++ {
				for _, t := range tx[x] {
					p := im.Pix[im.PixOffset(t.at, y):]
					for k := 0; k < 4; k++ {
						mid[(y*w+x)*4+k] += float32(p[k]) * t.w
					}
				}
			}
		}
	})
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	parallel(h, func(from, to int) {
		for y := from; y < to; y++ {
			for x := 0; x < w; x++ {
				var v [4]float32
				for _, t := range ty[y] {
					for k := 0; k < 4; k++ {
						v[k] += mid[(t.at*w+x)*4+k] * t.w
					}
				}
				if normal {
					a, b, c := v[0]/127.5-1, v[1]/127.5-1, v[2]/127.5-1
					if l := float32(math.Sqrt(float64(a*a + b*b + c*c))); l > 1e-3 {
						v[0], v[1], v[2] = (a/l+1)*127.5, (b/l+1)*127.5, (c/l+1)*127.5
					}
				}
				p := out.Pix[out.PixOffset(x, y):]
				for k := range v {
					p[k] = uint8(max(0, min(255, v[k]+0.5)))
				}
			}
		}
	})
	return out
}

// ---- Textures of a package ----------------------------------------------------------

type TexSurface struct {
	Format int    `json:"-"`
	Name   string `json:"format"`
	W      int    `json:"w"`
	H      int    `json:"h"`
	Mips   int    `json:"mips"`
}

type TexInfo struct {
	Surfaces []TexSurface `json:"surfaces"`
	Normal   bool         `json:"normal"`
}

func parseTexture(b []byte) (*TexInfo, error) {
	bad := errors.New("the texture has an unknown layout")
	if len(b) < 28 || len(b)%4 != 0 {
		return nil, bad
	}
	n := int(be.Uint32(b[len(b)-4:]))
	if n < 1 || n > 4 || len(b) != 8+16*n+4 {
		return nil, bad
	}
	t := &TexInfo{}
	for i := 0; i < n; i++ {
		w := func(k int) int { return int(be.Uint32(b[8+16*i+4*k:])) }
		f, ok := texFormats[w(0)]
		if !ok || w(1) < 1 || w(2) < 1 || w(1) > 8192 || w(2) > 8192 || w(3) < 1 || w(3) > 14 {
			return nil, bad
		}
		t.Surfaces = append(t.Surfaces, TexSurface{w(0), f.name, w(1), w(2), w(3)})
	}
	return t, nil
}

func (s TexSurface) decode(packed []byte, full int, mip int) (*image.NRGBA, []byte, error) {
	f := texFormats[s.Format]
	levels, size := texLevels(f, s.W, s.H, s.Mips)
	if size != full || mip < 0 || mip >= len(levels) {
		return nil, nil, errors.New("the texture has an unknown layout")
	}
	raw, err := lzfUnpack(packed, full)
	if err != nil {
		return nil, nil, err
	}
	b, err := untile(f, raw, levels[mip])
	if err != nil {
		return nil, nil, err
	}
	return decodePixels(s.Format, b, levels[mip].W, levels[mip].H), b, nil
}

// encode makes the data of a surface from an image, or from blocks of a DDS file.
func (s TexSurface) encode(src *texSource) (packed []byte, full uint32) {
	f := texFormats[s.Format]
	levels, size := texLevels(f, s.W, s.H, s.Mips)
	out := make([]byte, size)
	im := src.im
	for _, l := range levels {
		if b := src.blocks(s.Format, l.W, l.H); b != nil {
			tile(f, out, b, l)
			continue
		}
		im = resample(im, l.W, l.H, src.normal)
		tile(f, out, encodePixels(s.Format, im), l)
	}
	return lzfPack(out), uint32(size)
}

// texSource is a picture somebody brings.
type texSource struct {
	im     *image.NRGBA
	normal bool
	format int // Of the blocks below, or -1.
	raw    map[[2]int][]byte
}

func (t *texSource) blocks(format, w, h int) []byte {
	if format != t.format {
		return nil
	}
	return t.raw[[2]int{w, h}]
}

func readPicture(b []byte) (*texSource, error) {
	if len(b) > 128 && string(b[:4]) == "DDS " {
		return readDDS(b)
	}
	c, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, errors.New("this is not a PNG, JPG or DDS picture")
	}
	if c.Width > 8192 || c.Height > 8192 {
		return nil, errors.New("the picture is larger than 8192 pixels")
	}
	src, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	r := src.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	if n, ok := src.(*image.NRGBA); ok {
		for y := 0; y < r.Dy(); y++ {
			copy(out.Pix[y*out.Stride:(y+1)*out.Stride], n.Pix[n.PixOffset(r.Min.X, r.Min.Y+y):])
		}
	} else {
		for y := 0; y < r.Dy(); y++ {
			for x := 0; x < r.Dx(); x++ {
				out.Set(x, y, src.At(r.Min.X+x, r.Min.Y+y))
			}
		}
	}
	return &texSource{im: out, format: -1}, nil
}

func pngBytes(im image.Image) []byte {
	var b bytes.Buffer
	(&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&b, im)
	return b.Bytes()
}

// ---- DDS -----------------------------------------------------------------------------

var ddsCodes = map[int]string{0: "DXT1", 1: "DXT3", 3: "DXT5", 6: "ATI2"}

// swapDXN turns the channels of a two-channel block around. DDS has green first.
func swapDXN(b []byte) []byte {
	out := make([]byte, len(b))
	for i := 0; i+16 <= len(b); i += 16 {
		copy(out[i:], b[i+8:i+16])
		copy(out[i+8:], b[i:i+8])
	}
	return out
}

func writeDDS(s TexSurface, packed []byte, full int) ([]byte, error) {
	f := texFormats[s.Format]
	levels, size := texLevels(f, s.W, s.H, s.Mips)
	if size != full {
		return nil, errors.New("the texture has an unknown layout")
	}
	raw, err := lzfUnpack(packed, full)
	if err != nil {
		return nil, err
	}
	h := make([]byte, 128)
	copy(h, "DDS ")
	put := func(at int, v uint32) { le.PutUint32(h[at:], v) }
	put(4, 124)
	put(8, 0x1|0x2|0x4|0x1000|0x20000)
	put(12, uint32(s.H))
	put(16, uint32(s.W))
	put(28, uint32(s.Mips))
	put(76, 32)
	put(108, 0x1000|0x400000|0x8)
	code, packedFormat := ddsCodes[s.Format]
	if packedFormat {
		put(80, 4)
		copy(h[84:], code)
	} else {
		put(80, 0x41)
		put(88, 32)
		put(92, 0xff0000)
		put(96, 0xff00)
		put(100, 0xff)
		put(104, 0xff000000)
	}
	out := h
	for _, l := range levels {
		b, err := untile(f, raw, l)
		if err != nil {
			return nil, err
		}
		if !packedFormat {
			im := decodePixels(s.Format, b, l.W, l.H)
			for i := 0; i < len(im.Pix); i += 4 {
				im.Pix[i], im.Pix[i+2] = im.Pix[i+2], im.Pix[i]
			}
			b = im.Pix
		} else if s.Format == 6 {
			b = swapDXN(b)
		}
		out = append(out, b...)
	}
	return out, nil
}

func readDDS(b []byte) (*texSource, error) {
	h, w, mips := int(le.Uint32(b[12:])), int(le.Uint32(b[16:])), int(le.Uint32(b[28:]))
	if w < 1 || h < 1 || w > 8192 || h > 8192 {
		return nil, errors.New("the DDS file has an unknown size")
	}
	mips = max(1, min(mips, 14))
	data := b[128:]
	t := &texSource{format: -1, raw: map[[2]int][]byte{}}
	code := string(b[84:88])
	if le.Uint32(b[80:])&4 != 0 {
		if code == "DX10" && len(data) > 20 {
			switch le.Uint32(data) {
			case 70, 71, 72:
				code = "DXT1"
			case 73, 74, 75:
				code = "DXT3"
			case 76, 77, 78:
				code = "DXT5"
			case 82, 83, 84:
				code = "BC5U"
			}
			data = data[20:]
		}
		switch code {
		case "DXT1":
			t.format = 0
		case "DXT2", "DXT3":
			t.format = 1
		case "DXT4", "DXT5":
			t.format = 3
		case "ATI2", "BC5U":
			t.format = 6
		default:
			return nil, fmt.Errorf("DDS files with %q are not supported. Use DXT1, DXT3, DXT5, BC5 or 32-bit color", code)
		}
		f := texFormats[t.format]
		for m, at := 0, 0; m < mips; m++ {
			W, H := max(1, w>>m), max(1, h>>m)
			n := blocks(W, 4) * blocks(H, 4) * f.bytes
			if at+n > len(data) {
				if m == 0 {
					return nil, errors.New("the DDS file is cut short")
				}
				break
			}
			d := data[at : at+n]
			if code == "ATI2" {
				d = swapDXN(d)
			}
			t.raw[[2]int{W, H}] = d
			if m == 0 {
				t.im = decodePixels(t.format, d, W, H)
			}
			at += n
		}
		return t, nil
	}
	if le.Uint32(b[88:]) != 32 {
		return nil, errors.New("only 32-bit DDS files are supported when they are not compressed")
	}
	if len(data) < w*h*4 {
		return nil, errors.New("the DDS file is cut short")
	}
	var shift [4]int
	for k := range shift {
		shift[k] = -1
		if m := le.Uint32(b[92+4*k:]); m != 0 {
			shift[k] = bits.TrailingZeros32(m)
		}
	}
	t.im = image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < w*h; i++ {
		v := le.Uint32(data[4*i:])
		for k := range shift {
			if shift[k] >= 0 {
				t.im.Pix[4*i+k] = uint8(v >> shift[k])
			} else if k == 3 {
				t.im.Pix[4*i+k] = 255
			}
		}
	}
	return t, nil
}
