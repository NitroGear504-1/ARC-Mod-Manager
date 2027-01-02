// SPDX-License-Identifier: GPL-3.0-only

package main

import "math"

// The package supplies parameters, not executable shader code. The three
// preview uniforms pack tint/diffuse strength, highlight RGB/exponent and
// emission RGB. Unknown properties leave the studio defaults alone.
type gpuMaterial struct {
	tint, specular, emission [4]float32
	used                     bool
	base, normal             *Object
	bump                     *mipTexture
	inferred                 bool
}

func readGPUValues(props []Prop) gpuMaterial {
	m := gpuMaterial{
		tint:     [4]float32{1, 1, 1, 1},
		specular: [4]float32{1, 1, 1, 16},
		emission: [4]float32{1, 1, 1, 0},
	}
	for _, p := range props {
		vec, ok := p.Value.([]float32)
		if !ok || p.Type != "vec4" || len(vec) != 4 {
			continue
		}
		valid := true
		for _, value := range vec {
			if math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) {
				valid = false
			}
		}
		if !valid {
			continue
		}
		var dst *[4]float32
		switch p.Name {
		case "modulationColor":
			dst = &m.tint
		case "SpecularMultiplierValue":
			dst = &m.specular
		case "LightEmissionTextureMultiplier":
			dst = &m.emission
		case "SpecularSharpness":
			m.specular[3] = min(256, max(1, vec[0]))
		case "DirectionalDiffuseAmount":
			m.tint[3] = min(4, max(0, vec[0]))
		default:
			continue
		}
		if dst != nil {
			for c := 0; c < 3; c++ {
				dst[c] = min(8, max(0, vec[c]))
			}
		}
		m.used = true
	}
	return m
}

// Cache per view. A new preview after a material edit reads the edited
// object through App.Props. Shared materials are read only once per view.
func (v *MeshView) loadGPUValues(a *App, p *Package) {
	if v.values != nil || p == nil {
		return
	}
	v.values = make([]gpuMaterial, len(v.m.Parts))
	cache := map[int]gpuMaterial{}
	for i, part := range v.m.Parts {
		id := part.Material
		if id < 0 || id >= len(p.Objects) {
			continue
		}
		obj := p.Objects[id]
		if obj == nil || obj.Kind() != kMaterial || obj.Size > 1<<20 {
			continue
		}
		m, ok := cache[id]
		if !ok {
			if props, err := a.Props(p, obj); err == nil {
				m = readGPUValues(props)
				if v.world != nil {
					m.worldSlots(p, obj, props)
				}
			}
			cache[id] = m
		}
		v.values[i] = m
	}
	v.fresh = false
}
