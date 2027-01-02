// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestGPUWorldFloor(t *testing.T) {
	mesh := &MeshPart{Positions: []float32{0, 1, 0, 2, 3, 0, 0, 5, 2}, Tris: []uint32{0, 1, 2}}
	bg := NewMeshView(&Model{Parts: []*MeshPart{mesh}})
	w := &levelWorld{}
	bg.world = w
	h, ok := w.floor(bg, .5, .5)
	if !ok || math.Abs(h-2.5) > 1e-6 {
		t.Fatalf("sloping surface: got %f", h)
	}
	if _, ok := w.floor(bg, 1.8, 1.8); ok {
		t.Fatal("position outside terrain hit the triangle")
	}
	w.anchor = [3]float64{.5, h, .5}
	v := gpuTriangle()
	m := stageTransform(v, bg, .8)
	if m[3] != 1 || m[1]+float32(h) != v.lo[1] || m[0] != -.5 || m[2] != -.5 {
		t.Fatal("model or map scaled independently")
	}
}

func TestGPUWorldPoint(t *testing.T) {
	m := worldMatrix{{0, 0, 2, 5}, {0, 1, 0, -3}, {-2, 0, 0, 7}}
	if m.point([3]float32{2, 4, 3}) != [3]float32{11, 1, 3} {
		t.Fatal("world matrix order")
	}
}

func TestARCWorld(t *testing.T) {
	root := os.Getenv("ARC_GPU_GAME")
	if root == "" {
		t.Skip("set ARC_GPU_GAME for local world checks")
	}
	for _, name := range []string{"Escape", "FirstFlight", "FrozenShip", "FlyingBase"} {
		t.Run(name, func(t *testing.T) {
			p, err := OpenPackage(filepath.Join(root, "DVD_"+name+".pkg"))
			if err != nil {
				t.Fatal(err)
			}
			defer p.forget()
			a := NewApp(t.TempDir())
			start := time.Now()
			phase, at := "world records and meshes", start
			mark := func(next string) {
				t.Logf("GPU09 %s took %v", phase, time.Since(at).Round(time.Millisecond))
				phase, at = next, time.Now()
			}
			bg, err := a.buildWorld(p, mark)
			mark("mesh validation")
			if err != nil {
				t.Fatal(err)
			}
			w := bg.world
			if w == nil || len(bg.m.Parts) == 0 || !w.overview || !(bg.size > 0 && bg.size < 1e7) {
				t.Fatal("invalid overview")
			}
			var verts, tris, copies int
			for i, part := range bg.m.Parts {
				verts += len(part.Positions)/3
				tris += len(part.Tris)/3
				if i < w.ground {
					if len(bg.instances[i]) == 0 {
						t.Fatalf("model part %d has no placements", i)
					}
					copies += len(bg.instances[i])
				}
				for _, ix := range part.Tris {
					if int(ix) >= len(part.Positions)/3 {
						t.Fatal("invalid index")
					}
				}
			}
			t.Logf("%s vertices=%d triangles=%d partInstances=%d min=%v max=%v", w.summary(bg), verts, tris, copies, bg.lo, bg.hi)
			reportSurfaceMaps(t, bg)
			reportStreamBudget(t, bg)
			reportHeights(t, p, w.land)
			mark("direct light read and atlas")
			b := w.bakeMaps(a, bg.m, func(string) {})
			mark("lighting validation")
			t.Logf("GPU09 total through bake %v", time.Since(start).Round(time.Millisecond))
			if w.home.valid {
				v := gpuTriangle()
				if !w.useStand(v, bg) || w.onTop || w.overview || w.lift != 0 {
					t.Fatal("could not restore preview")
				}
				surface := "terrain"
				if w.picked {
					surface = bg.m.Parts[w.contact.part].Name
				}
				w.bake, w.baked = b, b.atlas != nil
				light := w.modelLight(bg)
				t.Logf("GPU09 Home XYZ=%.2f %.2f %.2f surface=%q light=%s RGBA=%v",
					w.anchor[0], w.anchor[1], w.anchor[2], surface, light.source, light.color)
				point := w.anchor
				w.overview = true
				w.locate(bg)
				bg.w, bg.h = 1896, 756
				x, y, visible := mapMarker(bg, point)
				if !visible || x != .5 || y != .5 || !w.returnToModel(v, bg) || point != w.anchor {
					t.Fatal("lost Home position after browsing the map")
				}
				t.Log("GPU10 Locate, marker and Back preserved Home")
			} else {
				t.Log("GPU09 Home unavailable, using Map view")
			}
			var mapped, averaged, missing, noField int
			for i, tiles := range b.tiles {
				part := bg.m.Parts[i]
				if off, _ := part.field(0x10); off < 0 {
					noField++
				}
				for _, tile := range tiles {
					switch {
					case tile == 0:
						missing++
					case b.uv[part] != nil:
						mapped++
					default:
						averaged++
					}
				}
			}
			t.Logf("GPU09 sky=%t UV2 parts=%d/%d absentField=%d unique maps=%d per-part instances: UV=%d mean=%d missing=%d", w.sky != nil, len(b.uv), w.ground, noField, b.count, mapped, averaged, missing)
			if w.land == nil || w.land.bank == nil {
				t.Error("missing high terrain table")
			} else {
				bank := w.land.bank
				reportTerrainPlanes(t, p, bank, bank.window(w.anchor[0], w.anchor[2], w.land.step))
				patch := w.patch
				if patch == nil {
					patch = bank.load(p, bank.window(0,0,w.land.step))
				}
				if patch == nil {
					t.Error("failed to decode high terrain")
				} else {
					t.Logf("GPU09 HD grid=%dx%d pages=%v texture=%v", bank.nx, bank.nz, patch.rect, patch.texture.levels[0].Bounds())
				}
			}
			for i, ids := range b.tiles {
				if len(w.lights[i]) != len(bg.instances[i]) || (ids != nil && len(ids) != len(bg.instances[i])) {
					t.Fatalf("part %d lost instance order", i)
				}
			}
		})
	}
}

func TestGPUWorldRecords(t *testing.T) {
	o := &Object{Type: kModel << 16, ID: 42}
	p := &Package{ByID: map[uint32]*Object{42: o}}
	b := make([]byte, 20+244+220)
	be.PutUint32(b[4:], uint32(len(b)-8))
	be.PutUint32(b[8:], 2)
	be.PutUint32(b[16:], 244)
	for i, at := range []int{20, 264} {
		r := b[at:]
		be.PutUint32(r[4:], 64)
		be.PutUint32(r[24:], 124)
		for j := 0; j < 4; j++ {
			be.PutUint32(r[60+j*20:], math.Float32bits(1))
		}
		be.PutUint32(r[60+48:], math.Float32bits(float32(10+i)))
		be.PutUint32(r[60+124:], 1)
	}
	p.ByID[43] = &Object{Type: kTexture << 16, ID: 43, Name: "Rock-DirectLight"}
	be.PutUint32(b[20+36:], 136)
	be.PutUint32(b[20+196:], 2)
	be.PutUint32(b[264+36:], 136)
	be.PutUint32(b[264+196:], 999)
	refs := []uint32{0, 42, 43}
	s, err := parsePlacements(p, refs, b)
	if err != nil || len(s.order) != 1 || len(s.copies[o]) != 2 || s.copies[o][1][0][3] != 11 {
		t.Fatal("offset table, link lookup or transform translation incorrect", err)
	}
	if len(s.lights[o]) != 2 || s.lights[o][0] != p.ByID[43] || s.lights[o][1] != nil {
		t.Fatal("optional light link shifted placement order")
	}
	if _, err = parsePlacements(p, refs, b[:len(b)-1]); err == nil {
		t.Fatal("accepted truncated instance data")
	}
	if _, err = parsePlacements(p, refs[:1], b); err == nil {
		t.Fatal("accepted an invalid link index")
	}
	o.Name = "Z_Invisible_Collision"
	collision, err := parsePlacements(p, refs, b)
	if err != nil || collision.collision != 2 || collision.total != 2 || len(collision.order) != 0 {
		t.Fatal("incorrect collision accounting", err)
	}
	o.Name = ""
	be.PutUint32(b[16:], 16)
	if _, err = parsePlacements(p, refs, b); err == nil {
		t.Fatal("accepted overlapping instances")
	}
}

func TestGPUTerrainPages(t *testing.T) {
	l := &worldLand{width: 128, depth: 128, step: 2}
	raw := make([]byte, 4*65536)
	for page := 0; page < 4; page++ {
		for j := 0; j < 4096; j++ {
			be.PutUint16(raw[page*65536+j*16:], uint16((page-1)*32))
		}
	}
	raw[5], raw[6], raw[7] = 0, 100, 181 // X = -75
	l.unpack(raw)
	if l.validNormals != 1 || l.surfaceNormal(0, 0) != [3]float32{-.6, .8, 0} || l.surfaceNormal(2, 2) != [3]float32{0, 1, 0} {
		t.Fatal("packed terrain normal order or height fallback")
	}
	if l.y(63,63) != -1 || l.y(64,63) != 0 || l.y(63,64) != 1 || l.y(64,64) != 2 {
		t.Fatal("terrain page order or signed decoding")
	}
	for _, d := range []int{1,2,4} {
		p := l.mesh(d)
		bg := NewMeshView(&Model{Parts: []*MeshPart{p}})
		w := &levelWorld{land: l, detail: d/2}
		if y, ok := w.floor(bg, 254, 254); !ok || y != 2 {
			t.Fatal("terrain edge lookup", d, y)
		}
		n := 128/d
		if d > 1 {
			n++
		}
		if len(p.Positions) != n*n*3 || len(p.Tris) != (n-1)*(n-1)*6 || p.point(uint32(n*n-1)) != [3]float32{254,2,254} {
			t.Fatal("terrain LOD edges", d)
		}
	}
	if terrainPage([]byte{1,2,3}) != nil {
		t.Fatal("accepted invalid compressed tile")
	}
}

func reportHeights(t *testing.T, p *Package, land *worldLand) {
	t.Helper()
	if land == nil {
		t.Fatal("missing terrain")
	}
	t.Logf("GPU09 packed terrain normals=%d/%d", land.validNormals, len(land.height))
	nx, nz := land.width/32, land.depth/32
	for _, o := range p.Objects {
		if o.Kind() != 0x46 || o.Size < int64(nx*nz*32) {
			continue
		}
		raw, err := p.sectionBytes(o.Sec, o.Off, int64(nx*nz*32))
		if err != nil {
			t.Fatal(err)
		}
		matches := 0
		for i := 0; i < nx*nz; i++ {
			x, z := i%nx*32, i/nx*32
			lo, hi := int16(32767), int16(-32768)
			for j := z; j < z+32; j++ {
				for _, h := range land.height[j*land.width+x:j*land.width+x+32] {
					lo, hi = min(lo,h), max(hi,h)
				}
			}
			r := raw[i*32:]
			if int32(lo) == int32(be.Uint32(r[4:])) && int32(hi) == int32(be.Uint32(r[8:])) {
				matches++
			}
		}
		t.Logf("grid=%dx%d spacing=%g collision cell ranges matched=%d/%d colorAtlas=%t",
			land.width, land.depth, land.step, matches, nx*nz, land.color != nil)
		if matches*10 < nx*nz*9 {
			t.Errorf("terrain and collision maps disagree on more than 10%% of cells")
		}
		return
	}
	t.Log("no collision table for comparison")
}

func TestGPUMapPoint(t *testing.T) {
	c := camera{
		r: [3]float64{1, 0, 0}, u: [3]float64{0, 1, 0}, b: [3]float64{0, 0, 1},
		eye: [3]float64{1, 2, 3}, cx: 50, cy: 40, f: 100, near: 1,
	}
	p, ok := mapPoint(c, 62, 27, .75)
	if !ok || p != [3]float64{1.5, 2.5, -1} {
		t.Fatalf("top-down unprojection: %v", p)
	}
	for _, depth := range []float32{-1, 1, float32(math.NaN())} {
		if _, ok = mapPoint(c, 10, 10, depth); ok {
			t.Fatal("accepted invalid or empty depth")
		}
	}
}

func TestGPUBakedUV(t *testing.T) {
	data := make([]byte, 24)
	be.PutUint16(data[12:], toHalf(.5))
	be.PutUint16(data[22:], toHalf(1))
	uv := secondUV(data, 4, 8, 3)
	if len(uv) != 3 || uv[1][0] != .5 || uv[2][1] != 1 {
		t.Fatal("wrong secondary UV stream")
	}
	if secondUV(data[:23], 4, 8, 3) != nil || secondUV(data, 0, 8, 3) != nil {
		t.Fatal("accepted truncated or constant UVs")
	}
	be.PutUint16(data[4:], toHalf(3))
	if secondUV(data, 4, 8, 3) != nil {
		t.Fatal("accepted wrapping UVs")
	}
}
