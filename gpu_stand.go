// SPDX-License-Identifier: GPL-3.0-only

package main

import "math"

// This is a preview position, not a scripted mission spawn. Sample a local
// top view once at load time. Keep the triangle so a deck can use its own
// baked light and the floor stays registered when switching terrain LOD.
type worldStand struct {
	point   [3]float64
	contact worldContact
	valid   bool
}

type standCell struct {
	y, obstacle, excluded float64
	hit         worldContact
}

func (w *levelWorld) findStand(bg *MeshView, sceneryOnly []bool) worldStand {
	const radius = 96
	const side = radius*2 + 1
	cells := make([]standCell, side*side)
	x0, z0 := math.Round(bg.mid[0])-radius, math.Round(bg.mid[2])-radius
	for i := range cells {
		c := &cells[i]
		c.y, c.obstacle, c.excluded = math.Inf(-1), math.Inf(-1), math.Inf(-1)
		c.hit.part = -1
		if w.land != nil && w.ground < len(bg.off) && !bg.off[w.ground] {
			y, ok := w.floor(bg, x0+float64(i%side), z0+float64(i/side))
			if ok && y > -1023 {
				c.y = y
			}
		}
	}

	// Rasterize nearby static triangles, including vertical occluders.
	// Bound the work even for malformed packages with huge overlapping faces.
	budget, faces := 24000000, 4000000
	for i, copies := range bg.instances {
		if bg.off[i] {
			continue
		}
		part := bg.m.Parts[i]
		minimum, maximum := bounds(part.Positions)
		for j, m := range copies {
			lo := [3]float32{math.MaxFloat32, math.MaxFloat32, math.MaxFloat32}
			hi := [3]float32{-math.MaxFloat32, -math.MaxFloat32, -math.MaxFloat32}
			m.extend(&lo, &hi, minimum, maximum)
			if float64(lo[0]) > x0+side || float64(hi[0]) < x0 ||
				float64(lo[2]) > z0+side || float64(hi[2]) < z0 {
				continue
			}
			for k := 0; k+2 < len(part.Tris); k += 3 {
				faces--
				if faces < 0 {
					return worldStand{}
				}
				t := part.Tris[k:]
				a, b, d := m.point(part.point(t[0])), m.point(part.point(t[1])), m.point(part.point(t[2]))
				left := max(0, int(math.Ceil(float64(min(a[0], b[0], d[0]))-x0-.5)))
				right := min(side-1, int(math.Floor(float64(max(a[0], b[0], d[0]))-x0+.5)))
				back := max(0, int(math.Ceil(float64(min(a[2], b[2], d[2]))-z0-.5)))
				front := min(side-1, int(math.Floor(float64(max(a[2], b[2], d[2]))-z0+.5)))
				if left > right || back > front {
					continue
				}
				budget -= (right-left+1)*(front-back+1)
				if budget < 0 {
					return worldStand{}
				}
				for z := back; z <= front; z++ {
					for x := left; x <= right; x++ {
						c := &cells[z*side+x]
						y, u, v, ok := supportPoint(a, b, d, x0+float64(x), z0+float64(z))
						if ok && i < len(sceneryOnly) && sceneryOnly[i] {
							c.excluded = max(c.excluded, y)
							continue
						}
						if ok && y >= c.y && y > -1023 {
							c.y, c.hit = y, worldContact{i, j, k, u, v}
						}
						// Thin walls can slip between grid samples.
						if right-left <= 2 || front-back <= 2 {
							c.obstacle = max(c.obstacle, float64(max(a[1], b[1], d[1])))
						}
					}
				}
			}
		}
	}

	// On narrow decks allow a smaller footprint, while keeping the
	// same headroom and the full camera corridor.
	if s := chooseStand(cells, side, 3, x0, z0, bg.mid[1]); s.valid {
		return s
	}
	return chooseStand(cells, side, 2, x0, z0, bg.mid[1])
}

func chooseStand(cells []standCell, side, width int, x0, z0, midY float64) worldStand {
	radius := side/2
	best, result := math.Inf(1), worldStand{}
	for z := 3; z < side-6; z++ {
	candidate:
		for x := 3; x < side-3; x++ {
			c := cells[z*side+x]
			if math.IsInf(c.y, -1) || c.excluded >= c.y-.01 {
				continue
			}
			// Require a supported footprint, room around both arms and a
			// clear approach for the initial camera looking down -Z.
			var rough float64
			for dz := -width; dz <= 6; dz++ {
				for dx := -width; dx <= width; dx++ {
					q := cells[(z+dz)*side+x+dx]
					if q.excluded >= c.y-.01 || q.obstacle > c.y+.48 || q.y > c.y+.48 || (dz <= width && q.y < c.y-.48) {
						continue candidate
					}
					if dz >= -1 && dz <= 1 && dx >= -1 && dx <= 1 && math.Abs(q.y-c.y) > .10 {
						continue candidate
					}
					if dz <= width {
						rough += math.Abs(q.y-c.y)
					}
				}
			}
			score := math.Hypot(float64(x-radius), float64(z-radius)) + 3*rough + .28*math.Abs(c.y-midY)
			// Prefer a nearby structure in the background over a blank
			// plateau. Avoid the edge of a cliff or the foot of a wall.
			for _, dx := range []int{-7, 0, 7} {
				for dz := 8; dz <= 32 && dz <= z; dz += 2 {
					q := cells[(z-dz)*side+max(0, min(side-1, x+dx))]
					if q.hit.part >= 0 && q.y > c.y+1 && q.y < c.y+45 {
						score -= 9
						break
					}
				}
			}
			if score < best {
				best = score
				result = worldStand{[3]float64{x0+float64(x), c.y, z0+float64(z)}, c.hit, true}
			}
		}
	}
	return result
}

func (w *levelWorld) useStand(v, bg *MeshView) bool {
	if !w.home.valid {
		return false
	}
	point, hit := w.home.point, w.home.contact
	if hit.part < 0 {
		if w.ground >= len(bg.off) || bg.off[w.ground] {
			return false
		}
		y, ok := w.floor(bg, point[0], point[2])
		if !ok {
			return false
		}
		point[1] = y
	} else if hit.part >= len(bg.off) || bg.off[hit.part] {
		return false
	}
	w.anchor, w.contact, w.picked, w.placed = point, hit, hit.part >= 0, true
	w.lift, w.onTop, w.snap, w.overview = 0, false, true, false
	bg.fresh = false
	v.Fit()
	v.yaw, v.pitch = 0, .12
	return true
}
