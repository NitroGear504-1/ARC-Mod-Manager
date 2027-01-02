// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"image"
	"strings"
)

// Only resolve textures linked by this material. A same-named object in
// another package or an unresolved import is not a safe substitute.
func (m *gpuMaterial) worldSlots(p *Package, mat *Object, props []Prop) {
	var base, normal string
	var baseSlots, normalSlots int
	for _, prop := range props {
		if prop.Type != "link" {
			continue
		}
		name, _ := prop.Value.(string)
		switch prop.Name {
		case "baseTexture":
			base, baseSlots = name, baseSlots+1
		case "normalTexture":
			normal, normalSlots = name, normalSlots+1
		}
	}
	var candidate *Object
	var ambiguous bool
	for _, id := range p.Links(mat) {
		o := p.ByID[id]
		if o == nil || o.Kind() != kTexture {
			continue
		}
		if baseSlots == 1 && base != "" && base == o.Name {
			m.base = o
		}
		if normalSlots == 1 && normal != "" && normal == o.Name {
			m.normal = o
		}
		if strings.HasSuffix(strings.ToLower(o.Name), "_normal") {
			ambiguous = ambiguous || (candidate != nil && candidate != o)
			candidate = o
		}
	}
	// Older materials may have unnamed slots. Never infer a replacement
	// for an explicit missing normalTexture, or choose between layers.
	if normalSlots == 0 && !ambiguous {
		m.normal = candidate
		m.inferred = candidate != nil
	}
}

// Share decoded normals between instances and material parts. Only the
// base level is held on the CPU. OpenGL builds the mip chain on upload.
const levelNormalBudget = 12 << 20

func (v *MeshView) loadWorldNormals(a *App, p *Package) {
	// Pick a common mip size for the whole level, rather than giving
	// the first 48 textures the entire budget on a dense city map.
	cache := make(map[*Object]*mipTexture)
	for i, m := range v.values {
		if m.normal != nil && i < v.world.ground && len(v.m.Parts[i].UVs) > 0 {
			cache[m.normal] = nil
		}
	}
	edge := 256
	for edge > 32 && len(cache)*edge*edge*4 > levelNormalBudget {
		edge /= 2
	}
	clear(cache)
	left := levelNormalBudget
	for i, part := range v.m.Parts {
		m := &v.values[i]
		o := m.normal
		if o == nil || len(part.UVs) == 0 || i >= v.world.ground {
			continue
		}
		if _, seen := cache[o]; !seen {
			cache[o] = nil
			if left > 0 && o.Size > 0 && o.Size <= 1<<20 {
				im := sceneTexture(a, p, o, edge, 1<<20)
				if im != nil && max(im.Rect.Dx(), im.Rect.Dy()) > edge {
					w, h := im.Rect.Dx(), im.Rect.Dy()
					for max(w, h) > edge {
						w, h = max(1, w/2), max(1, h/2)
					}
					im = resample(im, w, h, true)
				}
				if im != nil && len(im.Pix) <= left {
					cache[o] = &mipTexture{levels: []*image.NRGBA{im}}
					left -= len(im.Pix)
				}
			}
		}
		m.bump = cache[o]
	}
}

// Some streams have a second coordinate field but no triangles with
// two-dimensional coverage. Keep their per-instance average instead.
func lightArea(uv [][2]float32, indices []uint32) bool {
	for i := 0; i+2 < len(indices); i += 3 {
		a, b, c := indices[i], indices[i+1], indices[i+2]
		if max(a, b, c) >= uint32(len(uv)) {
			return false
		}
		x, y, z := uv[a], uv[b], uv[c]
		d := (y[0]-x[0])*(z[1]-x[1]) - (y[1]-x[1])*(z[0]-x[0])
		if d > 1e-9 || d < -1e-9 {
			return true
		}
	}
	return false
}
