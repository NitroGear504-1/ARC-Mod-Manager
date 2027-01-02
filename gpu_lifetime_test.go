// SPDX-License-Identifier: GPL-3.0-only

package main

import "testing"

func TestGPUFrameLifetime(t *testing.T) {
	v, bg := gpuTriangle(), gpuTriangle()
	bg.world = &levelWorld{overview: true, ground: 1}
	rec := &previewRecorder{}
	g := &Gui{UI: &UI{}, renderer: rec, scenery: bg}
	const size = 80
	v.Draw(size, size)
	if len(v.z) != size*size {
		t.Fatal("missing software depth")
	}
	for i := 0; i < 3; i++ {
		bg.world.overview = true
		camera := bg.mid
		g.renderMesh(bg, size, size)
		if !bg.fresh || len(bg.pix) != size*size || bg.z != nil {
			t.Fatal("map redraw or depth reuse failed")
		}
		bg.resolved, bg.behind = make([]uint32, 8), make([]uint32, 8)
		bg.world.overview, v.fresh = false, false
		g.renderMesh(v, size, size)
		if bg.pix != nil || bg.resolved != nil || bg.behind != nil || bg.fresh ||
			bg.mid != camera || v.z != nil || rec.draws != 2*(i+1) {
			t.Fatal("map frame retained, camera changed or redraw skipped")
		}
	}
	// A same-size driver failure must allocate software depth before drawing.
	g.stopRenderer()
	bad := &failedPreview{}
	g.renderer, v.fresh = bad, false
	pix := g.renderMesh(v, size, size)
	if !rec.closed || !bad.closed || v.onGPU || len(v.z) != size*size || pix[3240] == uint32(v.style.background) {
		t.Fatal("failed to recover same-size CPU frame")
	}
}

func TestGPUMapFailure(t *testing.T) {
	bg := gpuTriangle()
	bg.world = &levelWorld{overview: true, ground: 1}
	driver := &failedPreview{}
	g := &Gui{UI: &UI{}, renderer: driver, scenery: bg}
	pix := g.renderMesh(bg, 80, 80)
	if !driver.closed || g.renderer != nil || g.scenery != nil || bg.fresh ||
		len(pix) != 6400 || bg.z != nil || pix[3240] != uint32(bg.style.background) {
		t.Fatal("failed map must return a clear frame without rasterizing a level on CPU")
	}
}

func TestGPUInvalidFaceFallback(t *testing.T) {
	v := gpuTriangle()
	v.mode = 2
	p := v.m.Parts[0]
	p.Tris = append(p.Tris, 0, 1, ^uint32(0))
	driver := &failedPreview{}
	g := &Gui{UI: &UI{}, renderer: driver}
	pix := g.renderMesh(v, 80, 80)
	if !driver.closed || pix[3240] == uint32(v.style.background) || len(v.edges[0]) != 3 || len(p.Tris) != 6 {
		t.Fatal("invalid face disrupted valid geometry or changed source")
	}
}
