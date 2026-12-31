// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"encoding/binary"
	"errors"
	"math"
)

// ADX is the sound in films of the game: 18 bytes for 32 samples of a channel.

func adxCoefs(cut, rate int) (int, int) {
	a := math.Sqrt2 - math.Cos(2*math.Pi*float64(cut)/float64(rate))
	b := math.Sqrt2 - 1
	c := (a - math.Sqrt((a+b)*(a-b))) / b
	return int(math.Floor(c * 8192)), int(math.Floor(c * c * -4096))
}

func clamp16(v int) int { return max(-32768, min(32767, v)) }

// DecodeADX gives the channels and the samples in a second.
func DecodeADX(b []byte) ([][]float32, int, error) {
	bad := errors.New("the sound of the film cannot be read")
	if len(b) < 20 || b[0] != 0x80 || b[1] != 0 {
		return nil, 0, bad
	}
	start, ch := int(binary.BigEndian.Uint16(b[2:]))+4, int(b[7])
	rate, n, cut := int(binary.BigEndian.Uint32(b[8:])), int(binary.BigEndian.Uint32(b[12:])), int(binary.BigEndian.Uint16(b[16:]))
	if b[4] != 3 || b[5] != 18 || b[6] != 4 || ch < 1 || ch > 8 || rate < 1000 || rate > 192000 || start > len(b) || b[19]&8 != 0 {
		return nil, 0, bad
	}
	n = min(n, (len(b)-start)/(18*ch)*32)
	c1, c2 := adxCoefs(cut, rate)
	out := make([][]float32, ch)
	for c := range out {
		o := make([]float32, (n+31)/32*32)
		h1, h2 := 0, 0
		for i := 0; i < n; i += 32 {
			p := b[start+(i/32*ch+c)*18:][:18]
			k := int(p[0]&0x1f)<<8 | int(p[1]) + 1
			for j := range 32 {
				v := int(p[2+j/2]>>(4-j&1*4)) & 15
				v = (v ^ 8) - 8
				v = clamp16(v*k + (h1*c1+h2*c2)>>12)
				h1, h2 = v, h1
				o[i+j] = float32(v) / 32768
			}
		}
		out[c] = o[:n]
	}
	return out, rate, nil
}

// EncodeADX makes the sound of a film from two channels.
func EncodeADX(ch [2][]float32, rate int) []byte {
	const cut = 500
	n := len(ch[0])
	head := make([]byte, 0x120)
	copy(head, []byte{0x80, 0, 1, 0x1c, 3, 18, 4, 2})
	binary.BigEndian.PutUint32(head[8:], uint32(rate))
	binary.BigEndian.PutUint32(head[12:], uint32(n))
	binary.BigEndian.PutUint16(head[16:], cut)
	head[18] = 4
	copy(head[0x11a:], "(c)CRI")
	c1, c2 := adxCoefs(cut, rate)
	blocks := (n + 31) / 32
	out := make([]byte, 0x120+blocks*36, 0x120+blocks*36+18)
	copy(out, head)
	parallelAll(2, func(c int) {
		h1, h2 := 0, 0
		at := func(i int) int {
			if i < 0 || i >= n {
				return 0
			}
			return clamp16(int(math.Round(float64(ch[c][i]) * 32767)))
		}
		for b := range blocks {
			// How far the samples are from what is expected gives the first step size.
			most, p1, p2 := 1, h1, h2
			for j := range 32 {
				v := at(b*32 + j)
				d := v - (p1*c1+p2*c2)>>12
				most = max(most, d, -d)
				p1, p2 = v, p1
			}
			p := out[0x120+(b*2+c)*18:][:18]
			best, near := math.MaxFloat64, max(1, min(8192, (most+6)/7))
			var e1, e2 int
			for _, k := range [4]int{near, near * 9 / 8, near * 5 / 4, near * 7 / 8} {
				k = max(1, min(8192, k))
				var q [18]byte
				q[0], q[1] = byte((k-1)>>8), byte(k-1)
				p1, p2 := h1, h2
				sum := 0.0
				for j := range 32 {
					v, w := at(b*32+j), (p1*c1+p2*c2)>>12
					d := v - w
					l := (2*d + k) / (2 * k)
					if d < 0 {
						l = -((-2*d + k) / (2 * k))
					}
					l = max(-8, min(7, l))
					w = clamp16(w + l*k)
					sum += float64(w-v) * float64(w-v)
					q[2+j/2] |= byte(l&15) << (4 - j&1*4)
					p1, p2 = w, p1
				}
				if sum < best {
					best, e1, e2 = sum, p1, p2
					copy(p, q[:])
				}
			}
			h1, h2 = e1, e2
		}
	})
	return append(out, append([]byte{0x80, 1, 0, 14}, make([]byte, 14)...)...)
}

// resampleSound changes the samples in a second.
func resampleSound(ch [2][]float32, from, to int) [2][]float32 {
	if from == to || from <= 0 {
		return ch
	}
	for c := range ch {
		in := ch[c]
		n := int(int64(len(in)) * int64(to) / int64(from))
		out := make([]float32, n)
		step := float64(from) / float64(to)
		cut := min(1, 1/step)
		w := 12 / cut
		parallelAll(16, func(k int) {
			for i := n * k / 16; i < n*(k+1)/16; i++ {
				x := (float64(i)+.5)*step - .5
				sum, all := 0.0, 0.0
				for j := int(math.Ceil(x - w)); float64(j) <= x+w; j++ {
					d := float64(j) - x
					g := .5 + .5*math.Cos(math.Pi*d/w)
					if d != 0 {
						g *= math.Sin(math.Pi*d*cut) / (math.Pi * d * cut)
					}
					all += g
					if j >= 0 && j < len(in) {
						sum += g * float64(in[j])
					}
				}
				out[i] = float32(sum / all)
			}
		})
		ch[c] = out
	}
	return ch
}
