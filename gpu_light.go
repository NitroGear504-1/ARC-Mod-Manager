// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"image"
	"math"
	"strings"
)

// A small, session-only lighting estimate. Texture coordinates on a light
// map do not indicate the direction of the sun. Only a backdrop steers it.
type sceneLight struct {
	color  [4]float32 // RGB multiplier and exposure. Zero exposure means studio.
	sun    [3]float64
	source string
}

type lightSamples struct {
	rgb               [3]float64
	weight, hot, x, y float64
}

func (s *lightSamples) sample(im *image.NRGBA, backdrop bool) {
	w, h := im.Rect.Dx(), im.Rect.Dy()
	nx, ny := min(32, w), min(24, h)
	for j := 0; j < ny; j++ {
		y := (2*j + 1) * h / (2 * ny)
		for i := 0; i < nx; i++ {
			x := (2*i + 1) * w / (2 * nx)
			c := im.NRGBAAt(im.Rect.Min.X+x, im.Rect.Min.Y+y)
			// Package alpha often stores gloss rather than opacity.
			weight := 1 / float64(nx*ny)
			if backdrop {
				weight *= float64(c.A) / 255
			}
			r, g, b := float64(c.R)/255, float64(c.G)/255, float64(c.B)/255
			s.rgb[0] += weight * r
			s.rgb[1] += weight * g
			s.rgb[2] += weight * b
			s.weight += weight
			l := .213*r + .715*g + .072*b
			hot := weight * l * l * l
			s.hot += hot
			s.x += hot * (float64(2*i+1)/float64(nx) - 1)
			s.y += hot * (1 - float64(2*j+1)/float64(ny))
		}
	}
}

func (s lightSamples) estimate(source string, backdrop bool) sceneLight {
	if s.weight == 0 {
		return sceneLight{}
	}
	out := sceneLight{sun: lightA, source: source}
	mean := (s.rgb[0]+s.rgb[1]+s.rgb[2]) / (3*s.weight)
	for k, c := range s.rgb {
		out.color[k] = float32(max(.75, min(1.25, 1+.38*(c/s.weight-mean)/(mean+.12))))
	}
	out.color[3] = float32(.58 + .55*math.Sqrt(mean))
	if backdrop && s.hot > 1e-6 && math.Hypot(s.x, s.y) > .06*s.hot {
		dir := norm([3]float32{float32(1.6*s.x/s.hot), float32(.38+1.25*s.y/s.hot), .65})
		for k := range dir {
			out.sun[k] = float64(dir[k])
		}
	}
	return out
}

func (v *MeshView) textureLight() sceneLight {
	var s lightSamples
	seen := map[*mipTexture]bool{}
	for i, part := range v.m.Parts {
		t := v.tex[part.Texture]
		if v.off[i] || t == nil || len(t.levels) == 0 || seen[t] {
			continue
		}
		seen[t] = true
		s.sample(t.levels[0], false)
	}
	return s.estimate("Textures", false)
}

// Sample at most four baked maps spread across the level. These are
// package-wide color cues, not per-instance light map bindings.
func levelLight(a *App, p *Package) sceneLight {
	var maps []*Object
	for _, o := range p.Objects {
		if o.Kind() == kTexture && strings.HasSuffix(o.Name, "-DirectLight") {
			maps = append(maps, o)
		}
	}
	var s lightSamples
	n := min(4, len(maps))
	for i := 0; i < n; i++ {
		if im := sceneTexture(a, p, maps[(2*i+1)*len(maps)/(2*n)], 128, 1<<20); im != nil {
			s.sample(im, false)
		}
	}
	return s.estimate("Light maps", false)
}

// Prefer a smaller mip to make room for more of the scene. Do not
// decompress large surfaces just to obtain a thumbnail.
func sceneTexture(a *App, p *Package, o *Object, edge, left int) *image.NRGBA {
	return readSceneTexture(a, p, o, edge, left, a.read(p))
}

func readSceneTexture(a *App, p *Package, o *Object, edge, left int, read reader) *image.NRGBA {
	if o == nil || o.Kind() != kTexture {
		return nil
	}
	header, err := read(o)
	if err != nil {
		return nil
	}
	t, err := parseTexture(header)
	if err != nil {
		return nil
	}
	for i, surf := range t.Surfaces {
		d := p.surface(o, i)
		if d == nil || a.full(p, d) > 32<<20 {
			continue
		}
		w, h := surf.W, surf.H
		mip := 0
		for mip+1 < surf.Mips && (max(w, h) > edge || w*h*4 > left) {
			w, h, mip = max(1, w/2), max(1, h/2), mip+1
		}
		if w*h*4 > left {
			continue
		}
		data, err := read(d)
		if err != nil {
			continue
		}
		if im, _, err := surf.decode(data, a.full(p,d), mip); err == nil && im != nil && len(im.Pix) <= left {
			return im
		}
	}
	return nil
}

func (v *MeshView) loadSceneTextures(a *App, p *Package) {
	left := 64 << 20
	load := func(i int) *mipTexture {
		if t, seen := v.tex[i]; seen {
			return t
		}
		if i < 0 || i >= len(p.Objects) || left <= 0 {
			return nil
		}
		v.tex[i] = nil
		if im := sceneTexture(a, p, p.Objects[i], 512, left); im != nil {
			if v.world != nil {
				// Instanced worlds are GPU-only. GL builds the chain from level zero.
				v.tex[i] = &mipTexture{levels: []*image.NRGBA{im}}
			} else {
				v.tex[i] = newMipTexture(im)
			}
			left -= len(im.Pix)
		}
		return v.tex[i]
	}
	for i, part := range v.m.Parts {
		if v.world != nil && i < v.world.ground && i < len(v.values) {
			if base := v.values[i].base; base != nil && load(base.Index) != nil {
				// Replace the name-based diffuse guess only on this preview.
				local := *part
				local.Texture = base.Index
				v.m.Parts[i] = &local
				continue
			}
		}
		load(part.Texture)
	}
	v.environment = levelLight(a, p)
	if v.environment.source == "" {
		v.environment = v.textureLight()
	}
}

func (g *Gui) sceneLighting(v *MeshView) sceneLight {
	if g.matchLight {
		if g.backdrop != nil && g.backdrop.light.source != "" {
			return g.backdrop.light
		}
		if bg := g.scenery; bg != nil && (bg.world != nil || bg.m != v.m) {
			if bg.world != nil && !bg.world.overview && v != bg {
				return bg.world.modelLight(bg)
			}
			if bg.world != nil {
				return bg.world.sceneEstimate(bg)
			}
			return bg.environment
		}
	}
	return sceneLight{}
}
