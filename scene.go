// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"bytes"
	_ "embed"
	"errors"
	"image"
	"image/draw"
	_ "image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Use the same multi-size artwork as Windows. Keep the vector fallback
// for resource files without embedded PNGs.
//
//go:embed icon_windows_amd64.syso
var arcResources []byte

var arcIcon = sync.OnceValue(func() *image.NRGBA {
	data := arcResources
	sig := []byte("\x89PNG\r\n\x1a\n")
	for {
		i := bytes.Index(data, sig)
		if i < 0 {
			return nil
		}
		data = data[i:]
		if c, err := png.DecodeConfig(bytes.NewReader(data)); err == nil && c.Width >= 64 && c.Width <= 256 && c.Height == c.Width {
			if im, err := png.Decode(bytes.NewReader(data)); err == nil {
				return snapshotScene(im, "").im
			}
		}
		data = data[len(sig):]
	}
})

// Backdrops are session-only. Never put a film frame or an image path into a mod.
type sceneImage struct {
	im    *image.NRGBA
	name  string
	light sceneLight
}

func snapshotScene(src image.Image, name string) *sceneImage {
	b := src.Bounds()
	im := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(im, im.Bounds(), src, b.Min, draw.Src)
	var samples lightSamples
	samples.sample(im, true)
	return &sceneImage{im: im, name: name, light: samples.estimate("Image", true)}
}

func readScene(path string) (*sceneImage, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	c, format, err := image.DecodeConfig(f)
	if err != nil || (format != "png" && format != "jpeg") {
		return nil, errors.New("choose a PNG or JPEG backdrop")
	}
	if c.Width < 1 || c.Height < 1 || c.Width > 8192 || c.Height > 8192 || c.Width*c.Height > 16000000 {
		return nil, errors.New("choose an image up to 16 megapixels and 8192 pixels per side")
	}
	if _, err = f.Seek(0, 0); err != nil {
		return nil, err
	}
	im, _, err := image.Decode(f)
	if err != nil {
		return nil, err
	}
	return snapshotScene(im, filepath.Base(path)), nil
}

func (g *Gui) pickScene() {
	files := g.pf.PickFiles("Mesh backdrop", "*.png;*.jpg;*.jpeg", false)
	if len(files) == 0 {
		return
	}
	var bg *sceneImage
	g.run("Loading backdrop", func(func(string)) error {
		var err error
		bg, err = readScene(files[0])
		return err
	}, func() {
		if bg != nil {
			g.backdrop = bg
		}
	})
}

func (g *Gui) sceneControls(r *Rect) {
	p := &g.viewport
	row := r.Top(g.n(28), g.n(8))
	button := "Image..."
	if g.backdrop != nil {
		button = g.backdrop.name
	}
	if g.button(row.Left(g.n(102), g.n(6)), "scene/image", button, look{tip: "Choose a PNG or JPEG level screenshot for this session"}) {
		g.after = append(g.after, g.pickScene)
	}
	if g.button(row.Left(g.n(54), g.n(12)), "scene/clear", "Clear", look{off: g.backdrop == nil, tip: "Return to the background color"}) {
		g.backdrop = nil
	}
	if row.W < g.n(320) {
		row = r.Top(g.n(28), g.n(8))
	}
	sizes := []int{50, 75, 0, 200}
	names := []string{"50%", "75%", "Native", "200%"}
	at := 2
	for i, scale := range sizes {
		if p.scale == scale {
			at = i
		}
	}
	box := row.Left(g.n(92), g.n(12))
	if i := g.choose(box, "scene/scale", names[at], names); i >= 0 {
		p.scale = sizes[i]
	}
	g.tooltip(box, "Internal render scale. 200% smooths edges up to 4 million pixels.")
	if row.W < g.n(190) {
		row = r.Top(g.n(28), g.n(8))
	}
	b := row.Left(g.n(72), g.n(8))
	p.metal, _ = g.check(b, "scene/metal", "Metal", p.metal)
	g.tooltip(b, "Approximate suit materials using available normal and glow maps in Textured and With edges")
	b = row.Left(g.n(110), g.n(6))
	p.orbit, _ = g.check(b, "scene/orbit", "Orbit light", p.orbit)
	g.tooltip(b, "Animate the model light. World lighting stays fixed.")
	if row.W >= g.n(92) {
		extra := g.n(34)
		if g.renderer != nil && g.wrapLevelPicker(r.W) {
			extra += g.n(34)
		}
		if g.scenery != nil && g.renderer != nil {
			extra += g.n(34)
		}
		w, h := renderSize(r.W, max(1, r.H-extra), p.scale)
		label := itoa(w) + " × " + itoa(h)
		if p.scale == 200 && w == r.W {
			label = "Capped at native"
		}
		g.labelIn(g.sans, row, label, g.th.Dim, right, 12)
	}
}

func (v *MeshView) clearScene() {
	clear(v.z)
	if v.backdrop == nil {
		for i := range v.pix {
			v.pix[i] = uint32(v.style.background)
		}
		return
	}
	if v.behind == nil || v.clearColor != v.style.background {
		c := NewCanvas(v.w, v.h)
		v.clearColor = v.style.background
		c.Fill(c.clip, v.clearColor)
		im := v.backdrop.im
		w, h := float64(im.Rect.Dx()), float64(im.Rect.Dy())
		z := max(float64(v.w)/w, float64(v.h)/h)
		c.Image(im, (float64(v.w)-w*z)/2, (float64(v.h)-h*z)/2, z)
		v.behind = c.Pix
	}
	copy(v.pix, v.behind)
}

func renderSize(w, h, scale int) (int, int) {
	switch scale {
	case 50, 75:
		return max(1, w*scale/100), max(1, h*scale/100)
	case 200:
		if w*h <= 1000000 {
			return w * 2, h * 2
		}
	}
	return w, h
}

var sceneStart = time.Now()

func (g *Gui) scenePixels(v *MeshView, w, h int) []uint32 {
	backdrop := g.backdrop
	if bg := g.scenery; backdrop == nil && bg != nil && bg.world != nil && bg.world.showSky {
		backdrop = bg.world.sky
	}
	if v.backdrop != backdrop {
		v.backdrop, v.behind, v.fresh = backdrop, nil, false
	}
	if v.world == nil && v.style.orbit && v.mode != 3 {
		const tick = time.Second / 24
		phase := int64(time.Since(sceneStart) / tick)
		if phase != v.phase || v.sun == [3]float64{} {
			v.phase, v.fresh = phase, false
			a := float64(phase%288) * (2 * math.Pi / 288)
			v.sun = [3]float64{.82 * math.Sin(a), .57, .82 * math.Cos(a)}
		}
		g.again(tick)
	}
	rw, rh := renderSize(w, h, v.style.scale)
	pix := g.renderMesh(v, rw, rh)
	if rw == w && rh == h {
		v.resolved = nil
		return pix
	}
	if len(v.resolved) != w*h {
		v.resolved = make([]uint32, w*h)
	}
	parallel(h, func(lo, hi int) {
		for y := lo; y < hi; y++ {
			dst := v.resolved[y*w : (y+1)*w]
			if rw == 2*w {
				for x := range dst {
					i := 2*y*rw + 2*x
					a, b, c, d := pix[i], pix[i+1], pix[i+rw], pix[i+rw+1]
					const rb = 0xff00ff
					sum := (a & rb) + (b & rb) + (c & rb) + (d & rb)
					green := (a & 0xff00) + (b & 0xff00) + (c & 0xff00) + (d & 0xff00)
					dst[x] = (sum>>2)&rb | (green>>2)&0xff00
				}
			} else {
				src := pix[((2*y+1)*rh/(2*h))*rw:]
				for x := range dst {
					dst[x] = src[(2*x+1)*rw/(2*w)]
				}
			}
		}
	})
	return v.resolved
}

// Match ARC's suit-film conventions for normal, glow and gloss channels.
// This is a software approximation, not an Xbox shader interpreter.
type sceneMaterial struct {
	normal, mask *mipTexture
	tangents     [][4]float32
	alpha        bool
}

func (v *MeshView) loadMaterials(a *App, pkg *Package) {
	v.materials = make([]sceneMaterial, len(v.m.Parts))
	v.fresh = false
	cache := make(map[*Object]*mipTexture)
	for i, p := range v.m.Parts {
		m := &v.materials[i]
		if p.UVs == nil {
			continue
		}
		if d := v.tex[p.Texture]; d != nil {
			pixels := d.levels[0].Pix
			for j := 3; j < len(pixels); j += 4 {
				if pixels[j] != 255 {
					m.alpha = true
					break
				}
			}
		}
		if pkg == nil || p.Material < 0 || p.Material >= len(pkg.Objects) || pkg.Objects[p.Material] == nil {
			continue
		}
		for _, id := range pkg.Links(pkg.Objects[p.Material]) {
			o := pkg.ByID[id]
			if o == nil || o.Kind() != kTexture {
				continue
			}
			var dst **mipTexture
			switch name := strings.ToLower(o.Name); {
			case strings.HasSuffix(name, "_normal") && p.Normals != nil:
				dst = &m.normal
			case strings.HasSuffix(name, "_mask"):
				dst = &m.mask
			default:
				continue
			}
			if *dst != nil {
				continue
			}
			if _, ok := cache[o]; !ok {
				cache[o] = nil
				if im, err := a.Picture(pkg, o, -1, 0); err == nil {
					cache[o] = newMipTexture(im)
				}
			}
			*dst = cache[o]
		}
		if m.normal != nil {
			m.tangents = p.tangents()
		}
	}
}

func (c *camera) direction(n vec3) vec3 {
	d := [3]float64{float64(n[0]), float64(n[1]), float64(n[2])}
	return vec3{float32(dot3(d, c.r)), float32(dot3(d, c.u)), float32(dot3(d, c.b))}
}

func (m *sceneMaterial) pixel(view *MeshView, tri *[3]corner, weights [3]float32, tex *mipTexture, level int, u, v float32) uint32 {
	var n, tan vec3
	var hand float32
	for i, w := range weights {
		n = n.add(tri[i].n.times(w))
		if m.normal != nil {
			tan = tan.add(tri[i].tan.times(w))
			hand += tri[i].sign * w
		}
	}
	n = n.unit()
	if m.normal != nil && tan.dot(tan) > .001 {
		r, g, _, _ := texel(m.normal, level, u, v)
		r, g = r/127.5-1, g/127.5-1
		tan = tan.add(n.times(-n.dot(tan))).unit()
		side := vec3(cross([3]float32(n), [3]float32(tan)))
		if hand < 0 {
			side = side.times(-1)
		}
		z := float32(math.Sqrt(float64(max(.05, 1-r*r-g*g))))
		n = tan.times(r).add(side.times(g)).add(n.times(z)).unit()
	}
	if n[2] < 0 {
		n = n.times(-1)
	}
	own, shine := vec3{184, 189, 199}, float32(.45)
	if tex != nil {
		r, g, b, a := texel(tex, level, u, v)
		own = vec3{r, g, b}
		if m.alpha {
			shine = .12 + .75*a/255
		}
	}
	dir := lightA
	if view.style.orbit {
		dir = view.sun
	}
	light := float32(view.lighting([3]float64{float64(n[0]), float64(n[1]), float64(n[2])}))
	refl := n.times(2 * n[2]).add(vec3{0, 0, -1})
	spec := max(float32(0), refl.dot(vec3{float32(dir[0]), float32(dir[1]), float32(dir[2])}))
	spec *= spec
	spec *= spec
	spec *= spec
	edge := 1 - n[2]
	mirror := (around(refl)*(.55+.45*edge*edge) + spec*spec) * shine * float32(view.style.light) / 150
	col := own.times(light + mirror).add(vec3{108, 118, 128}.times(mirror)).add(vec3{32, 58, 72}.times(edge * edge * edge))
	if m.mask != nil {
		r, _, _, _ := texel(m.mask, level, u, v)
		glow := max(0, r-30) / 225
		col = col.times(1 - glow).add(vec3{215, 245, 255}.times(glow))
	}
	channel := func(x float32) uint32 { return uint32(max(0, min(255, x))) }
	return channel(col[0])<<16 | channel(col[1])<<8 | channel(col[2])
}
