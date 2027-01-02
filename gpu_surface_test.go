// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"bytes"
	"compress/zlib"
	"image"
	"io"
	"testing"
)

func TestGPUWorldSlots(t *testing.T) {
	mat := &Object{Index: 7, Type: kMaterial<<16 | 0x10}
	base := &Object{Type: kTexture << 16, Name: "rock_base"}
	a := &Object{Type: kTexture << 16, Name: "rock_NORMAL"}
	b := &Object{Type: kTexture << 16, Name: "detail_normal"}
	p := &Package{
		ByID:  map[uint32]*Object{1: base, 2: a, 3: b},
		links: map[int][]uint32{7: {1, 2, 3}},
	}
	var m gpuMaterial
	m.worldSlots(p, mat, []Prop{
		{Type: "link", Name: "baseTexture", Value: "rock_base"},
		{Type: "link", Name: "normalTexture", Value: "detail_normal"},
	})
	if m.base != base || m.normal != b || m.inferred {
		t.Fatal("explicit slots should override link order")
	}
	m = gpuMaterial{}
	m.worldSlots(p, mat, nil)
	if m.normal != nil {
		t.Fatal("ambiguous normal layers")
	}
	p.links[7] = []uint32{1, 2}
	m.worldSlots(p, mat, []Prop{{Type: "link", Name: "normalTexture", Value: b.Name}})
	if m.normal != nil {
		t.Fatal("unlinked texture substituted")
	}
	m.worldSlots(p, mat, nil)
	if m.normal != a || !m.inferred {
		t.Fatal("unique linked normal missing")
	}
}

func TestGPULightSurface(t *testing.T) {
	uv := [][2]float32{{0, 0}, {1, 0}, {0, 1}}
	if lightArea(uv, []uint32{0, 1, 1}) || lightArea(uv, []uint32{0, 1, 3}) ||
		!lightArea(uv, []uint32{0, 2, 1}) {
		t.Fatal("second UV coverage")
	}
	bg := gpuTriangle()
	part := bg.m.Parts[0]
	im := image.NewNRGBA(image.Rect(0, 0, 64, 32))
	for y := 15; y < 17; y++ {
		im.Pix[im.PixOffset(16, y)] = 255
	}
	im.Pix[im.PixOffset(32, 0)] = 255
	bake := &worldBake{
		atlas: &mipTexture{levels: []*image.NRGBA{im}},
		tiles: [][]float32{{1}}, uv: map[*MeshPart][][2]float32{part: uv},
	}
	w := levelWorld{baked: true, bake: bake, contact: worldContact{u: .5, v: .5}}
	if c, ok := w.contactLight(bg); !ok || c[0] != .5 {
		t.Fatalf("midpoint should interpolate to .5, got %v", c)
	}
	w.contact = worldContact{u: 1.00001}
	if c, ok := w.contactLight(bg); !ok || c[0] != 0 {
		t.Fatalf("adjacent light tile leaked, got %v", c)
	}
}

func reportSurfaceMaps(t *testing.T, bg *MeshView) {
	w := bg.world
	seen := make(map[*mipTexture]bool)
	var base, direct, inferred, loaded, size int
	for i, m := range bg.values {
		if i >= w.ground {
			break
		}
		part := bg.m.Parts[i]
		if m.base != nil && part.Texture == m.base.Index && bg.tex[part.Texture] != nil {
			base++
		}
		if m.normal != nil {
			if m.inferred {
				inferred++
			} else {
				direct++
			}
		}
		if m.bump != nil {
			loaded++
			if !seen[m.bump] {
				seen[m.bump] = true
				size += len(m.bump.levels[0].Pix)
			}
		}
	}
	if size > levelNormalBudget {
		t.Fatal("world normal map budget exceeded")
	}
	t.Logf("GPU09 parts=%d baseSlot=%d normalSlot=%d inferred=%d normalLoaded=%d uniqueNormals=%d baseKiB=%d",
		w.ground, base, direct, inferred, loaded, len(seen), size/1024)
	t.Logf("GPU09 placements=%d rendered=%d collisionOnly=%d otherSkipped=%d",
		w.total, w.count, w.collision, w.total-w.count-w.collision)
}

// Inspect one HD page only in the local report. Record sizes and byte
// ranges without assigning a texture format to an unconfirmed plane.
func reportTerrainPlanes(t *testing.T, p *Package, bank *terrainBank, r image.Rectangle) {
	if r.Empty() || bank.stream == nil {
		return
	}
	x, y := r.Min.X+r.Dx()/2, r.Min.Y+r.Dy()/2
	at := (y*bank.nx + x) * 80
	if at < 0 || at+80 > len(bank.table) {
		return
	}
	desc := bank.table[at : at+80]
	size, off := int64(be.Uint32(desc[8:])), int64(be.Uint32(desc[12:]))
	if size <= 0 || size > 2<<20 || off+size > bank.stream.Size {
		return
	}
	raw, err := p.sectionBytes(bank.stream.Sec, bank.stream.Off+off, size)
	if err != nil {
		return
	}
	z, err := zlib.NewReader(bytes.NewReader(raw))
	if err != nil {
		return
	}
	defer z.Close()
	data, err := io.ReadAll(io.LimitReader(z, (2<<20)+1))
	if err != nil || len(data) > 2<<20 {
		return
	}
	for i := 0; i < 4; i++ {
		d := desc[16+16*i:]
		w, h := be.Uint32(d), be.Uint32(d[4:])
		n, start := int(be.Uint32(d[8:])), int(be.Uint32(d[12:]))
		if n <= 0 || start < 0 || start > len(data)-n {
			t.Logf("GPU09 plane %d outside decoded page", i)
			continue
		}
		var hist [256]int
		for _, b := range data[start : start+n] {
			hist[b]++
		}
		distinct := 0
		for _, count := range hist {
			if count > 0 {
				distinct++
			}
		}
		t.Logf("GPU09 HD page (%d,%d) plane=%d %dx%d offset=%d bytes=%d distinctBytes=%d",
			x, y, i, w, h, start, n, distinct)
	}
}
