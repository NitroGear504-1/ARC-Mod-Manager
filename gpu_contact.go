// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"image/color"
	"math"
)

// Store a point on the actual supporting triangle. A mere depth hit may
// be the vertical face of a building or a bridge pier.
type worldContact struct {
	part, copyID, triangle int
	u, v float64
}

func supportPoint(a, b, c [3]float32, x, z float64) (float64, float64, float64, bool) {
	bx, by, bz := float64(b[0]-a[0]), float64(b[1]-a[1]), float64(b[2]-a[2])
	cx, cy, cz := float64(c[0]-a[0]), float64(c[1]-a[1]), float64(c[2]-a[2])
	den := bx*cz-bz*cx
	nx, nz := by*cz-bz*cy, bx*cy-by*cx
	// Ignore steep faces in either winding.
	if math.Abs(den) < 1e-9 || nx*nx+nz*nz > 2*den*den {
		return 0, 0, 0, false
	}
	dx, dz := x-float64(a[0]), z-float64(a[2])
	u, v := (dx*cz-dz*cx)/den, (bx*dz-bz*dx)/den
	return float64(a[1])+u*by+v*cy, u, v, u >= -1e-5 && v >= -1e-5 && u+v <= 1.00001
}

func (w *levelWorld) support(bg *MeshView, hit [3]float64) (float64, worldContact, bool) {
	x, y, z := hit[0], hit[1], hit[2]
	best := math.Inf(-1)
	contact := worldContact{part: -1}
	if w.ground < len(bg.off) && !bg.off[w.ground] {
		if h, ok := w.floor(bg, x, z); ok && h > -1023 && h <= y+.15 {
			best = h
		}
	}
	// Only inspect triangles in instances overlapping this vertical line.
	for i, instances := range bg.instances {
		if bg.off[i] || (i < len(w.sceneryOnly) && w.sceneryOnly[i]) {
			continue
		}
		p := bg.m.Parts[i]
		minimum, maximum := bounds(p.Positions)
		for j, m := range instances {
			lo := [3]float32{math.MaxFloat32, math.MaxFloat32, math.MaxFloat32}
			hi := [3]float32{-math.MaxFloat32, -math.MaxFloat32, -math.MaxFloat32}
			m.extend(&lo, &hi, minimum, maximum)
			if x < float64(lo[0]) || x > float64(hi[0]) || z < float64(lo[2]) || z > float64(hi[2]) ||
				float64(lo[1]) > y+.15 || float64(hi[1]) < best {
				continue
			}
			for k := 0; k+2 < len(p.Tris); k += 3 {
				t := p.Tris[k:]
				h, u, v, inside := supportPoint(m.point(p.point(t[0])), m.point(p.point(t[1])), m.point(p.point(t[2])), x, z)
				if inside && h > -1023 && h <= y+.15 && h > best {
					best, contact = h, worldContact{i,j,k,u,v}
				}
			}
		}
	}
	return best, contact, !math.IsInf(best,-1)
}

// Sample the direct-light map at the same secondary UV as the floor.
// The map is a cue for local exposure, not a calibrated radiance value.
func (w *levelWorld) contactLight(bg *MeshView) ([3]float64, bool) {
	s, b := w.contact, w.bake
	if !w.baked || b == nil || b.atlas == nil || s.part < 0 || s.part >= len(b.tiles) ||
		s.copyID >= len(b.tiles[s.part]) {
		return [3]float64{}, false
	}
	tile := int(b.tiles[s.part][s.copyID])-1
	if tile < 0 {
		return [3]float64{}, false
	}
	p := bg.m.Parts[s.part]
	uv := b.uv[p]
	if len(uv) == 0 {
		x,y := lightMeanXY(tile)
		c := b.atlas.levels[0].NRGBAAt(x,y)
		return [3]float64{float64(c.R)/255,float64(c.G)/255,float64(c.B)/255}, true
	}
	var pos [2]float64
	for k, weight := range [3]float64{1-s.u-s.v, s.u, s.v} {
		q := uv[p.Tris[s.triangle+k]]
		for i := range pos {
			pos[i] += weight*float64(q[i])
		}
	}
	// Match the shader's bilinear lookup, including the half-texel
	// inset. Clamp all taps to this tile even on a triangle edge.
	u := min(1., max(0., pos[0])) * (lightEdge - 1)
	v := min(1., max(0., pos[1])) * (lightEdge - 1)
	fx, fy := u-math.Floor(u), v-math.Floor(v)
	var rgb [3]float64
	for j, wy := range [2]float64{1 - fy, fy} {
		for i, wx := range [2]float64{1 - fx, fx} {
			x := tile%lightSide*lightEdge + min(int(u)+i, lightEdge-1)
			y := tile/lightSide*lightEdge + min(int(v)+j, lightEdge-1)
			c := b.atlas.levels[0].NRGBAAt(x, y)
			for k, value := range [3]uint8{c.R, c.G, c.B} {
				rgb[k] += wx * wy * float64(value) / 255
			}
		}
	}
	return rgb, true
}

func (w *levelWorld) modelLight(bg *MeshView) sceneLight {
	s := w.sceneEstimate(bg)
	s.sun = worldSun
	if s.color[3] <= 0 {
		s.color = [4]float32{1,1,1,1}
	}
	// Retain the level tint, avoid applying dark baked shadow twice.
	s.color[3] = .66+.42*s.color[3]
	if rgb, ok := w.contactLight(bg); ok {
		l := .213*rgb[0]+.715*rgb[1]+.072*rgb[2]
		for i, x := range rgb {
			s.color[i] *= float32(1+.24*(x-l))
		}
		s.color[3] *= float32(.88+.32*l)
		s.source = "Local light"
	} else if l := w.land; w.snap && w.contact.part < 0 && l != nil && l.color != nil &&
		w.ground < len(bg.off) && !bg.off[w.ground] && len(l.color.levels) > 0 {
		// A coarse mip averages the ground under the subject. Use only
		// a small chromatic bounce, not the albedo as an exposure map.
		im := l.color.levels[min(3, len(l.color.levels)-1)]
		u := (w.anchor[0]/float64(l.step)+.5)/float64(l.width)
		v := (w.anchor[2]/float64(l.step)+.5)/float64(l.depth)
		if u >= 0 && u < 1 && v >= 0 && v < 1 {
			c := im.NRGBAAt(int(u*float64(im.Rect.Dx())), int(v*float64(im.Rect.Dy())))
			if w.hd {
				if hd, ok := w.patch.bounce(u, v); ok {
					c = hd
				}
			}
			mean := (float64(c.R)+float64(c.G)+float64(c.B))/3
			for i, value := range [3]uint8{c.R, c.G, c.B} {
				s.color[i] *= float32(1+.15*(float64(value)-mean)/(mean+48))
			}
			if len(l.height) == l.width*l.depth {
				block, rim := l.horizon(int(w.anchor[0]/float64(l.step)+.5), int(w.anchor[2]/float64(l.step)+.5))
				s.color[3] *= 1-.19*block-.13*rim
			}
			s.source = "Ground tint"
		}
	}
	return s
}

// Same world-space estimate as arcVertex. Keep it locked to the level.
var worldSun = [3]float64{.366, .82, .44}

// Sample a small patch of the same HD page the terrain shader displays.
// Ignore invalid windows and fall back to the global atlas near its seams.
func (p *terrainPatch) bounce(u, v float64) (color.NRGBA, bool) {
	if p == nil || p.texture == nil || len(p.texture.levels) == 0 {
		return color.NRGBA{}, false
	}
	u = u*float64(p.uv[0])+float64(p.uv[2])
	v = v*float64(p.uv[1])+float64(p.uv[3])
	if !(u > .04 && u < .96 && v > .04 && v < .96) {
		return color.NRGBA{}, false
	}
	im := p.texture.levels[0]
	x, y := int(u*float64(im.Rect.Dx())), int(v*float64(im.Rect.Dy()))
	if x < 4 || y < 4 || x+4 >= im.Rect.Dx() || y+4 >= im.Rect.Dy() {
		return color.NRGBA{}, false
	}
	var r, g, b int
	for dy := -4; dy <= 4; dy += 2 {
		for dx := -4; dx <= 4; dx += 2 {
			c := im.NRGBAAt(im.Rect.Min.X+x+dx, im.Rect.Min.Y+y+dy)
			r, g, b = r+int(c.R), g+int(c.G), b+int(c.B)
		}
	}
	return color.NRGBA{R:uint8(r/25), G:uint8(g/25), B:uint8(b/25), A:255}, true
}
