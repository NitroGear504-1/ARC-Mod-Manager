// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"os"
	"strings"
)

// Match the texel-center calculation in arcVertex. One 9 MiB base level,
// shared between all material parts. Index zero means no usable light map.
const (
	lightEdge = 32
	lightSide = 48
)

type worldBake struct {
	estimate sceneLight
	atlas  *mipTexture
	uv     map[*MeshPart][][2]float32
	tiles  [][]float32
	count  int
	linked int
}

func lightMeanXY(tile int) (int,int) {
	const side = lightSide*lightEdge
	return tile%side, side-lightEdge+tile/side
}

func lightMean(im *image.NRGBA) color.NRGBA {
	var sum [3]uint64
	var n uint64
	for y := im.Rect.Min.Y; y < im.Rect.Max.Y; y++ {
		for x := im.Rect.Min.X; x < im.Rect.Max.X; x++ {
			c := im.NRGBAAt(x,y)
			// Ignore black atlas padding, with a dark fallback for all-black maps.
			if c.R|c.G|c.B != 0 {
				sum[0] += uint64(c.R)
				sum[1] += uint64(c.G)
				sum[2] += uint64(c.B)
				n++
			}
		}
	}
	n = max(n,1)
	return color.NRGBA{uint8(sum[0]/n),uint8(sum[1]/n),uint8(sum[2]/n),255}
}

func secondUV(data []byte, off, stride, n int) [][2]float32 {
	if n < 3 || n > 1<<20 || stride < 4 || stride > 128 || off < 0 || off > len(data)-4 || (n-1)*stride > len(data)-4-off {
		return nil
	}
	out := make([][2]float32, n)
	var spread bool
	for i := range out {
		b := data[off+i*stride:]
		for k := range out[i] {
			x := half(be.Uint16(b[2*k:]))
			if !(x >= -.01 && x <= 1.01) {
				return nil
			}
			out[i][k] = min(1, max(0, x))
		}
		spread = spread || out[i] != out[0]
	}
	if !spread {
		return nil
	}
	return out
}

func (w *levelWorld) bakeMaps(a *App, m *Model, say func(string)) *worldBake {
	b := &worldBake{uv: make(map[*MeshPart][][2]float32), tiles: make([][]float32, len(w.lights))}
	const size = lightSide * lightEdge
	var atlas *image.NRGBA
	var samples lightSamples
	seen := make(map[*Object]float32)
	read := a.read(w.pkg)
	for i, links := range w.lights {
		part := m.Parts[i]
		off, stride := part.field(0x10)
		if off >= 0 && part.vd != nil && a.full(w.pkg, part.vd) <= 64<<20 {
			if data, err := read(part.vd); err == nil {
				if uv := secondUV(data, off, stride, len(part.Positions)/3); uv != nil && lightArea(uv, part.Tris) {
					b.uv[part] = uv
				}
			}
		}
		b.tiles[i] = make([]float32, len(links))
	}
	f, _ := os.Open(w.pkg.Path)
	if f != nil {
		defer f.Close()
	}
	batch := lightBatch{a, w.pkg, f}
	for n, o := range batch.order(w.lights) {
		if n%128 == 0 {
			say(fmt.Sprintf("Reading baked lighting (%d textures)", n))
		}
		im := readSceneTexture(a, w.pkg, o, lightEdge, 1<<20, batch.read)
		if im == nil || im.Rect.Empty() {
			continue
		}
		if atlas == nil {
			atlas = image.NewNRGBA(image.Rect(0, 0, size, size))
		}
		im = resample(im, lightEdge, lightEdge, false)
		x, y := b.count%lightSide*lightEdge, b.count/lightSide*lightEdge
		draw.Draw(atlas, image.Rect(x, y, x+lightEdge, y+lightEdge), im, im.Rect.Min, draw.Src)
		// Reserve the last tile row for one average per map.
		ax, ay := lightMeanXY(b.count)
		mean := lightMean(im)
		atlas.SetNRGBA(ax, ay, mean)
		for k, value := range [3]uint8{mean.R, mean.G, mean.B} {
			samples.rgb[k] += float64(value)/255
		}
		samples.weight++
		b.count++
		seen[o] = float32(b.count)
	}
	for i, links := range w.lights {
		for j, o := range links {
			if o != nil {
				b.linked++
				b.tiles[i][j] = seen[o]
			}
		}
	}
	if atlas != nil {
		b.estimate = samples.estimate("Baked maps", false)
		b.atlas = &mipTexture{levels: []*image.NRGBA{atlas}}
	}
	return b
}

func (g *Gui) loadBake(v, bg *MeshView) {
	w := bg.world
	var b *worldBake
	g.run("Reading baked lighting", func(say func(string)) error {
		b = w.bakeMaps(g.app, bg.m, say)
		return nil
	}, func() {
		if b == nil || g.scenery != bg {
			return
		}
		if b.atlas == nil {
			g.say("No readable direct-light textures in this level.", "")
			return
		}
		w.bake, w.baked = b, true
		// Rebuild this world's VAOs once. Later toggles are uniform changes.
		next := *bg.m
		bg.m, bg.fresh, v.fresh = &next, false, false
		g.say(fmt.Sprintf("%d baked light maps loaded", b.count), "")
	})
}

// A session-only background made from the package's cloud layer.
// Keep a user-selected image in front of this optional preview.
func worldSky(a *App, p *Package) *sceneImage {
	for _, o := range p.Objects {
		if o.Kind() != kTexture || !strings.HasSuffix(strings.ToLower(o.Name), "clouds") {
			continue
		}
		clouds := sceneTexture(a, p, o, 1024, 4<<20)
		if clouds == nil || clouds.Rect.Empty() {
			continue
		}
		im := resample(clouds, 1024, 512, false)
		for y := 0; y < 512; y++ {
			h := float64(y)/511
			for x := 0; x < 1024; x++ {
				c := im.Pix[y*im.Stride+4*x:]
				f := .64 * float64(int(c[0])+int(c[1])+int(c[2])) / 765
				for k, top := range [3]float64{74, 121, 174} {
					base := top + (218-top)*h
					c[k] = byte(base + (245-base)*f)
				}
				c[3] = 255
			}
		}
		return &sceneImage{im: im, name: o.Name}
	}
	return nil
}

// Use every decoded direct map once. Repeated props should not dominate
// the sky and ambient estimate. Keep the non-baked preview as a fallback.
func (w *levelWorld) sceneEstimate(bg *MeshView) sceneLight {
	s := bg.environment
	if w.baked && w.bake != nil && w.bake.estimate.color[3] > 0 {
		s = w.bake.estimate
	}
	if s.color[3] > 0 {
		s.color[3] = .36 + .69*s.color[3]
	}
	return s
}

func (w *levelWorld) horizonColor() [4]float32 {
	if w.showSky && w.sky != nil && w.sky.im != nil {
		im := w.sky.im
		var rgb [4]float32
		for i := 0; i < 12; i++ {
			c := im.NRGBAAt(im.Rect.Min.X+(2*i+1)*im.Rect.Dx()/24, im.Rect.Min.Y+im.Rect.Dy()*2/3)
			rgb[0] += float32(c.R)/(12*255)
			rgb[1] += float32(c.G)/(12*255)
			rgb[2] += float32(c.B)/(12*255)
		}
		rgb[3] = 1
		return rgb
	}
	return [4]float32{.82, .85, .89, .5}
}
