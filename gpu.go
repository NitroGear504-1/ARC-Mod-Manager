// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"fmt"
	"math"
)

// The UI owns one context. Offscreen pixels go back to the existing canvas,
// so dialogs, hit testing, the grid and bone overlay keep their original order.
type meshRenderer interface {
	draw(*MeshView, *camera, *MeshView, float64) error
	close()
}

var openMeshRenderer func() (meshRenderer, error)

// Only called on the window thread. Opening a package or visiting the
// home screen should not create a context or enumerate level objects.
func (g *Gui) startGPU(v *MeshView) bool {
	if openMeshRenderer == nil {
		g.say("GPU preview requires Windows", "")
		return false
	}
	driver, err := openMeshRenderer()
	if err != nil {
		g.gpuFailed = true
		g.fail(fmt.Errorf("using CPU preview. Could not start OpenGL: %w", err))
		return false
	}
	g.renderer, g.gpuFailed, v.fresh = driver, false, false
	g.indexLevels()
	return true
}

func (g *Gui) stopRenderer() {
	if g.renderer != nil {
		g.renderer.close()
	}
	g.renderer, g.scenery = nil, nil
	g.levels, g.levelNames = nil, nil
	g.gameValues, g.matchLight, g.sceneAxis = false, false, 0
}

func (g *Gui) wrapLevelPicker(width int) bool {
	return width < g.n(72)+g.n(116)+g.n(112)+5*g.n(6)+g.n(108)+g.n(112)+g.n(90)
}

func (g *Gui) rendererControls(r *Rect, v *MeshView, pkg *Package) {
	row := r.Top(g.n(26), g.n(8))
	box := row.Left(g.n(72), g.n(6))
	if on, hit := g.check(box, "gpu/on", "GPU", g.renderer != nil); hit {
		if !on {
			g.stopRenderer()
			v.fresh = false
			g.app.cfg.SoftwarePreview, g.prefsDirty = true, true
		} else if g.startGPU(v) && g.app.cfg.SoftwarePreview {
			g.app.cfg.SoftwarePreview, g.prefsDirty = false, true
		}
	}
	g.tooltip(box, "Use OpenGL for mesh previews. Turn off for CPU rendering. ARC remembers your choice.")
	if g.renderer == nil {
		g.label(row, "CPU preview", g.th.Dim, left)
		return
	}
	box = row.Left(g.n(116), g.n(6))
	g.gameValues, _ = g.check(box, "gpu/values", "Game values", g.gameValues)
	if g.gameValues && !g.mute {
		v.loadGPUValues(g.app, pkg)
	}
	g.tooltip(box, "Preview package tint, diffuse strength and level normal maps. Metal adds suit highlights and glow. Uses ARC shaders.")
	if g.button(row.Left(g.n(112), g.n(6)), "gpu/pin", "Pin as scenery", look{tip: "Keep this model as 3D scenery, then select a different model"}) {
		// Share immutable geometry and textures, not the camera or screen buffers.
		bg := NewMeshView(v.m)
		v.loadGPUValues(g.app, pkg)
		bg.tex, bg.materials, bg.values = v.tex, v.materials, v.values
		copy(bg.off, v.off)
		bg.environment = bg.textureLight()
		g.scenery, g.sceneScale, g.sceneAxis = bg, .5, 0
		v.fresh = false
	}
	if g.wrapLevelPicker(r.W) {
		row = r.Top(g.n(26), g.n(8))
	}
	if len(g.levelNames) > 0 {
		box = row.Left(g.n(90), g.n(6))
		if i := g.choose(box, "gpu/world", "World", g.levelNames); i >= 0 && i < len(g.levels) {
			level := g.levels[i]
			g.after = append(g.after, func() { g.loadWorld(level, v) })
		}
		g.tooltip(box, "Read static placements and terrain from a level package. Use Level parts for individual models.")
	}
	box = row.Left(g.n(108), g.n(6))
	items := append([]string{"Group checked"}, g.levelNames...)
	if i := g.choose(box, "gpu/level", "Level parts", items); i == 0 {
		g.after = append(g.after, func() { g.checkedScene(v) })
	} else if i > 0 && i <= len(g.levels) {
		level := g.levels[i-1]
		g.after = append(g.after, func() { g.loadGroups(level, nil, v) })
	}
	g.tooltip(box, "Choose a package. World uses level placements and terrain. Grouped previews use the selected models.")
	box = row.Left(g.n(112), g.n(6))
	g.matchLight, _ = g.check(box, "gpu/match", "Match light", g.matchLight)
	g.tooltip(box, "Estimate lighting from the image, level light maps or scenery textures. Orbit overrides image direction.")
	lightingAbove := g.scenery != nil && g.scenery.world != nil && row.W >= g.n(226)
	if lightingAbove {
		row = g.worldLighting(row, v, g.scenery)
	}
	if g.matchLight {
		label := g.sceneLighting(v).source
		if label == "" {
			label = "Studio"
		}
		g.label(row, label, g.th.Accent, left)
	} else if g.scenery == nil {
		label := "OpenGL 3.3  /  ARC shaders"
		if g.gameValues && v.values != nil {
			found := 0
			for _, m := range v.values {
				if m.used {
					found++
				}
			}
			label = fmt.Sprintf("%d/%d parts with values", found, len(v.values))
		}
		g.label(row, label, g.th.Dim, left)
		return
	}
	if g.scenery == nil {
		return
	}
	if !g.matchLight && g.scenery.m == v.m {
		g.label(row, "Select another model", g.th.Accent, left)
	}
	row = r.Top(g.n(26), g.n(8))
	if g.button(row.Right(g.n(64), g.n(6)), "gpu/unpin", "Unpin", look{}) {
		g.scenery, v.fresh = nil, false
		return
	}
	bg := g.scenery
	if bg.world != nil {
		g.worldControls(row, v, bg, lightingAbove)
		return
	}
	if g.button(row.Right(g.n(72), g.n(6)), "gpu/align", "Center", look{tip: "Restore the floor alignment and keep the current scale"}) {
		bg.offset, v.fresh = [3]float64{}, false
	}
	if len(bg.groups) > 1 {
		box := row.Left(g.n(96), g.n(6))
		if on, hit := g.check(box, "gpu/compact", "Compact", bg.shifts != nil); hit {
			bg.setCompact(on)
			v.fresh = false
		}
		g.tooltip(box, "Group whole models on one floor. Turn off to use their stored mesh coordinates.")
	}
	axes := []string{"Scale", "Left/right", "Height", "Depth"}
	if i := g.choose(row.Left(g.n(96), g.n(8)), "gpu/axis", axes[g.sceneAxis], axes); i >= 0 && i < len(axes) {
		g.sceneAxis = i
	}
	if row.W > g.n(230) {
		name := bg.m.Name
		if len(bg.groups) != 0 {
			name = fmt.Sprintf("%d models  /  %s", len(bg.groups), name)
		}
		g.label(row.Right(row.W/2, g.n(12)), name, g.th.Accent, left)
	}
	if row.W > g.n(24) {
		bar := row.Pad(g.n(6), 0)
		value := g.sceneScale
		if g.sceneAxis > 0 {
			value = .5 + bg.offset[g.sceneAxis-1]/8
		}
		if next := g.slider(bar, "gpu/place", value); next != value {
			if g.sceneAxis == 0 {
				g.sceneScale = next
			} else {
				bg.offset[g.sceneAxis-1] = (next - .5) * 8
			}
			v.fresh = false
		}
		g.tooltip(bar, "Adjust pinned scenery in world space. This does not edit the package.")
	}
}

func (g *Gui) renderMesh(v *MeshView, w, h int) []uint32 {
	if g.renderer != nil {
		if light := g.sceneLighting(v); v.lightingGPU != light {
			v.lightingGPU, v.fresh = light, false
		}
		if v.useValues != g.gameValues {
			v.useValues, v.fresh = g.gameValues, false
		}
		// Once back at the model, keep the map camera and geometry but
		// release the supersampled map picture and its sky composite.
		if bg := g.scenery; bg != nil && bg != v && bg.world != nil && bg.pix != nil {
			bg.pix, bg.behind, bg.resolved = nil, nil, nil
			bg.w, bg.h, bg.fresh = 0, 0, false
		}
		pix, err := v.drawMeshPixels(w, h, g.renderer, g.scenery, g.sceneScale)
		if err == nil {
			return pix
		}
		g.stopRenderer()
		g.gpuFailed = true
		g.fail(err)
		if v.world != nil {
			// Do not rasterize the entire level as unplaced software meshes.
			v.clearScene()
			g.again(0)
			return v.pix
		}
	}
	return v.Draw(w, h)
}

// Place scenery on the same floor, behind the selected model in world space.
// This is a manual staging transform, independent of level instance data.
func stageTransform(v, bg *MeshView, size float64) [4]float32 {
	if bg.world != nil {
		return bg.world.atModel(v)
	}
	k := float32(math.Exp2(size*4-1) * v.size / bg.size)
	t := [4]float32{
		(v.lo[0] + v.hi[0] - k*(bg.lo[0]+bg.hi[0])) / 2,
		v.lo[1] - k*bg.lo[1],
		v.lo[2] - float32(v.size)*.15 - k*bg.hi[2], k,
	}
	for i, offset := range bg.offset {
		t[i] += float32(v.size * offset)
	}
	return t
}

// Interleaved position, normal, UV and tangent. Never mutate package data.
func gpuVertices(p *MeshPart, mat *sceneMaterial) []float32 {
	part := *p
	if len(part.Normals) != len(p.Positions) {
		part.Normals = make([]float32, len(p.Positions))
		part.makeNormals()
	}
	out := make([]float32, len(p.Positions)/3*12)
	for i := 0; i < len(out)/12; i++ {
		vertex := out[12*i:]
		copy(vertex[:3], p.Positions[3*i:])
		copy(vertex[3:6], part.Normals[3*i:])
		if len(p.UVs) >= 2*i+2 {
			copy(vertex[6:8], p.UVs[2*i:])
		}
		if mat != nil && i < len(mat.tangents) {
			copy(vertex[8:12], mat.tangents[i][:])
		}
	}
	return out
}

func (g *Gui) indexLevels() {
	for _, p := range g.app.packages {
		if p == nil {
			continue
		}
		for _, o := range p.Objects {
			if o.Kind() == 0x1a || o.Kind() == 0x0e {
				g.levels = append(g.levels, p)
				g.levelNames = append(g.levelNames, p.Name)
				break
			}
		}
	}
}
