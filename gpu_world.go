// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"fmt"
	"math"
)

// Three affine rows per instance, shared by all material parts of a model.
// The fourth element of each row is the translation in game units.
type worldMatrix [3][4]float32

func (m worldMatrix) point(p [3]float32) (out [3]float32) {
	for k, r := range m {
		out[k] = r[0]*p[0] + r[1]*p[1] + r[2]*p[2] + r[3]
	}
	return
}

type levelWorld struct {
	home         worldStand
	overview     bool
	placed       bool
	sceneryOnly  []bool
	onTop        bool
	shadows      bool
	picked       bool
	snap, hd     bool
	contact      worldContact
	patch        *terrainPatch
	pkg          *Package
	lights       [][]*Object
	bake         *worldBake
	baked        bool
	sky          *sceneImage
	showSky      bool
	ground       int // First terrain part, after the static models.
	count, total int
	collision    int
	land         *worldLand
	focus        [3]float64
	span         float64
	detail       int
	warning      string
	anchor       [3]float64
	lift         float64
}

func (w *levelWorld) resetCamera(bg *MeshView) {
	bg.Fit()
	bg.pitch, bg.yaw = .84, 0
	if w.span > 1 {
		bg.mid, bg.dist = w.focus, w.span*1.35
	}
}

func (w *levelWorld) atModel(v *MeshView) [4]float32 {
	return [4]float32{
		(v.lo[0]+v.hi[0])/2 - float32(w.anchor[0]),
		v.lo[1] - float32(w.anchor[1]+w.lift),
		(v.lo[2]+v.hi[2])/2 - float32(w.anchor[2]), 1,
	}
}

func (g *Gui) loadWorld(p *Package, v *MeshView) {
	var bg *MeshView
	g.run("Reading level placement", func(say func(string)) error {
		var err error
		bg, err = g.app.buildWorld(p, say)
		return err
	}, func() {
		if bg == nil {
			return
		}
		g.scenery, v.fresh = bg, false
		bg.world.useStand(v, bg)
		g.say(bg.world.summary(bg), "")
		if bg.world.warning != "" {
			g.say(bg.world.warning, "")
		}
	})
}

func (w *levelWorld) summary(bg *MeshView) string {
	surface := "no terrain"
	if w.land != nil {
		surface = "height grid"
		if w.land.color != nil {
			surface = "textured terrain"
		}
	}
	if w.collision != 0 {
		return fmt.Sprintf("%s  /  %d of %d visible placements, %d collision only, %s",
			bg.m.Name, w.count, w.total-w.collision, w.collision, surface)
	}
	return fmt.Sprintf("%s  /  %d of %d placements, %s", bg.m.Name, w.count, w.total, surface)
}

func (g *Gui) worldLighting(row Rect, v, bg *MeshView) Rect {
	w := bg.world
	if len(w.lights) > 0 && row.W >= g.n(67) {
		box := row.Left(g.n(67), g.n(6))
		if on, hit := g.check(box, "world/baked", "Baked", w.baked); hit {
			if on && w.bake == nil {
				g.after = append(g.after, func() { g.loadBake(v, bg) })
			} else {
				w.baked, v.fresh, bg.fresh = on, false, false
			}
		}
		g.tooltip(box, "Use the direct-light map where UVs exist, otherwise its average per instance.")
	}
	if w.sky != nil && g.backdrop == nil && row.W >= g.n(56) {
		box := row.Left(g.n(56), g.n(6))
		if on, hit := g.check(box, "world/sky", "Sky", w.showSky); hit {
			w.showSky, bg.fresh, v.fresh = on, false, false
		}
		g.tooltip(box, "Preview the level cloud texture over a gradient. A custom image takes priority.")
	}
	if !w.overview && row.W >= g.n(92) {
		box := row.Left(g.n(88), g.n(4))
		if on, hit := g.check(box, "world/shadows", "Shadows", w.shadows); hit {
			w.shadows, v.fresh = on, false
		}
		g.tooltip(box, "Local shadows from the suit, terrain and visible level geometry. Uses the fixed world sun.")
	}
	return row
}

func (g *Gui) worldControls(row Rect, v, bg *MeshView, lightingAbove bool) {
	w := bg.world
	if g.button(row.Left(g.n(44), g.n(5)), "world/fit", "Fit", look{}) {
		w.resetCamera(bg)
		w.overview, v.fresh = true, false
	}
	if w.home.valid && row.W >= g.n(295) {
		if g.button(row.Left(g.n(56), g.n(5)), "world/home", "Home", look{tip: "Return to the level preview position with normal depth and zero lift"}) {
			if w.useStand(v, bg) {
				g.focusDetail(v, bg, w.anchor)
			} else {
				g.say("Enable the supporting surface first.", "")
			}
		}
	}
	box := row.Left(g.n(94), g.n(8))
	if on, hit := g.check(box, "world/map", "Map view", w.overview); hit {
		if on {
			w.overview, v.fresh, bg.fresh = true, false, false
		} else {
			g.placeWorld(v, bg, .5, .5, false)
		}
	}
	g.tooltip(box, "Ctrl-click a surface to place the model, or turn off Map view to use the center.")
	if w.ground < len(bg.off) {
		if on, hit := g.check(row.Left(g.n(85), g.n(6)), "world/ground", "Terrain", !bg.off[w.ground]); hit {
			for i := w.ground; i < len(bg.off); i++ {
				bg.off[i] = !on
			}
			v.fresh, bg.fresh = false, false
		}
	}
	if w.land != nil && row.W >= g.n(106) {
		items := []string{"Full", "Half", "Quarter"}
		box = row.Left(g.n(94), g.n(6))
		if i := g.choose(box, "world/detail", items[w.detail], items); i >= 0 && i < len(items) && i != w.detail {
			// A new model key invalidates the GL buffers without changing the camera.
			next := *bg.m
			next.Parts = append([]*MeshPart(nil), bg.m.Parts...)
			next.Parts[w.ground] = w.land.mesh(1<<i)
			bg.m, w.detail = &next, i
			bg.fresh, v.fresh = false, false
			if !w.overview && !w.picked {
				if y, ok := w.floor(bg, w.anchor[0], w.anchor[2]); ok {
					w.anchor[1] = y
				}
			}
		}
		g.tooltip(box, "Terrain sampling per axis. Full uses all height samples and more GPU memory.")
	}
	if w.overview && w.placed && row.W >= g.n(262) {
		if g.button(row.Left(g.n(60), g.n(5)), "world/locate", "Locate", look{tip: "Center the map on the current model position"}) {
			w.locate(bg)
			g.focusDetail(v, bg, w.anchor)
		}
		if g.button(row.Left(g.n(52), g.n(5)), "world/back", "Back", look{tip: "Return to the model without changing its placement or view"}) {
			if w.returnToModel(v, bg) {
				g.focusDetail(v, bg, w.anchor)
			} else {
				g.say("Enable the supporting surface first.", "")
			}
		}
	}
	if w.overview && row.W >= g.n(66) {
		box = row.Left(g.n(66), g.n(5))
		w.snap, _ = g.check(box, "world/snap", "Snap", w.snap)
		g.tooltip(box, "Place feet on a nearby deck, roof or terrain. Turn off for an unrestricted depth pick.")
	}
	if w.land != nil && w.land.bank != nil && row.W >= g.n(55) {
		box = row.Left(g.n(55), g.n(5))
		if on, hit := g.check(box, "world/hd", "HD", w.hd); hit {
			w.hd, v.fresh = on, false
			if on {
				target := w.anchor
				if w.overview {
					target = bg.mid
					if picker, ok := g.renderer.(mapPicker); ok {
						if p, found := picker.pickMap(bg, .5, .5); found {
							target = p
						}
					}
				}
				g.focusDetail(v, bg, target)
			}
			bg.fresh = false
		}
		g.tooltip(box, "High-resolution terrain around placement. In Map view toggle off and on to load the center.")
	}
	if !w.overview && row.W >= g.n(76) {
		box = row.Left(g.n(76), g.n(6))
		if on, hit := g.check(box, "world/top", "On top", w.onTop); hit {
			w.onTop, v.fresh = on, false
		}
		g.tooltip(box, "Keep the model visible through rocks and walls. Turn off for normal depth testing.")
	}
	if !lightingAbove {
		row = g.worldLighting(row, v, bg)
	}
	if !w.overview && row.W > g.n(105) {
		if g.button(row.Left(g.n(52), g.n(4)), "world/zero", "Lift", look{tip: "Reset vertical offset to zero"}) {
			w.lift, v.fresh = 0, false
		}
		bar := row.Left(min(g.n(90), row.W), g.n(8)).Pad(g.n(6), 0)
		if x := g.slider(bar, "world/lift", .5+w.lift/40); x != .5+w.lift/40 {
			w.lift, v.fresh = (x-.5)*40, false
		}
	}
	if row.W > g.n(40) {
		status := w.summary(bg)
		if !w.overview {
			status = fmt.Sprintf("XYZ %.1f  %.1f  %.1f", w.anchor[0], w.anchor[1]+w.lift, w.anchor[2])
		}
		if w.hd && w.patch != nil {
			status = "HD  /  " + status
		}
		g.label(row, status, g.th.Accent, left)
		g.tooltip(row, w.summary(bg))
	}
}

type mapPicker interface {
	pickMap(*MeshView, float64, float64) ([3]float64, bool)
}

// Invert ARC's infinite-far projection at the center of a render pixel.
// The vertex shader already flips Y for top-down framebuffer readback.
func mapPoint(c camera, x, y int, depth float32) ([3]float64, bool) {
	var p [3]float64
	if !(depth >= 0 && depth < 1 && c.near > 0 && c.f > 0) {
		return p, false
	}
	z := c.near / (1 - float64(depth))
	u, v := (float64(x)+.5-c.cx)/c.f, (c.cy-float64(y)-.5)/c.f
	for i := range p {
		p[i] = c.eye[i] + z*(u*c.r[i]+v*c.u[i]-c.b[i])
		if !(p[i] > -1e7 && p[i] < 1e7) {
			return [3]float64{}, false
		}
	}
	return p, true
}

func (g *Gui) placeWorld(v, bg *MeshView, x, y float64, explicit bool) {
	w := bg.world
	// Leaving an untouched, fitted map should return to the same open
	// surface as loading the level. Keep moved maps and Ctrl-click exact.
	if !explicit && w.snap && bg.mid == w.focus && bg.yaw == 0 && bg.pitch == .84 &&
		bg.dist == w.span*1.35 && w.useStand(v, bg) {
		g.focusDetail(v, bg, w.anchor)
		return
	}
	var hit [3]float64
	var ok bool
	if picker, available := g.renderer.(mapPicker); available {
		hit, ok = picker.pickMap(bg, x, y)
	}
	if !ok {
		if explicit || w.placed {
			g.say("No surface here. Ctrl-click a solid part of the map or use Back.", "")
			return
		}
		hit = bg.mid
		if h, found := w.floor(bg, hit[0], hit[2]); found {
			hit[1] = h
		}
	}
	contact := worldContact{part: -1}
	if w.snap {
		h, support, found := w.support(bg, hit)
		if !found || (ok && hit[1]-h > .75) {
			g.say("Choose open ground, a roof or a bridge deck. Disable Snap for a free pick.", "")
			return
		}
		hit[1], contact = h, support
		ok = contact.part >= 0
	}
	w.contact, w.placed = contact, true
	w.anchor, w.picked, w.lift = hit, ok, 0
	w.overview, bg.fresh = false, false
	v.Fit()
	if w.snap {
		v.yaw = bg.yaw
	}
	g.focusDetail(v, bg, hit)
}

// Terrain fallback when no rendered fragment is available.
func (w *levelWorld) floor(bg *MeshView, x, z float64) (float64, bool) {
	best := math.Inf(-1)
	for _, p := range bg.m.Parts[w.ground:] {
		start, end := 0, len(p.Tris)
		if l := w.land; l != nil {
			// The grid is regular except for its final, possibly shorter edge.
			stride := 1 << w.detail
			unit := float64(l.step)
			if x < 0 || z < 0 || x > float64(l.width-1)*unit || z > float64(l.depth-1)*unit {
				continue
			}
			cols := (l.width-2)/stride+1
			rows := (l.depth-2)/stride+1
			i := min(cols-1, int(x/(unit*float64(stride))))
			j := min(rows-1, int(z/(unit*float64(stride))))
			start = (j*cols+i)*6
			end = min(end, start+6)
		}
		for i := start; i+2 < end; i += 3 {
			a, b, c := p.point(p.Tris[i]), p.point(p.Tris[i+1]), p.point(p.Tris[i+2])
			bx, bz := float64(b[0]-a[0]), float64(b[2]-a[2])
			cx, cz := float64(c[0]-a[0]), float64(c[2]-a[2])
			den := bx*cz - bz*cx
			if math.Abs(den) < 1e-10 {
				continue
			}
			dx, dz := x-float64(a[0]), z-float64(a[2])
			u, v := (dx*cz-dz*cx)/den, (bx*dz-bz*dx)/den
			if u >= -1e-6 && v >= -1e-6 && u+v <= 1.000001 {
				best = max(best, float64(a[1])+u*float64(b[1]-a[1])+v*float64(c[1]-a[1]))
			}
		}
	}
	return best, !math.IsInf(best, -1)
}

// Transform a model's local bounding box once per instance. Compute view
// bounds without expanding geometry or changing the imported mesh data.
func (m worldMatrix) extend(lo, hi *[3]float32, a, b [3]float32) {
	for k, row := range m {
		minimum, maximum := row[3], row[3]
		for j := range a {
			x, y := row[j]*a[j], row[j]*b[j]
			minimum += min(x, y)
			maximum += max(x, y)
		}
		lo[k], hi[k] = min(lo[k], minimum), max(hi[k], maximum)
	}
}

func (bg *MeshView) fitWorld() {
	for k := range bg.lo {
		bg.lo[k], bg.hi[k] = math.MaxFloat32, -math.MaxFloat32
	}
	for i, p := range bg.m.Parts {
		a, b := bounds(p.Positions)
		if i < len(bg.instances) && len(bg.instances[i]) > 0 {
			for _, m := range bg.instances[i] {
				m.extend(&bg.lo, &bg.hi, a, b)
			}
		} else {
			for k := range a {
				bg.lo[k], bg.hi[k] = min(bg.lo[k], a[k]), max(bg.hi[k], b[k])
			}
		}
	}
	bg.world.resetCamera(bg)
}
