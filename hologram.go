// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"image"
	"image/color"
	"math"
)

// The hologram is the still picture of a suit in the suit menu, which is there
// while its parts are chosen: the suit from the front, as if it was made of glass.

// The widest of the game has this size, and Iron Man Recomp draws pictures into it.
const holoW, holoH = 269, 456
const holoEdge = 9 // Room for the light around the figure.

func (t *turntable) hologram() *image.NRGBA {
	lo, hi := t.verts[0].p, t.verts[0].p
	for _, v := range t.verts {
		for k := range lo {
			lo[k], hi[k] = min(lo[k], v.p[k]), max(hi[k], v.p[k])
		}
	}
	const W, H = holoW, holoH
	scale := min((H-2*holoEdge)/(hi[1]-lo[1]), (W-2*holoEdge)/(hi[0]-lo[0])) // For the picture itself.
	const S = 2
	w, h := W*S, H*S
	place := make([]vec3, len(t.verts))
	mid := lo.add(hi).times(.5)
	for i, v := range t.verts {
		place[i] = vec3{float32(w)/2 + (v.p[0]-mid[0])*scale*S, float32(h)/2 - (v.p[1]-mid[1])*scale*S, v.p[2]}
	}
	// How much light still comes through every layer of the suit.
	clear, covered := make([]float32, w*h), make([]bool, w*h)
	for i := range clear {
		clear[i] = 1
	}
	const bands = 16
	parallelAll(bands, func(band int) {
		top, bottom := h*band/bands, h*(band+1)/bands
		for n := range t.tris {
			x := &t.tris[n]
			a, b, c := place[x.v[0]], place[x.v[1]], place[x.v[2]]
			y0, y1 := max(top, int(math.Ceil(float64(min(a[1], b[1], c[1])-.5)))), min(bottom-1, int(math.Floor(float64(max(a[1], b[1], c[1])-.5))))
			if y0 > y1 {
				continue
			}
			x0, x1 := max(0, int(math.Ceil(float64(min(a[0], b[0], c[0])-.5)))), min(w-1, int(math.Floor(float64(max(a[0], b[0], c[0])-.5))))
			area := (b[0]-a[0])*(c[1]-a[1]) - (c[0]-a[0])*(b[1]-a[1])
			if area == 0 {
				continue
			}
			p, q, o := &t.verts[x.v[0]], &t.verts[x.v[1]], &t.verts[x.v[2]]
			level := 0
			if x.normals != nil {
				r := x.normals.levels[0].Rect
				z := math.Abs(float64(((q.u-p.u)*(o.v-p.v)-(o.u-p.u)*(q.v-p.v))/area)) * float64(r.Dx()*r.Dy())
				if z > 1 {
					level = int(math.Log2(z)/2 + .3)
				}
			}
			for y := y0; y <= y1; y++ {
				for xx := x0; xx <= x1; xx++ {
					px, py := float32(xx)+.5, float32(y)+.5
					// Half open, so that two sides never both have a point of their edge.
					v := ((px-a[0])*(c[1]-a[1]) - (c[0]-a[0])*(py-a[1])) / area
					u := ((b[0]-a[0])*(py-a[1]) - (px-a[0])*(b[1]-a[1])) / area
					if v < 0 || u < 0 || u+v >= 1 {
						continue
					}
					k := 1 - u - v
					nn := p.n.times(k).add(q.n.times(v)).add(o.n.times(u)).unit()
					if x.normals != nil {
						tan := p.t.times(k).add(q.t.times(v)).add(o.t.times(u))
						r, g, _, _ := texel(x.normals, level, p.u*k+q.u*v+o.u*u, p.v*k+q.v*v+o.v*u)
						r, g = r/127.5-1, g/127.5-1
						tan = tan.add(nn.times(-nn.dot(tan))).unit()
						side := vec3(cross([3]float32(nn), [3]float32(tan))).times(float32(math.Copysign(1, float64(p.h))))
						nn = tan.times(r).add(side.times(g)).add(nn.times(float32(math.Sqrt(float64(max(.05, 1-r*r-g*g)))))).unit()
					}
					edge := 1 - float32(math.Abs(float64(nn[2])))
					i := y*w + xx
					covered[i] = true
					e := float32(math.Pow(float64(edge), 1.05))
					// What faces away is further behind, and fainter.
					s := float32(.8)
					if p.n[2]+q.n[2]+o.n[2] < 0 {
						s = .42
					}
					clear[i] *= 1 - s*(.05+.95*e*(.7+.3*e))
				}
			}
		}
	})
	light, solid := make([]float32, W*H), make([]float32, W*H)
	for y := range H {
		for x := range W {
			for j := range S * S {
				i := (y*S+j/S)*w + x*S + j%S
				if covered[i] {
					solid[y*W+x] += 1. / (S * S)
					light[y*W+x] += (1 - clear[i]) / (S * S)
				}
			}
		}
	}
	// The outline shines, a little more than a line wide.
	inside := blurred(solid, W, H, 2)
	halo := blurred(solid, W, H, 4)
	im := image.NewNRGBA(image.Rect(0, 0, W, H))
	for i := range light {
		s := solid[i]
		rim := max(0, 1-inside[i]) * s
		l := min(1, light[i]*1.0+rim*.55)
		steps := [4]vec3{{34, 66, 82}, {72, 124, 148}, {138, 190, 212}, {226, 244, 250}}
		z := min(2.999, l*3)
		j := int(z)
		col := steps[j].times(1 - z + float32(j)).add(steps[j+1].times(z - float32(j)))
		a := s // The body is solid, as in those of the game.
		g := min(1, halo[i]*1.3) * .6 * (1 - s)
		// The light around it is blue.
		all := a + g
		if all <= 0 {
			continue
		}
		col = col.times(a / all).add(vec3{80, 176, 226}.times(g / all))
		im.SetNRGBA(i%W, i/W, color.NRGBA{byte(col[0] + .5), byte(col[1] + .5), byte(col[2] + .5), byte(min(1, all)*255 + .5)})
	}
	return im
}

// suitStill is the picture for a suit: one from a file, or its hologram.
func (a *App) suitStill(p *Package, file string) (*image.NRGBA, error) {
	if file == "" {
		t, err := a.newTurntable(p, false)
		if err != nil {
			return nil, err
		}
		return t.hologram(), nil
	}
	b, err := readSmall(file)
	if err != nil {
		return nil, err
	}
	s, err := readPicture(b)
	if err != nil {
		return nil, err
	}
	return s.im, nil
}
