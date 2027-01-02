// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"math"
	"testing"
)

func TestGPUMapZoomAtCursor(t *testing.T) {
	bg := gpuTriangle()
	bg.world = &levelWorld{overview: true}
	bg.mid, bg.yaw, bg.pitch, bg.dist = [3]float64{100, 9, 80}, .68, .85, 30
	hit := [3]float64{103, 12, 83}
	for _, scale := range []int{1, 2} {
		bg.w, bg.h = 948*scale, 378*scale
		x, y, ok := mapMarker(bg, hit)
		if !ok {
			t.Fatal("expected a visible hit")
		}
		for _, f := range []float64{.5, 1.5, 2} {
			bg.zoomMap(f, hit, true)
			u, v, found := mapMarker(bg, hit)
			if !found || math.Abs(x-u)+math.Abs(y-v) > 1e-9 {
				t.Fatalf("zoom moved cursor target %v %v to %v %v", x, y, u, v)
			}
		}
	}
	before := bg.mid
	bg.zoomMap(.8, [3]float64{}, false)
	if bg.mid != before {
		t.Fatal("sky moved the map")
	}
	_, _, b := bg.axes()
	for i := range before {
		before[i] += b[i] * (bg.dist + 1)
	}
	if _, _, ok := mapMarker(bg, before); ok {
		t.Fatal("projected marker behind eye")
	}
}

func TestGPUMapReturn(t *testing.T) {
	l := &worldLand{width: 16, depth: 16, step: 1, height: make([]int16, 256)}
	bg := NewMeshView(&Model{Parts: []*MeshPart{l.mesh(1)}})
	v := gpuTriangle()
	w := &levelWorld{overview: true, land: l, lift: 1.25, contact: worldContact{part: -1}}
	bg.world = w
	if w.returnToModel(v, bg) {
		t.Fatal("no placement to return to")
	}
	w.placed, w.anchor = true, [3]float64{4, 3, 7}
	bg.w, bg.h = 948, 378
	w.locate(bg)
	u, z, ok := mapMarker(bg, w.anchor)
	if !ok || u != .5 || z != .5 {
		t.Fatal("Locate did not center marker")
	}
	bg.off[0] = true
	if w.returnToModel(v, bg) || !w.overview {
		t.Fatal("returned onto hidden ground")
	}
	bg.off[0] = false
	v.pitch, v.yaw = .41, .79
	if !w.returnToModel(v, bg) || w.overview || w.anchor != [3]float64{4, 0, 7} ||
		w.lift != 1.25 || v.pitch != .41 || v.yaw != .79 {
		t.Fatal("lost model view or failed to sample the changed ground")
	}
	w.picked, w.overview, w.anchor[1] = true, true, 7
	if !w.returnToModel(v, bg) || w.anchor[1] != 7 {
		t.Fatal("free placement dropped to ground")
	}
}

func TestGPUSnapExclusions(t *testing.T) {
	p := &MeshPart{Positions: []float32{0, 0, 0, 4, 0, 0, 0, 0, 4}, Tris: []uint32{0, 1, 2}}
	bg := NewMeshView(&Model{Parts: []*MeshPart{p, p}})
	deck := worldMatrix{{1, 0, 0, 0}, {0, 1, 0, 4}, {0, 0, 1, 0}}
	water := deck
	water[1][3] = 5
	bg.instances = [][]worldMatrix{{water}, {deck}}
	w := &levelWorld{ground: 2, sceneryOnly: []bool{true, false}}
	hit := [3]float64{1, 5, 1}
	if y, c, ok := w.support(bg, hit); !ok || c.part != 1 || y != 4 {
		t.Fatal("water took priority over the deck")
	}
	bg.off[1] = true
	if _, _, ok := w.support(bg, hit); ok {
		t.Fatal("snapped to scenery or hidden deck")
	}
}
