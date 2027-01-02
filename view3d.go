// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"image"
	"math"
	"sync"
)

// MeshView shares camera and overlay state between the CPU and GPU previews.
type MeshView struct {
	world       *levelWorld
	instances   [][]worldMatrix
	groups      []sceneGroup
	shifts      [][3]float32
	environment sceneLight
	lightingGPU sceneLight

	values     []gpuMaterial
	useValues  bool
	offset     [3]float64 // Scenery translation in foreground model diagonals.
	materials  []sceneMaterial
	backdrop   *sceneImage
	behind     []uint32
	clearColor Color
	resolved   []uint32
	sun        [3]float64
	phase      int64
	style      previewOptions
	m          *Model
	tex        map[int]*mipTexture
	off        []bool // Parts that are hidden.
	edges      [][][2]uint32
	mode       int // 0 textured, 1 solid, 2 with edges, 3 edges.
	bones      bool
	yaw, pitch float64
	dist, size float64
	mid        [3]float64
	lo, hi     [3]float32

	pix   []uint32
	z     []float32
	w, h  int
	fresh bool
	onGPU bool
}

// mipTexture is a picture and its smaller versions.
type mipTexture struct{ levels []*image.NRGBA }

func newMipTexture(im *image.NRGBA) *mipTexture {
	t := &mipTexture{}
	for {
		t.levels = append(t.levels, im)
		w, h := im.Rect.Dx(), im.Rect.Dy()
		if w <= 1 && h <= 1 {
			return t
		}
		im = resample(im, max(1, w/2), max(1, h/2), false)
	}
}

func NewMeshView(m *Model) *MeshView {
	v := &MeshView{style: defaultPreview(), m: m, tex: map[int]*mipTexture{}, off: make([]bool, len(m.Parts)), edges: make([][][2]uint32, len(m.Parts))}
	for i := range v.lo {
		v.lo[i], v.hi[i] = math.MaxFloat32, -math.MaxFloat32
	}
	for _, p := range m.Parts {
		lo, hi := bounds(p.Positions)
		for k := range lo {
			v.lo[k], v.hi[k] = min(v.lo[k], lo[k]), max(v.hi[k], hi[k])
		}
	}
	v.Fit()
	return v
}

func (v *MeshView) Fit() {
	s := 0.0
	for k := range v.mid {
		v.mid[k] = float64(v.lo[k]+v.hi[k]) / 2
		s += float64(v.hi[k]-v.lo[k]) * float64(v.hi[k]-v.lo[k])
	}
	v.size = max(1e-3, math.Sqrt(s))
	v.dist, v.yaw, v.pitch, v.fresh = v.size*1.25, .5, .18, false
}

func (v *MeshView) axes() (r, u, b [3]float64) {
	cy, sy, cp, sp := math.Cos(v.yaw), math.Sin(v.yaw), math.Cos(v.pitch), math.Sin(v.pitch)
	b = [3]float64{sy * cp, sp, cy * cp}
	r = [3]float64{cy, 0, -sy}
	u = [3]float64{b[1]*r[2] - b[2]*r[1], b[2]*r[0] - b[0]*r[2], b[0]*r[1] - b[1]*r[0]}
	return
}

func (v *MeshView) Turn(dx, dy float64) {
	v.yaw -= dx * .008
	v.pitch = max(-1.55, min(1.55, v.pitch+dy*.008))
	v.fresh = false
}

func (v *MeshView) Move(dx, dy float64) {
	r, u, _ := v.axes()
	s := v.dist / float64(max(1, v.h)) * .9
	for k := range v.mid {
		v.mid[k] += (-dx*r[k] + dy*u[k]) * s
	}
	v.fresh = false
}

func (v *MeshView) Zoom(f float64) {
	closest := v.size * .02
	if v.world != nil {
		closest = max(.1, v.size*.0001)
	}
	v.dist = max(closest, min(v.size*40, v.dist*f))
	v.fresh = false
}

type camera struct {
	r, u, b, eye [3]float64
	f, cx, cy    float64
	near         float64
}

func dot3(a, b [3]float64) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }

type corner struct {
	x, y, z float64 // Place in front of the camera.
	u, v    float64
	l       float64 // Light.
	n, tan  vec3
	sign    float32
}

func (c *camera) see(p [3]float64) corner {
	d := [3]float64{p[0] - c.eye[0], p[1] - c.eye[1], p[2] - c.eye[2]}
	return corner{x: dot3(d, c.r), y: dot3(d, c.u), z: -dot3(d, c.b)}
}

var lightA = [3]float64{.366, .576, .731}
var lightB = [3]float64{-.93, -.116, .349}

func shade(n [3]float64) float64 {
	return .38 + .62*max(0, dot3(n, lightA)) + .18*max(0, dot3(n, lightB))
}

// Draw gives the picture for a size. It is only made again when something changed.
func (v *MeshView) Draw(w, h int) []uint32 {
	pix, _ := v.drawMeshPixels(w, h, nil, nil, 0)
	return pix
}

func (v *MeshView) drawMeshPixels(w, h int, renderer meshRenderer, scenery *MeshView, scale float64) ([]uint32, error) {
	if gpu := renderer != nil; gpu != v.onGPU {
		v.onGPU, v.fresh = gpu, false
	}
	if v.fresh && v.w == w && v.h == h {
		return v.pix, nil
	}
	if v.w != w || v.h != h {
		v.behind = nil
		v.w, v.h = w, h
		v.pix = make([]uint32, w*h)
	}
	// GL supplies depth, including picking. Only the software rasterizer
	// needs this buffer, including a same-size retry after a driver failure.
	if renderer != nil {
		v.z = nil
	} else if len(v.z) != w*h {
		v.z = make([]float32, w*h)
	}
	v.fresh = true
	v.clearScene()
	c := &camera{near: max(v.dist*.005, v.size*1e-4)}
	if v.world != nil {
		c.near = max(.005, v.dist*.002)
	}
	c.r, c.u, c.b = v.axes()
	for k := range c.eye {
		c.eye[k] = v.mid[k] + c.b[k]*v.dist
	}
	c.f = float64(h) / 2 / math.Tan(.375)
	c.cx, c.cy = float64(w)/2, float64(h)/2
	if v.style.grid {
		v.grid(c)
	}

	if renderer != nil {
		if err := renderer.draw(v, c, scenery, scale); err != nil {
			v.fresh = false
			return nil, err
		}
	} else {
		v.rasterize(c, h)
	}
	v.drawBones(c, w, h)
	return v.pix, nil
}

// The software fallback may receive the same invalid part that just
// failed a GPU upload. Skip bad faces in both shaded and wireframe modes.
func previewFaceOK(indices []uint32, vertices int) bool {
	return uint64(max(indices[0], indices[1], indices[2])) < uint64(vertices)
}

func (v *MeshView) rasterize(c *camera, h int) {
	// The lines of the picture are shared out, and every part draws only its own.
	type job struct {
		t   [3]corner
		tex *mipTexture
		mat *sceneMaterial
	}
	var jobs []job
	for pi, p := range v.m.Parts {
		if v.off[pi] || v.mode == 3 {
			continue
		}
		var mat *sceneMaterial
		if v.style.metal && v.mode != 1 && pi < len(v.materials) {
			mat = &v.materials[pi]
		}
		tex := v.tex[p.Texture]
		if v.mode == 1 || p.UVs == nil {
			tex = nil
		}
		n := len(p.Positions) / 3
		seen := make([]corner, n)
		for i := range seen {
			q := p.Positions[3*i:]
			s := c.see([3]float64{float64(q[0]), float64(q[1]), float64(q[2])})
			if len(p.UVs) >= 2*i+2 {
				s.u, s.v = float64(p.UVs[2*i]), float64(p.UVs[2*i+1])
			}
			s.l = -1
			if len(p.Normals) >= 3*i+3 {
				m := [3]float64{float64(p.Normals[3*i]), float64(p.Normals[3*i+1]), float64(p.Normals[3*i+2])}
				if l := math.Sqrt(dot3(m, m)); l > .1 {
					s.l = v.lighting([3]float64{dot3(m, c.r) / l, dot3(m, c.u) / l, dot3(m, c.b) / l})
				}
			}
			if mat != nil && s.l >= 0 {
				s.n = c.direction(vec3(p.Normals[3*i : 3*i+3]))
				if i < len(mat.tangents) {
					t := mat.tangents[i]
					s.tan, s.sign = c.direction(vec3(t[:3])), t[3]
				}
			}
			seen[i] = s
		}
		for i := 0; i+2 < len(p.Tris); i += 3 {
			if !previewFaceOK(p.Tris[i:], n) {
				continue
			}
			t := [3]corner{seen[p.Tris[i]], seen[p.Tris[i+1]], seen[p.Tris[i+2]]}
			if t[0].l < 0 || t[1].l < 0 || t[2].l < 0 {
				// Without normals the side itself has the light.
				a := [3]float64{t[1].x - t[0].x, t[1].y - t[0].y, t[0].z - t[1].z}
				b := [3]float64{t[2].x - t[0].x, t[2].y - t[0].y, t[0].z - t[2].z}
				m := [3]float64{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
				l := math.Sqrt(dot3(m, m))
				if l == 0 {
					continue
				}
				if m[2] < 0 {
					l = -l
				}
				s := v.lighting([3]float64{m[0] / l, m[1] / l, m[2] / l})
				for j := range t {
					t[j].l = s
					t[j].n = vec3{float32(m[0] / l), float32(m[1] / l), float32(m[2] / l)}
				}
			}
			clipNear(t, c.near, func(a, b, d corner) { jobs = append(jobs, job{[3]corner{a, b, d}, tex, mat}) })
		}
	}
	const bands = 8
	var wg sync.WaitGroup
	for k := 0; k < bands; k++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				v.triangle(c, &jobs[i].t, jobs[i].tex, jobs[i].mat, h*k/bands, h*(k+1)/bands)
			}
		}()
	}
	wg.Wait()
	if v.mode >= 2 {
		for pi, p := range v.m.Parts {
			if !v.off[pi] {
				v.wires(c, pi, p)
			}
		}
	}
}

func (v *MeshView) drawBones(c *camera, w, h int) {
	if v.bones {
		for _, b := range v.m.Bones {
			at := c.see([3]float64{float64(b.Pos[0]), float64(b.Pos[1]), float64(b.Pos[2])})
			if b.Parent > 0 {
				o := v.m.Bones[b.Parent].Pos
				v.line(c, at, c.see([3]float64{float64(o[0]), float64(o[1]), float64(o[2])}), 0xffb34d, true, 1)
			}
			if at.z > c.near {
				x, y := int(c.cx+at.x/at.z*c.f), int(c.cy-at.y/at.z*c.f)
				for j := -2; j <= 2; j++ {
					for i := -2; i <= 2; i++ {
						if x+i >= 0 && y+j >= 0 && x+i < w && y+j < h {
							v.pix[(y+j)*w+x+i] = 0xffb34d
						}
					}
				}
			}
		}
	}
}

func lerpCorner(a, b corner, t float64) corner {
	m := func(x, y float64) float64 { return x + (y-x)*t }
	return corner{m(a.x, b.x), m(a.y, b.y), m(a.z, b.z), m(a.u, b.u), m(a.v, b.v), m(a.l, b.l),
		a.n.times(float32(1-t)).add(b.n.times(float32(t))),
		a.tan.times(float32(1-t)).add(b.tan.times(float32(t))),
		float32(m(float64(a.sign), float64(b.sign)))}
}

// clipNear cuts off what is behind the camera.
func clipNear(t [3]corner, near float64, f func(a, b, c corner)) {
	if t[0].z >= near && t[1].z >= near && t[2].z >= near {
		f(t[0], t[1], t[2])
		return
	}
	var out []corner
	for i := range t {
		a, b := t[i], t[(i+1)%3]
		if a.z >= near {
			out = append(out, a)
		}
		if a.z >= near != (b.z >= near) {
			out = append(out, lerpCorner(a, b, (near-a.z)/(b.z-a.z)))
		}
	}
	for i := 2; i < len(out); i++ {
		f(out[0], out[i-1], out[i])
	}
}

func (v *MeshView) triangle(c *camera, t *[3]corner, tex *mipTexture, mat *sceneMaterial, top, bottom int) {
	var x, y, iz, uz, vz, lz [3]float64
	for i, p := range t {
		iz[i] = 1 / p.z
		x[i], y[i] = c.cx+p.x*iz[i]*c.f, c.cy-p.y*iz[i]*c.f
		uz[i], vz[i], lz[i] = p.u*iz[i], p.v*iz[i], p.l*iz[i]
	}
	y0 := max(top, int(math.Ceil(min(y[0], y[1], y[2])-.5)))
	y1 := min(bottom-1, int(math.Floor(max(y[0], y[1], y[2])-.5)))
	x0 := max(0, int(math.Ceil(min(x[0], x[1], x[2])-.5)))
	x1 := min(v.w-1, int(math.Floor(max(x[0], x[1], x[2])-.5)))
	if y0 > y1 || x0 > x1 {
		return
	}
	area := (x[1]-x[0])*(y[2]-y[0]) - (x[2]-x[0])*(y[1]-y[0])
	if area == 0 {
		return
	}
	// The share of each corner grows evenly to the right and down.
	var dx, dy, at [3]float64
	for i := range dx {
		j, k := (i+1)%3, (i+2)%3
		dx[i], dy[i] = (y[j]-y[k])/area, (x[k]-x[j])/area
		at[i] = ((x[j]-float64(x0)-.5)*(y[k]-float64(y0)-.5) - (x[k]-float64(x0)-.5)*(y[j]-float64(y0)-.5)) / area
	}
	sum := func(w, q *[3]float64) float64 { return w[0]*q[0] + w[1]*q[1] + w[2]*q[2] }
	zx, ux, vx, lx := sum(&dx, &iz), sum(&dx, &uz), sum(&dx, &vz), sum(&dx, &lz)
	var im *image.NRGBA
	level := 0
	if tex != nil {
		// A smaller version when many points of the picture fall on one pixel.
		big := tex.levels[0]
		W, H := float64(big.Rect.Dx()), float64(big.Rect.Dy())
		ta := math.Abs((t[1].u-t[0].u)*(t[2].v-t[0].v)-(t[2].u-t[0].u)*(t[1].v-t[0].v)) * W * H
		lod := math.Log2(max(1, ta/math.Abs(area))) / 2
		level = min(len(tex.levels)-1, int(lod+.3))
		im = tex.levels[level]
	}
	for py := y0; py <= y1; py++ {
		d := float64(py - y0)
		w := [3]float64{at[0] + dy[0]*d, at[1] + dy[1]*d, at[2] + dy[2]*d}
		// Where the line enters and leaves the triangle.
		a, b := 0.0, float64(x1-x0)
		for i := range w {
			if dx[i] > 0 {
				a = max(a, -w[i]/dx[i])
			} else if dx[i] < 0 {
				b = min(b, -w[i]/dx[i])
			} else if w[i] < 0 {
				b = -1
			}
		}
		if a > b {
			continue
		}
		s := math.Ceil(a)
		n := int(math.Floor(b) - s)
		for i := range w {
			w[i] += dx[i] * s
		}
		z, uu, vv, ll := sum(&w, &iz), sum(&w, &uz), sum(&w, &vz), sum(&w, &lz)
		row := py*v.w + x0 + int(s)
		for i := 0; i <= n; i++ {
			if float32(z) > v.z[row+i] {
				v.z[row+i] = float32(z)
				k := 1 / z
				if mat != nil {
					var weights [3]float32
					for j := range weights {
						weights[j] = float32((w[j] + dx[j]*float64(i)) * iz[j] * k)
					}
					v.pix[row+i] = mat.pixel(v, t, weights, tex, level, float32(uu*k), float32(vv*k))
				} else {
					l := ll * k
					r, g, b := 184.0, 189.0, 199.0
					if im != nil {
						r, g, b = sample(im, uu*k, vv*k)
					}
					v.pix[row+i] = uint32(min(255, r*l))<<16 | uint32(min(255, g*l))<<8 | uint32(min(255, b*l))
				}
			}
			z += zx
			uu += ux
			vv += vx
			ll += lx
		}
	}
}

// sample gives the color of a picture that repeats, between its points.
func sample(im *image.NRGBA, u, v float64) (r, g, b float64) {
	W, H := im.Rect.Dx(), im.Rect.Dy()
	x, y := (u-math.Floor(u))*float64(W)-.5, (v-math.Floor(v))*float64(H)-.5
	x0, y0 := int(math.Floor(x)), int(math.Floor(y))
	fx, fy := x-float64(x0), y-float64(y0)
	x1, y1 := x0+1, y0+1
	if x0 < 0 {
		x0 = W - 1
	}
	if y0 < 0 {
		y0 = H - 1
	}
	if x1 >= W {
		x1 = 0
	}
	if y1 >= H {
		y1 = 0
	}
	if x0 >= W || y0 >= H || x1 < 0 || y1 < 0 {
		return
	}
	add := func(x, y int, w float64) {
		p := im.Pix[y*im.Stride+4*x:]
		r += float64(p[0]) * w
		g += float64(p[1]) * w
		b += float64(p[2]) * w
	}
	add(x0, y0, (1-fx)*(1-fy))
	add(x1, y0, fx*(1-fy))
	add(x0, y1, (1-fx)*fy)
	add(x1, y1, fx*fy)
	return
}

// line draws from one place to another. Without top, things in front hide it.
func (v *MeshView) line(c *camera, a, b corner, col uint32, top bool, strength float32) {
	if a.z < c.near && b.z < c.near {
		return
	}
	if a.z < c.near {
		a = lerpCorner(a, b, (c.near-a.z)/(b.z-a.z))
	} else if b.z < c.near {
		b = lerpCorner(b, a, (c.near-b.z)/(a.z-b.z))
	}
	x0, y0, x1, y1 := c.cx+a.x/a.z*c.f, c.cy-a.y/a.z*c.f, c.cx+b.x/b.z*c.f, c.cy-b.y/b.z*c.f
	// Only the part inside of the picture.
	t0, t1 := 0.0, 1.0
	for _, e := range [][2]float64{{x0 - x1, x0}, {x1 - x0, float64(v.w-1) - x0}, {y0 - y1, y0}, {y1 - y0, float64(v.h-1) - y0}} {
		if e[0] == 0 {
			if e[1] < 0 {
				return
			}
		} else if r := e[1] / e[0]; e[0] < 0 {
			t0 = max(t0, r)
		} else {
			t1 = min(t1, r)
		}
	}
	if t0 > t1 {
		return
	}
	dx, dy, dz := x1-x0, y1-y0, 1/b.z-1/a.z
	n := int(max(math.Abs(dx), math.Abs(dy))*(t1-t0)) + 1
	for i := 0; i <= n; i++ {
		t := t0 + (t1-t0)*float64(i)/float64(n)
		x, y := int(x0+dx*t), int(y0+dy*t)
		if x < 0 || y < 0 || x >= v.w || y >= v.h {
			continue
		}
		p := y*v.w + x
		if top || float32((1/a.z+dz*t)*1.002) >= v.z[p] {
			v.pix[p] = uint32(mixColor(Color(v.pix[p]), Color(col), strength))
		}
	}
}

func (v *MeshView) wires(c *camera, pi int, p *MeshPart) {
	if v.edges[pi] == nil {
		seen := make(map[uint64]bool, len(p.Tris))
		l := make([][2]uint32, 0, len(p.Tris))
		for i := 0; i+2 < len(p.Tris); i += 3 {
			if !previewFaceOK(p.Tris[i:], len(p.Positions)/3) {
				continue
			}
			for k := 0; k < 3; k++ {
				a, b := p.Tris[i+k], p.Tris[i+(k+1)%3]
				if a > b {
					a, b = b, a
				}
				if key := uint64(a)<<32 | uint64(b); !seen[key] {
					seen[key] = true
					l = append(l, [2]uint32{a, b})
				}
			}
		}
		v.edges[pi] = l
	}
	at := make([]corner, len(p.Positions)/3)
	for i := range at {
		q := p.Positions[3*i:]
		at[i] = c.see([3]float64{float64(q[0]), float64(q[1]), float64(q[2])})
	}
	s := float32(.35)
	if v.mode == 3 {
		s = .8
	}
	for _, e := range v.edges[pi] {
		v.line(c, at[e[0]], at[e[1]], 0x6fe3ff, false, s)
	}
}

func (v *MeshView) grid(c *camera) {
	bg := v.style.background
	target := Color(0xffffff)
	if 299*(bg>>16)+587*((bg>>8)&255)+114*(bg&255) > 128000 {
		target = 0
	}
	line := uint32(mixColor(bg, target, .17))
	st := math.Pow(10, math.Floor(math.Log10(v.size))) / 2
	y := float64(v.lo[1])
	mx := math.Round(float64(v.lo[0]+v.hi[0])/2/st) * st
	mz := math.Round(float64(v.lo[2]+v.hi[2])/2/st) * st
	for i := -10; i <= 10; i++ {
		d := float64(i) * st
		v.line(c, c.see([3]float64{mx - 10*st, y, mz + d}), c.see([3]float64{mx + 10*st, y, mz + d}), line, true, 1)
		v.line(c, c.see([3]float64{mx + d, y, mz - 10*st}), c.see([3]float64{mx + d, y, mz + 10*st}), line, true, 1)
	}
}

// Preview settings are independent of the package, film and hologram renderers.
type previewOptions struct {
	scale      int
	metal      bool
	orbit      bool
	light      int
	background Color
	grid       bool
}

func defaultPreview() previewOptions {
	return previewOptions{light: 150, background: 0x12141a, grid: true}
}

func (v *MeshView) setPreview(style previewOptions) {
	if v.style != style {
		v.style, v.fresh = style, false
	}
}

func (v *MeshView) lighting(n [3]float64) float64 {
	base := shade(n)
	if v.style.orbit {
		base = .38 + .62*max(0, dot3(n, v.sun)) + .18*max(0, dot3(n, lightB))
	}
	gain := float64(v.style.light) / 100
	if gain <= 1 {
		return base * gain
	}
	// Lift the shaded side more than the highlights. At 100% use the
	// original result, including its directional and fill light balance.
	return base * (1 + (gain-1)*(1-.6*min(1, base)))
}
