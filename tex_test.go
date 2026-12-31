// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"bytes"
	"image"
	"math"
	"strings"
	"testing"
)

func psnr(a, b *image.NRGBA, ch int) float64 {
	s := 0.0
	n := 0
	for i := 0; i < len(a.Pix); i += 4 {
		for k := 0; k < ch; k++ {
			d := float64(a.Pix[i+k]) - float64(b.Pix[i+k])
			s += d * d
			n++
		}
	}
	return 10 * math.Log10(255*255/(s/float64(n)+1e-9))
}

func TestTextures(t *testing.T) {
	low := map[int]float64{}
	count := map[int]int{}
	for _, f := range games(t) {
		p, _ := OpenPackage(f)
		n := 0
		for _, o := range p.Objects {
			if o.Kind() != kTexture {
				continue
			}
			n++
			if n%9 != 0 && len(p.Objects) > 1000 {
				continue
			}
			b, _ := p.Read(o)
			info, err := parseTexture(b)
			if err != nil {
				t.Fatal(o.Name, err)
			}
			for i, s := range info.Surfaces {
				q := p.ByName[o.Name+"_StreamingSurfaces"+string(rune('0'+i))]
				d, _ := p.Read(q)
				raw, err := lzfUnpack(d, int(q.Full))
				if err != nil {
					t.Fatal(o.Name, err)
				}
				if again, err := lzfUnpack(lzfPack(raw), len(raw)); err != nil || !bytes.Equal(again, raw) {
					t.Fatal("lzf", o.Name)
				}
				if s.W*s.H > 1024*1024 {
					continue
				}
				im, _, err := s.decode(d, int(q.Full), 0)
				if err != nil {
					t.Fatal(o.Name, err)
				}
				// A DDS file gives back the same picture, bit by bit.
				dds, err := writeDDS(s, d, int(q.Full))
				if err != nil {
					t.Fatal(err)
				}
				src, err := readDDS(dds)
				if err != nil {
					t.Fatal(err)
				}
				back, full := s.encode(src)
				if full != q.Full {
					t.Fatal("size")
				}
				im2, _, err := s.decode(back, int(full), s.Mips-1)
				im0, _, _ := s.decode(d, int(q.Full), s.Mips-1)
				if err != nil {
					t.Fatal(err)
				}
				if _, ok := ddsCodes[s.Format]; ok && !strings.Contains(o.Name, "font") && !bytes.Equal(im2.Pix, im0.Pix) && s.W >= 16 && s.H >= 16 && s.W&(s.W-1) == 0 && s.H&(s.H-1) == 0 {
					t.Error("dds", o.Name, s)
				}
				back, full = s.encode(&texSource{im: im, format: -1})
				im3, _, _ := s.decode(back, int(full), 0)
				ch := 4
				if s.Format == 6 {
					ch = 2
				}
				v := psnr(im, im3, ch)
				if c, ok := low[s.Format]; !ok || v < c {
					low[s.Format] = v
				}
				if v < 30 {
					t.Log("low", o.Name, s, v)
				}
				count[s.Format]++
			}
		}
	}
	t.Log(low, count)
}
