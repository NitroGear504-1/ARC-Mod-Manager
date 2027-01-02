// SPDX-License-Identifier: GPL-3.0-only

package main

import "math"

// Move the camera and target toward the depth hit by the same fraction.
// This preserves its projected pixel even on a roof above the map center.
func (v *MeshView) zoomMap(f float64, hit [3]float64, found bool) {
	old := v.dist
	v.Zoom(f)
	if !found || old <= 0 {
		return
	}
	for k := range v.mid {
		v.mid[k] += (hit[k] - v.mid[k]) * (1 - v.dist/old)
	}
}

// A map marker is an overlay, so it does not affect picking or shadows.
func mapMarker(bg *MeshView, point [3]float64) (float64, float64, bool) {
	if bg.w < 1 || bg.h < 1 {
		return 0, 0, false
	}
	r, u, b := bg.axes()
	for k := range point {
		point[k] -= bg.mid[k]
	}
	depth := bg.dist - dot3(point, b)
	if depth <= max(.005, bg.dist*.002) {
		return 0, 0, false
	}
	s := .5 / (math.Tan(.375) * depth)
	x := .5 + dot3(point, r)*s*float64(bg.h)/float64(bg.w)
	y := .5 - dot3(point, u)*s
	return x, y, x >= 0 && x < 1 && y >= 0 && y < 1
}

func (g *Gui) drawMapMarker(r Rect, bg *MeshView) {
	w := bg.world
	if g.mute || !w.placed || !w.overview {
		return
	}
	u, v, visible := mapMarker(bg, w.anchor)
	if !visible {
		return
	}
	x, y := r.X+int(u*float64(r.W)), r.Y+int(v*float64(r.H))
	d := g.n(7)
	if x-d < r.X || x+d >= r.X+r.W || y-d < r.Y || y+d >= r.Y+r.H {
		return
	}
	box := Rect{x-d, y-d, 2*d+1, 2*d+1}
	g.rounded(box, d, g.th.Panel, .95, false, false)
	g.rounded(box.Inset(g.n(2)), g.n(5), g.th.Accent, 1, false, false)
	g.rounded(box.Inset(g.n(5)), g.n(2), g.th.Panel, 1, false, false)
}

func (w *levelWorld) locate(bg *MeshView) {
	bg.mid, bg.pitch = w.anchor, 1.32
	bg.dist = min(bg.size*40, max(32., bg.size*.0001))
	bg.fresh = false
}

// Preserve the previous placement, camera and manual Lift while browsing.
// A terrain LOD change can move the surface, but a free pick or a deck
// contact must never be replaced with the terrain beneath it.
func (w *levelWorld) returnToModel(v, bg *MeshView) bool {
	if !w.placed {
		return false
	}
	if !w.picked {
		if w.ground >= len(bg.off) || bg.off[w.ground] {
			return false
		}
		y, ok := w.floor(bg, w.anchor[0], w.anchor[2])
		if !ok || y <= -1023 {
			return false
		}
		w.anchor[1] = y
	} else if i := w.contact.part; i >= 0 && (i >= len(bg.off) || bg.off[i]) {
		return false
	}
	w.overview, v.fresh, bg.fresh = false, false, false
	return true
}
