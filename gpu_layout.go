// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"fmt"
	"math"
	"sort"
)

// One local model may be split into many material meshes. Keep them rigid
// through layout and never change the positions used for editing or export.
type sceneGroup struct {
	first, end int
	lo, hi     [3]float32
}

func measureGroup(parts []*MeshPart, first int) (sceneGroup, bool) {
	g := sceneGroup{first: first, end: first + len(parts)}
	for i, p := range parts {
		if len(p.Positions) < 9 || len(p.Positions)%3 != 0 || len(p.Tris) < 3 {
			return g, false
		}
		lo, hi := bounds(p.Positions)
		for k := range lo {
			if !(lo[k] >= -1e8 && hi[k] <= 1e8) {
				return g, false
			}
			if i == 0 || lo[k] < g.lo[k] {
				g.lo[k] = lo[k]
			}
			if i == 0 || hi[k] > g.hi[k] {
				g.hi[k] = hi[k]
			}
		}
	}
	return g, len(parts) > 0
}

// Pack separate models in centered rows. Deep objects go at the back
// (negative Z). This preview makes no assumptions about world instances.
func (v *MeshView) setCompact(on bool) {
	if len(v.groups) < 2 {
		return
	}
	order := append([]sceneGroup(nil), v.groups...)
	v.shifts = nil
	if on {
		sort.SliceStable(order, func(i, j int) bool {
			a, b := order[i], order[j]
			return a.hi[2]-a.lo[2] > b.hi[2]-b.lo[2]
		})
		v.shifts = make([][3]float32, len(v.m.Parts))
		span := float32(.001)
		for _, g := range order {
			for k := range g.lo {
				span = max(span, g.hi[k]-g.lo[k])
			}
		}
		gap := .02 * span
		var area float32
		for _, g := range order {
			area += (g.hi[0] - g.lo[0] + gap) * (g.hi[2] - g.lo[2] + gap)
		}
		target := max(span, float32(math.Sqrt(2*float64(area))))
		var z float32
		for start := 0; start < len(order); {
			end, width := start, float32(0)
			for end < len(order) {
				g := order[end]
				w := g.hi[0] - g.lo[0] + gap
				if end > start && width+w > target {
					break
				}
				width += w
				end++
			}
			x := (gap - width) / 2
			for _, g := range order[start:end] {
				d := [3]float32{x - g.lo[0], -g.lo[1], z - g.lo[2]}
				for i := g.first; i < g.end; i++ {
					v.shifts[i] = d
				}
				x += g.hi[0] - g.lo[0] + gap
			}
			z += order[start].hi[2] - order[start].lo[2] + gap
			start = end
		}
	}
	for k := range v.lo {
		v.lo[k], v.hi[k] = math.MaxFloat32, -math.MaxFloat32
	}
	for _, g := range order {
		var d [3]float32
		if on {
			d = v.shifts[g.first]
		}
		for k := range d {
			v.lo[k] = min(v.lo[k], g.lo[k]+d[k])
			v.hi[k] = max(v.hi[k], g.hi[k]+d[k])
		}
	}
	v.Fit()
}

func (v *MeshView) partTransform(base [4]float32, i int) [4]float32 {
	if i < len(v.shifts) {
		for k, x := range v.shifts[i] {
			base[k] += x * base[3]
		}
	}
	return base
}

// Scan relation tables, retaining parent models instead of flattening all
// the meshes into a list. A raw mesh directly linked by the world is a group.
func levelGroups(p *Package) [][]*Object {
	var groups [][]*Object
	seen := map[*Object]bool{}
	var visit func(*Object, int)
	visit = func(o *Object, group int) {
		if o == nil || seen[o] {
			return
		}
		seen[o] = true
		switch o.Kind() {
		case kMesh:
			if group < 0 {
				groups = append(groups, []*Object{o})
			} else {
				groups[group] = append(groups[group], o)
			}
		case kModel, 0x1a, 0x0e:
			if o.Kind() == kModel {
				group = len(groups)
				groups = append(groups, nil)
			}
			for _, id := range p.Links(o) {
				visit(p.ByID[id], group)
			}
		}
	}
	for _, o := range p.Objects {
		if o.Kind() == 0x1a || o.Kind() == 0x0e {
			visit(o, -1)
		}
	}
	return groups
}

func levelLinks(p *Package) []*Object {
	var out []*Object
	for _, group := range levelGroups(p) {
		out = append(out, group...)
	}
	return out
}

// Selection survives search and package filters. Reject mixed packages
// because texture and material indices belong to one package.
func (g *Gui) checkedScene(v *MeshView) {
	s := g.assets[pageMeshes]
	var p *Package
	var sets [][]*Object
	if s != nil {
		for _, a := range s.all {
			if !s.sel[a] {
				continue
			}
			if p != nil && p != a.P {
				g.say("Choose scenery models from one package at a time", "")
				return
			}
			p = a.P
			sets = append(sets, []*Object{a.O})
		}
	}
	if p == nil {
		g.say("Check the models to group in the Meshes list first", "")
		return
	}
	g.loadGroups(p, sets, v)
}

const (
	sceneParts    = 640
	sceneVertices = 600000
	sceneIndices  = 3600000
)

// Retain complete groups within a fixed preview budget. A failed load
// leaves the last working scene in place.
func (g *Gui) loadGroups(p *Package, sets [][]*Object, v *MeshView) {
	var loaded *MeshView
	var total int
	g.run("Reading level geometry", func(say func(string)) error {
		var err error
		loaded, total, err = g.app.buildScenery(p, sets, say)
		return err
	}, func() {
		if loaded != nil {
			g.scenery, g.sceneScale, g.sceneAxis, v.fresh = loaded, .75, 0, false
			g.say(fmt.Sprintf("%d/%d groups, %d meshes. Preview only", len(loaded.groups), total, len(loaded.m.Parts)), "")
		}
	})
}

func (a *App) buildScenery(p *Package, sets [][]*Object, say func(string)) (*MeshView, int, error) {
	var total int
	if sets == nil {
		sets = levelGroups(p)
	}
	m := &Model{Name: p.Name}
	var groups []sceneGroup
	var vertices, indices int
	for _, set := range sets {
		if len(set) == 0 {
			continue
		}
		total++
		if len(m.Parts)+len(set) > sceneParts || vertices == sceneVertices || indices == sceneIndices {
			continue
		}
		var parts []*MeshPart
		nv, ni := vertices, indices
		for _, o := range set {
			model, err := a.Model(p, o)
			if err != nil {
				parts = nil
				break
			}
			for _, part := range model.Parts {
				nv += len(part.Positions) / 3
				ni += len(part.Tris)
			}
			if nv > sceneVertices || ni > sceneIndices {
				break
			}
			parts = append(parts, model.Parts...)
		}
		if nv > sceneVertices || ni > sceneIndices || len(m.Parts)+len(parts) > sceneParts {
			continue
		}
		group, ok := measureGroup(parts, len(m.Parts))
		if !ok {
			continue
		}
		groups = append(groups, group)
		m.Parts = append(m.Parts, parts...)
		vertices, indices = nv, ni
	}
	if len(groups) == 0 {
		return nil, total, fmt.Errorf("%s has no usable groups within the preview limits. Try fewer checked models or Pin as scenery", p.Name)
	}
	bg := NewMeshView(m)
	bg.groups = groups
	bg.setCompact(true)
	say("Loading scenery textures and lighting")
	bg.loadSceneTextures(a, p)
	bg.loadGPUValues(a, p)
	return bg, total, nil
}
