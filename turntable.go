// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"errors"
	"image"
	"io"
	"math"
	"strings"
)

// A turntable is the film of a suit for the suit menu, made from its model: the
// suit stands with its arms down and turns around, like in the films of the game.

type vec3 [3]float32

func (a vec3) add(b vec3) vec3      { return vec3{a[0] + b[0], a[1] + b[1], a[2] + b[2]} }
func (a vec3) times(k float32) vec3 { return vec3{a[0] * k, a[1] * k, a[2] * k} }
func (a vec3) dot(b vec3) float32   { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }
func (a vec3) unit() vec3           { return vec3(norm([3]float32(a))) }
func (a vec3) turned(s, c float32) vec3 { // Around the upright axis.
	return vec3{a[0]*c + a[2]*s, a[1], a[2]*c - a[0]*s}
}

type turnVertex struct {
	p, n, t vec3
	h       float32 // The side of the third axis.
	u, v    float32
}

type turnTri struct {
	v                [3]int32
	diffuse, normals *mipTexture
	glow             *mipTexture
}

type turntable struct {
	verts  []turnVertex
	tris   []turnTri
	colors bool // Its own colors instead of the blue of the game.
	glossy bool // It mirrors the lights around it.
	shine  map[*mipTexture]bool
	mid    vec3
	scale  float32 // Pixels for a unit, at twice the size.
	tall   float32
	wide   float32         // From the middle to what sticks out the most.
	bones  map[string]vec3 // Where they are after posing.
	core   vec3            // The light in the chest.
	far    float32         // How far away the camera is.

	place []vec3 // Of every vertex in the picture.
	z     []float32
	id    []int32
	share [][2]float32
}

const turnW, turnH = suitFilmW * 2, suitFilmH * 2

// armPose has the degrees that the arms and legs of the models are turned by. They
// come with their arms straight out to the sides.
type armPose struct{ shoulder, arm, elbow, hand, leg float64 }

var suitPose, widePose = armPose{-9, -75, 3, -11, 0}, armPose{0, -71, -5, 8, 0}

// posed turns bones around their own place. Every bone moves with its parent.
func posed(m *Model, wide bool) [][12]float32 {
	q := suitPose
	if wide {
		q = widePose
	}
	// Around which axis, and by how many degrees.
	turns := map[string][2]float64{"Clav1": {2, q.shoulder}, "Arm1": {2, q.arm}, "Arm2": {2, q.elbow}, "Hand1": {2, q.hand}, "Leg1": {2, q.leg}, "Foot1": {2, -q.leg}}
	out := make([][12]float32, len(m.Bones))
	for i, b := range m.Bones {
		t := [12]float32{0: 1, 5: 1, 10: 1}
		if b.Parent >= 0 {
			t = out[b.Parent]
		}
		for _, side := range [2]string{"L1_", "R1_"} {
			x, ok := turns[strings.TrimPrefix(b.Name, "GAME_"+side)]
			if !ok || !strings.HasPrefix(b.Name, "GAME_"+side) {
				continue
			}
			a := x[1] * math.Pi / 180
			if side == "R1_" {
				a = -a
			}
			s, c := float32(math.Sin(a)), float32(math.Cos(a))
			r := [9]float32{c, -s, 0, s, c, 0, 0, 0, 1}
			if x[0] == 1 {
				r = [9]float32{c, 0, s, 0, 1, 0, -s, 0, c}
			}
			var q [12]float32
			for j := range 3 {
				for k := range 3 {
					for l := range 3 {
						q[j*4+k] += t[j*4+l] * r[l*3+k]
					}
				}
				// The place of the bone itself goes where its parent takes it.
				q[j*4+3] = t[j*4+3]
				for k := range 3 {
					q[j*4+3] += (t[j*4+k] - q[j*4+k]) * b.Pos[k]
				}
			}
			t = q
		}
		out[i] = t
	}
	return out
}

func (a *App) newTurntable(p *Package, colors bool) (*turntable, error) {
	kind := suitOf(p)
	if kind < 0 {
		return nil, errors.New("this package has no suit in it")
	}
	m, err := a.Model(p, p.ByName["IronMan"+suits[kind].part+"Model"])
	if err != nil {
		return nil, err
	}
	t := &turntable{colors: colors, shine: map[*mipTexture]bool{}}
	pose := posed(m, suits[kind].part == "_HulkBuster")
	t.bones = map[string]vec3{}
	for i, b := range m.Bones {
		q := &pose[i]
		at := vec3{q[3], q[7], q[11]}
		for j := range at {
			at[j] += q[j*4]*b.Pos[0] + q[j*4+1]*b.Pos[1] + q[j*4+2]*b.Pos[2]
		}
		t.bones[b.Name] = at
	}
	pics := map[*Object]*mipTexture{}
	picture := func(o *Object) *mipTexture {
		if o == nil {
			return nil
		}
		if x, ok := pics[o]; ok {
			return x
		}
		pics[o] = nil
		if im, err := a.Picture(p, o, -1, 0); err == nil {
			// Colors of what is clear still count, so the alpha is no weight here.
			pics[o] = newMipTexture(im)
			for i := 3; i < len(im.Pix); i += 4 {
				if im.Pix[i] != 255 {
					t.shine[pics[o]] = true // It tells how much every place shines.
					break
				}
			}
		}
		return pics[o]
	}
	for _, x := range m.Parts {
		if x.Normals == nil {
			x.makeNormals()
		}
		n := len(x.Positions) / 3
		var tangents [][4]float32
		if x.UVs != nil {
			tangents = x.tangents()
		}
		first := int32(len(t.verts))
		for i := range n {
			at := vec3(x.Positions[3*i : 3*i+3])
			v := turnVertex{p: at, n: vec3(x.Normals[3*i : 3*i+3])}
			if tangents != nil {
				v.t, v.h = vec3(tangents[i][:3]), tangents[i][3]
				v.u, v.v = x.UVs[2*i], x.UVs[2*i+1]
			}
			if x.Weights != nil && len(pose) > 0 {
				var q [12]float32
				sum := float32(0)
				for k := range 4 {
					w, b := float32(x.Weights[4*i+k]), int(x.Bones[4*i+k])
					if w == 0 || b >= len(pose) {
						continue
					}
					sum += w
					for j := range q {
						q[j] += pose[b][j] * w
					}
				}
				if sum > 0 {
					turn := func(d vec3) (o vec3) {
						for j := range o {
							o[j] = (q[j*4]*d[0] + q[j*4+1]*d[1] + q[j*4+2]*d[2]) / sum
						}
						return
					}
					v.p = turn(at).add(vec3{q[3] / sum, q[7] / sum, q[11] / sum})
					v.n, v.t = turn(v.n).unit(), turn(v.t).unit()
				}
			}
			t.verts = append(t.verts, v)
		}
		tri := turnTri{}
		if x.Texture >= 0 && x.Texture < len(p.Objects) {
			tri.diffuse = picture(p.Objects[x.Texture])
		}
		if x.Material >= 0 && x.Material < len(p.Objects) {
			for _, id := range p.Links(p.Objects[x.Material]) {
				o := p.ByID[id]
				if o == nil || o.Kind() != kTexture {
					continue
				}
				switch l := strings.ToLower(o.Name); {
				case strings.HasSuffix(l, "_normal") && tri.normals == nil:
					tri.normals = picture(o)
				case strings.HasSuffix(l, "_mask") && tri.glow == nil:
					tri.glow = picture(o)
				}
			}
		}
		for i := 0; i+2 < len(x.Tris); i += 3 {
			tri.v = [3]int32{first + int32(x.Tris[i]), first + int32(x.Tris[i+1]), first + int32(x.Tris[i+2])}
			t.tris = append(t.tris, tri)
		}
	}
	if len(t.tris) == 0 {
		return nil, errors.New("the suit has no model")
	}
	// It has to fit from every side.
	lo, hi := t.verts[0].p, t.verts[0].p
	for _, v := range t.verts {
		for k := range lo {
			lo[k], hi[k] = min(lo[k], v.p[k]), max(hi[k], v.p[k])
		}
	}
	t.mid = lo.add(hi).times(.5)
	t.mid[2] = 0 // The axis goes through the body and not through what sticks out.
	wide := float32(0)
	for _, v := range t.verts {
		d := v.p.add(t.mid.times(-1))
		wide = max(wide, d[0]*d[0]+d[2]*d[2])
	}
	wide = float32(math.Sqrt(float64(wide)))
	tall := hi[1] - lo[1]
	t.tall, t.wide = tall, wide
	t.far = 6 * max(tall, 2*wide)
	near := t.far / (t.far - wide) // What is close is a little larger.
	t.scale = min(turnH*.90/tall, turnW*.94/(2*wide*near)) / 1.02
	t.findCore()
	t.place = make([]vec3, len(t.verts))
	t.z, t.id, t.share = make([]float32, turnW*turnH), make([]int32, turnW*turnH), make([][2]float32, turnW*turnH)
	return t, nil
}

// around is what the metal mirrors: lights above and at both sides.
func around(r vec3) float32 {
	bump := func(x, at, w float32) float32 { x = (x - at) / w; return 1 / (1 + x*x*x*x) }
	top := max(0, min(1, (r[1]-.25)/.6))
	return .06 + .9*top*top + 1.5*bump(r[0], -.6, .2)*max(0, min(1, r[1]+.95)) + .8*bump(r[0], .82, .1) + .1*max(0, r[2])
}

// blueBehind is what lies behind the suits: brighter in the middle.
func blueBehind(x, y int) vec3 {
	const W, H = suitFilmW, suitFilmH
	dx, dy := (float64(x)+.5)/W*2-1, (float64(y)+.5)/H*2-1
	k := float32(math.Exp(-(dx*dx*1.6 + dy*dy*.9)))
	return vec3{9 * k, 40 + 36*k, 64 + 52*k}
}

// Frame draws the suit after a turn, over the background.
func (t *turntable) Frame(angle float64) *image.NRGBA { return t.over(angle, blueBehind) }

func (t *turntable) over(angle float64, behind func(x, y int) vec3) *image.NRGBA {
	s, c := float32(math.Sin(angle)), float32(math.Cos(angle))
	parallel(len(t.verts), func(a, b int) {
		for i := a; i < b; i++ {
			d := t.verts[i].p.add(t.mid.times(-1)).turned(s, c)
			k := t.far / (t.far - d[2]) * t.scale
			t.place[i] = vec3{turnW/2 + d[0]*k, turnH*.505 - d[1]*k, d[2]}
		}
	})
	const bands = 16
	parallelAll(bands, func(k int) { t.cover(turnH*k/bands, turnH*(k+1)/bands) })
	const W, H = suitFilmW, suitFilmH
	col, solid, glow := make([]vec3, W*H), make([]float32, W*H), make([]float32, W*H)
	parallelAll(8, func(k int) {
		for y := H * k / 8; y < H*(k+1)/8; y++ {
			for x := range W {
				var sum vec3
				n, g := float32(0), float32(0)
				for j := range 4 {
					i := (y*2+j>>1)*turnW + x*2 + j&1
					if t.id[i] >= 0 {
						q, e := t.color(i, s, c)
						sum = sum.add(q)
						g += e
						n++
					}
				}
				col[y*W+x], solid[y*W+x], glow[y*W+x] = sum.times(.25), n/4, g/4
			}
		}
	})
	halo, bloom := blurred(solid, W, H, 4), blurred(glow, W, H, 5)
	out := image.NewNRGBA(image.Rect(0, 0, W, H))
	for y := range H {
		for x := range W {
			i := y*W + x
			b := behind(x, y)
			b = b.add(vec3{95, 165, 190}.times(halo[i] * .75))
			b = b.times(1 - solid[i]).add(col[i])
			b = b.add(vec3{120, 190, 220}.times(min(1.2, bloom[i]*1.6)))
			for j := range 3 {
				out.Pix[i*4+j] = byte(max(0, min(255, b[j]+.5)))
			}
			out.Pix[i*4+3] = 255
		}
	}
	return out
}

// cover finds what is in front in some lines.
func (t *turntable) cover(top, bottom int) {
	for i := top * turnW; i < bottom*turnW; i++ {
		t.z[i], t.id[i] = -math.MaxFloat32, -1
	}
	for n := range t.tris {
		v := &t.tris[n].v
		a, b, c := t.place[v[0]], t.place[v[1]], t.place[v[2]]
		y0, y1 := max(top, int(math.Ceil(float64(min(a[1], b[1], c[1])-.5)))), min(bottom-1, int(math.Floor(float64(max(a[1], b[1], c[1])-.5))))
		if y0 > y1 {
			continue
		}
		x0, x1 := max(0, int(math.Ceil(float64(min(a[0], b[0], c[0])-.5)))), min(turnW-1, int(math.Floor(float64(max(a[0], b[0], c[0])-.5))))
		area := (b[0]-a[0])*(c[1]-a[1]) - (c[0]-a[0])*(b[1]-a[1])
		if area == 0 {
			continue
		}
		for y := y0; y <= y1; y++ {
			py := float32(y) + .5
			for x := x0; x <= x1; x++ {
				px := float32(x) + .5
				v := ((px-a[0])*(c[1]-a[1]) - (c[0]-a[0])*(py-a[1])) / area
				w := ((b[0]-a[0])*(py-a[1]) - (px-a[0])*(b[1]-a[1])) / area
				if v < 0 || w < 0 || v+w > 1 {
					continue
				}
				z := a[2] + (b[2]-a[2])*v + (c[2]-a[2])*w
				if i := y*turnW + x; z > t.z[i] {
					t.z[i], t.id[i], t.share[i] = z, int32(n), [2]float32{v, w}
				}
			}
		}
	}
}

func texel(m *mipTexture, level int, u, v float32) (r, g, b, a float32) {
	im := m.levels[min(level, len(m.levels)-1)]
	W, H := im.Rect.Dx(), im.Rect.Dy()
	x, y := (u-float32(math.Floor(float64(u))))*float32(W)-.5, (v-float32(math.Floor(float64(v))))*float32(H)-.5
	x0, y0 := int(math.Floor(float64(x))), int(math.Floor(float64(y)))
	fx, fy := x-float32(x0), y-float32(y0)
	for j := range 4 {
		w := (1 - fx) * (1 - fy)
		switch j {
		case 1:
			w = fx * (1 - fy)
		case 2:
			w = (1 - fx) * fy
		case 3:
			w = fx * fy
		}
		p := im.Pix[((y0+j>>1+H)%H)*im.Stride+((x0+j&1+W)%W)*4:][:4]
		r += float32(p[0]) * w
		g += float32(p[1]) * w
		b += float32(p[2]) * w
		a += float32(p[3]) * w
	}
	return
}

// color gives a point and how much it glows by itself.
func (t *turntable) color(i int, s, c float32) (vec3, float32) {
	x := &t.tris[t.id[i]]
	k := [3]float32{1 - t.share[i][0] - t.share[i][1], t.share[i][0], t.share[i][1]}
	var n, tan vec3
	var u, v, h float32
	for j, w := range k {
		q := &t.verts[x.v[j]]
		n, tan = n.add(q.n.times(w)), tan.add(q.t.times(w))
		u, v, h = u+q.u*w, v+q.v*w, h+q.h*w
	}
	// Smaller versions of a texture where it is far away.
	a, b, d := t.place[x.v[0]], t.place[x.v[1]], t.place[x.v[2]]
	area := (b[0]-a[0])*(d[1]-a[1]) - (d[0]-a[0])*(b[1]-a[1])
	p, q, o := &t.verts[x.v[0]], &t.verts[x.v[1]], &t.verts[x.v[2]]
	flat := (q.u-p.u)*(o.v-p.v) - (o.u-p.u)*(q.v-p.v)
	level := func(m *mipTexture) int {
		r := m.levels[0].Rect
		z := math.Abs(float64(flat/area)) * float64(r.Dx()*r.Dy())
		if !(z > 1) {
			return 0
		}
		return int(math.Log2(z)/2 + .3)
	}
	n = n.unit()
	if x.normals != nil {
		r, g, _, _ := texel(x.normals, level(x.normals), u, v)
		r, g = r/127.5-1, g/127.5-1
		tan = tan.add(n.times(-n.dot(tan))).unit()
		side := vec3(cross([3]float32(n), [3]float32(tan))).times(float32(math.Copysign(1, float64(h))))
		n = tan.times(r).add(side.times(g)).add(n.times(float32(math.Sqrt(float64(max(.05, 1-r*r-g*g))))))
	}
	n = n.unit().turned(s, c)
	if n[2] < 0 { // The other side of a thin plate.
		n = n.times(-1)
	}
	own := vec3{150, 150, 155}
	shine := float32(.45)
	if x.diffuse != nil {
		r, g, b, a := texel(x.diffuse, level(x.diffuse), u, v)
		own = vec3{r, g, b}
		if t.shine[x.diffuse] {
			shine = .12 + .75*a/255
		}
	}
	glow := float32(0)
	if x.glow != nil {
		r, _, _, _ := texel(x.glow, level(x.glow), u, v)
		glow = max(0, r-30) / 225
	}
	key := max(0, n.dot(vec3{-.5, .45, .74})+.12) / 1.12
	light := .05 + 1.02*key*key*(2-key) + .16*max(0, n.dot(vec3{.85, .3, .43}))
	edge := 1 - n[2]
	mirror := around(vec3{2 * n[2] * n[0], 2 * n[2] * n[1], 2*n[2]*n[2] - 1}) * shine * (.55 + .45*edge*edge)
	edge = edge * edge * edge
	if !t.glossy { // Dull, so the light has to make up for what the mirror gave.
		mirror = 0
		light = .1 + light*1.28
	}
	if t.colors {
		col := own.times(light * 1.5).add(own.times(mirror * 1.1)).add(vec3{215, 235, 255}.times(mirror * .5))
		col = col.add(vec3{70, 130, 160}.times(edge * .45))
		return col.times(1 - glow).add(vec3{215, 245, 255}.times(glow)), glow
	}
	lum := own.dot(vec3{.3, .59, .11}) / 255
	bright := float32(math.Pow(float64(lum), .6))*light*1.2 + mirror*1.05 + edge*.1
	// From dark blue to nearly white, as the films of the game have it.
	steps := [4]vec3{{5, 20, 34}, {58, 110, 142}, {146, 212, 240}, {240, 254, 255}}
	z := max(0, min(2.999, bright*2.3))
	j := int(z)
	col := steps[j].times(1 - z + float32(j)).add(steps[j+1].times(z - float32(j)))
	// A hint of its own colors.
	if lum > .01 {
		col = col.add(own.times(1 / lum / 255).add(vec3{-1, -1, -1}).times(24 * min(1, bright*1.5)))
	}
	return col.times(1 - glow).add(vec3{225, 250, 255}.times(glow)), glow
}

// blurred spreads a plane out by three rounds of averages.
func blurred(p []float32, w, h, r int) []float32 {
	a, b := append([]float32(nil), p...), make([]float32, len(p))
	line := func(from, to []float32, at, step, n int) {
		sum := float32(0)
		get := func(i int) float32 {
			if i < 0 || i >= n {
				return 0
			}
			return from[at+i*step]
		}
		for i := -r; i < r; i++ {
			sum += get(i)
		}
		for i := range n {
			sum += get(i + r)
			to[at+i*step] = sum / float32(2*r+1)
			sum -= get(i - r)
		}
	}
	for range 3 {
		for y := range h {
			line(a, b, y*w, 1, w)
		}
		for x := range w {
			line(b, a, x, w, h)
		}
	}
	return a
}

// findCore looks for the light in the chest: what glows in the middle of the front.
func (t *turntable) findCore() {
	t.core = t.bones["GAME_C1_Spine5"].add(vec3{0, -.04 * t.tall, .1 * t.tall})
	var sum vec3
	all := float32(0)
	for i := range t.tris {
		x := &t.tris[i]
		if x.glow == nil {
			continue
		}
		a, b, c := &t.verts[x.v[0]], &t.verts[x.v[1]], &t.verts[x.v[2]]
		mid := a.p.add(b.p).add(c.p).times(1. / 3)
		d := mid.add(t.core.times(-1))
		if d[0]*d[0]+d[1]*d[1] > .012*t.tall*t.tall || a.n[2]+b.n[2]+c.n[2] <= 0 || mid[2] < 0 {
			continue
		}
		g, _, _, _ := texel(x.glow, 0, (a.u+b.u+c.u)/3, (a.v+b.v+c.v)/3)
		if g < 128 {
			continue
		}
		e, f := b.p.add(a.p.times(-1)), c.p.add(a.p.times(-1))
		w := e[0]*f[1] - e[1]*f[0]
		if w < 0 {
			w = -w
		}
		sum, all = sum.add(mid.times(w)), all+w
	}
	if all > 0 {
		t.core = sum.times(1 / all)
	}
}

// closeUp is a part of the suit in a picture of its own.
func (t *turntable) closeUp(at vec3, size float32, angle float64, w, h int, behind func(x, y int) vec3) *image.NRGBA {
	mid, scale, far := t.mid, t.scale, t.far
	t.mid, t.scale, t.far = vec3{at[0], at[1], 0}, float32(h*2)/size, 20*t.tall
	const x0, y0 = suitFilmW / 2, suitFilmH / 2
	im := t.over(angle, func(x, y int) vec3 { return behind(x-x0+w/2, y-y0+h/2) })
	t.mid, t.scale, t.far = mid, scale, far
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		copy(out.Pix[y*out.Stride:][:w*4], im.Pix[im.PixOffset(x0-w/2, y0-h/2+y):])
	}
	return out
}

// suitFilm makes the film of a suit.
func (a *App) suitFilm(p *Package, s SuitInfo, to string, say func(string)) error {
	return a.MakeFilm(filmPlan{W: suitFilmW, H: suitFilmH, Fit: fitStretch, Source: func() (*filmSource, error) { return a.suitSource(p, s) }}, to, say)
}

// turnStops are where the suit is in the films of the game: the picture and the
// degrees. It turns by 6 degrees with every picture, and stands still for half a
// second at both sides, at the back and at the front.
var turnStops = [][2]int{{0, 0}, {15, 90}, {30, 90}, {60, 270}, {75, 270}, {120, 540}, {135, 540}, {165, 720}, {180, 720}}

func turnAngle(i int) float64 {
	for k := 1; k < len(turnStops); k++ {
		if a, b := turnStops[k-1], turnStops[k]; i < b[0] {
			return float64(a[1]) + float64((b[1]-a[1])*(i-a[0]))/float64(b[0]-a[0])
		}
	}
	return 0
}

// suitSource shows the suit from all sides in six seconds.
func (a *App) suitSource(p *Package, s SuitInfo) (*filmSource, error) {
	t, err := a.newTurntable(p, s.made() == filmColors)
	if err != nil {
		return nil, err
	}
	t.glossy = s.Shine
	var l *suitLabels
	if !s.Plain {
		l = a.newLabels(t, p, s)
	}
	n, i := turnStops[len(turnStops)-1][0], 0
	var last *image.NRGBA
	was := -1.
	return &filmSource{W: suitFilmW, H: suitFilmH, N: n, Rate: mpRates[4], Text: "The suit", next: func() (*image.NRGBA, error) {
		if i >= n {
			return nil, io.EOF
		}
		if a := turnAngle(i); a != was { // It stays the same while the suit stands.
			last, was = t.Frame(a*math.Pi/180), a
		}
		im := last
		if l != nil {
			im = l.draw(last, i)
		}
		i++
		return im, nil
	}}, nil
}
