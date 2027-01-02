// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

type worldPlacements struct {
	order            []*Object
	copies           map[*Object][]worldMatrix
	lights           map[*Object][]*Object
	centers          [3][]float32
	total, collision int
}

// WorldMeshes stores offsets relative to the end of its instance table.
// The first 15 words in each record are field offsets, followed by a
// row-vector affine matrix. The model field indexes THIS object's links.
func parsePlacements(p *Package, refs []uint32, b []byte) (*worldPlacements, error) {
	bad := fmt.Errorf("unknown or truncated WorldMeshes placement table")
	if len(b) < 12 || be.Uint32(b) != 0 {
		return nil, bad
	}
	n := int(be.Uint32(b[8:]))
	end := int(be.Uint32(b[4:])) + 8
	if n <= 0 || n > 65536 || end > len(b) || end < 12+224*n {
		return nil, bad
	}
	base := 12 + n*4
	out := &worldPlacements{copies: make(map[*Object][]worldMatrix), lights: make(map[*Object][]*Object)}
	for i := 0; i < n; i++ {
		at := base + int(be.Uint32(b[12+i*4:]))
		next := end
		if i+1 < n {
			next = base + int(be.Uint32(b[16+i*4:]))
		}
		if at < base || at > end-220 || next < at+220 || next > end {
			return nil, bad
		}
		r := b[at:next]
		if be.Uint32(r) != 0 || be.Uint32(r[4:]) != 64 || be.Uint32(r[24:]) != 124 {
			return nil, bad
		}
		data := r[60:]
		id := int(be.Uint32(data[124:]))
		if id >= len(refs) || id < 0 {
			return nil, bad
		}
		obj := p.ByID[refs[id]]
		out.total++
		if obj == nil || obj.Kind() != kModel {
			continue
		}
		if strings.HasPrefix(strings.ToLower(obj.Name), "z_invisible_collision") {
			out.collision++
			continue
		}
		var m worldMatrix
		for col := 0; col < 4; col++ {
			for row := 0; row < 3; row++ {
				f := f32(data[col*16+row*4:])
				if !(f > -1e7 && f < 1e7) {
					return nil, bad
				}
				m[row][col] = f
			}
			if f32(data[col*16+12:]) != float32(col/3) {
				return nil, bad
			}
		}
		// Singular transforms have no valid inverse normal matrix.
		a, d, c := m[0], m[1], m[2]
		det := a[0]*(d[1]*c[2]-d[2]*c[1]) - a[1]*(d[0]*c[2]-d[2]*c[0]) + a[2]*(d[0]*c[1]-d[1]*c[0])
		if math.Abs(float64(det)) < 1e-10 {
			continue
		}
		if len(out.copies[obj]) == 0 {
			out.order = append(out.order, obj)
		}
		out.copies[obj] = append(out.copies[obj], m)
		// Field 9 is another local link. Keep a slot for every copy,
		// even if its link is a placeholder or refers to an import.
		var light *Object
		if be.Uint32(r[36:]) == 136 {
			if link := be.Uint32(data[136:]); link < uint32(len(refs)) {
				t := p.ByID[refs[link]]
				if t != nil && t.Kind() == kTexture && strings.HasSuffix(t.Name, "-DirectLight") {
					light = t
				}
			}
		}
		out.lights[obj] = append(out.lights[obj], light)
		for k := range out.centers {
			center := .5 * (f32(data[64+k*4:]) + f32(data[76+k*4:]))
			if !(center > -1e7 && center < 1e7) {
				return nil, bad
			}
			out.centers[k] = append(out.centers[k], center)
		}
	}
	return out, nil
}

// A few outer water and horizon planes dwarf the rest of a mission.
// Only trim the camera fit. Never reposition or remove those meshes.
func (s *worldPlacements) framing(w *levelWorld) {
	for k, values := range s.centers {
		if len(values) < 10 {
			return
		}
		sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
		trim := len(values)/50
		a, b := float64(values[trim]), float64(values[len(values)-1-trim])
		w.focus[k] = (a+b)/2
		w.span = max(w.span, b-a)
	}
}

func (a *App) buildWorld(p *Package, say func(string)) (*MeshView, error) {
	var root, terrain *Object
	for _, o := range p.Objects {
		switch o.Kind() {
		case 0x1a:
			root = o
		case 0x0e:
			terrain = o
		}
	}
	if root == nil || root.Size > 32<<20 {
		return nil, fmt.Errorf("%s has no supported WorldMeshes object", p.Name)
	}
	b, err := a.read(p)(root)
	if err != nil {
		return nil, err
	}
	s, err := parsePlacements(p, p.Links(root), b)
	if err != nil {
		return nil, err
	}
	w := &levelWorld{overview: true, shadows: true, snap: true, hd: true, contact: worldContact{part: -1}, total: s.total, collision: s.collision}
	w.pkg, w.sky = p, worldSky(a, p)
	w.showSky = w.sky != nil
	s.framing(w)
	m := &Model{Name: p.Name}
	var copies [][]worldMatrix
	var sceneryOnly []bool
	var vertices, indices int
	for _, o := range s.order {
		model, err := a.Model(p, o)
		if err != nil {
			continue
		}
		if _, ok := measureGroup(model.Parts, len(m.Parts)); !ok {
			continue
		}
		nv, ni := vertices, indices
		for _, part := range model.Parts {
			nv += len(part.Positions)/3
			ni += len(part.Tris)
		}
		if nv > 2000000 || ni > 12000000 || len(m.Parts)+len(model.Parts) > 2048 {
			continue
		}
		vertices, indices = nv, ni
		w.count += len(s.copies[o])
		name := strings.ToLower(o.Name)
		avoid := strings.Contains(name, "_ogp_") || strings.Contains(name, "water_plane") ||
			strings.Contains(name, "water_inner") || strings.Contains(name, "water_outer") ||
			strings.Contains(name, "skysphere")
		for _, part := range model.Parts {
			m.Parts = append(m.Parts, part)
			copies = append(copies, s.copies[o])
			sceneryOnly = append(sceneryOnly, avoid)
			w.lights = append(w.lights, s.lights[o])
		}
	}
	w.sceneryOnly = sceneryOnly
	w.ground = len(m.Parts)
	say("Reading terrain heights and color tiles")
	if terrain != nil {
		w.land, err = readLand(p, terrain)
		if err != nil {
			w.warning = err.Error()
		}
	}
	if w.land != nil {
		w.detail = 1
		m.Parts = append(m.Parts, w.land.mesh(2))
	}
	if len(m.Parts) == 0 {
		return nil, fmt.Errorf("%s has no supported world geometry. %s", p.Name, w.warning)
	}
	bg := NewMeshView(m)
	bg.instances, bg.world = copies, w
	bg.fitWorld()
	say("Finding a level surface for the model")
	w.home = w.findStand(bg, sceneryOnly)
	if w.land != nil && w.land.bank != nil {
		say("Reading high-resolution terrain around the preview")
		point := bg.mid
		if w.home.valid {
			point = w.home.point
		}
		r := w.land.bank.window(point[0], point[2], w.land.step)
		if r.Empty() {
			r = w.land.bank.window(bg.mid[0], bg.mid[2], w.land.step)
		}
		w.patch = w.land.bank.load(p, r)
	}
	say("Loading level materials")
	bg.loadGPUValues(a, p)
	bg.loadSceneTextures(a, p)
	if w.land != nil && w.land.color != nil {
		bg.tex[-2] = w.land.color
	}
	say("Reading level normal maps")
	bg.loadWorldNormals(a, p)
	return bg, nil
}
