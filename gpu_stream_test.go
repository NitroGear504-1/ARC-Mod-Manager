// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"math"
	"testing"
	"unsafe"
)

func TestGPUTerrainStream(t *testing.T) {
	var v terrainVertex
	if unsafe.Sizeof(v) != 28 || unsafe.Offsetof(v.normal) != 12 ||
		unsafe.Offsetof(v.uv) != 16 || unsafe.Offsetof(v.horizon) != 24 {
		t.Fatal("terrain attribute layout changed")
	}
	// Exercise the parallel path, the last partial batch and edge clamping.
	l := &worldLand{width: 257, depth: 257, step: 2, height: make([]int16, 257*257)}
	for i := range l.height {
		l.height[i] = int16(i%257*12 + i/257*100)
	}
	for _, stride := range []int{1, 2, 4} {
		p := l.mesh(stride)
		out := l.terrainVertices(p)
		if len(out) != len(p.Positions)/3 || compactIndices(p) != (stride > 1) {
			t.Fatal("wrong vertex count or index width")
		}
		for i, q := range out {
			for k, x := range q.position {
				if x != p.Positions[3*i+k] || math.Abs(float64(q.normal[k])/127-float64(p.Normals[3*i+k])) > .004 {
					t.Fatalf("vertex %d position or normal mismatch", i)
				}
			}
			if q.uv != [2]float32{p.UVs[2*i], p.UVs[2*i+1]} {
				t.Fatalf("vertex %d lost UV precision", i)
			}
			sun, sky := l.horizon(int(q.position[0]/l.step), int(q.position[2]/l.step))
			if math.Abs(float64(q.horizon[0])/255-float64(sun)) > .002 ||
				math.Abs(float64(q.horizon[1])/255-float64(sky)) > .002 {
				t.Fatalf("vertex %d horizon mismatch", i)
			}
		}
	}
	buf := make([]float32, 3*65537)
	if !compactIndices(&MeshPart{Positions: buf[:3*65536]}) || compactIndices(&MeshPart{Positions: buf}) {
		t.Fatal("incorrect 16-bit index boundary")
	}
}

func reportStreamBudget(t *testing.T, bg *MeshView) {
	t.Helper()
	var before, after, mipBytes int64
	for i, part := range bg.m.Parts {
		if len(part.Tris) == 0 {
			continue
		}
		vertices, indices := int64(len(part.Positions)/3), int64(len(part.Tris))
		stride, width := int64(48), int64(4)
		if bg.world.land != nil && i == bg.world.ground {
			stride = int64(unsafe.Sizeof(terrainVertex{}))
		}
		if compactIndices(part) {
			width = 2
		}
		before += vertices*48 + indices*4
		after += vertices*stride + indices*width
	}
	for i, tex := range bg.tex {
		if i < 0 || tex == nil {
			continue
		}
		if len(tex.levels) != 1 {
			t.Fatalf("unexpected CPU mip chain for world texture %d", i)
		}
		r := tex.levels[0].Bounds()
		for w, h := r.Dx(), r.Dy(); w > 1 || h > 1; {
			w, h = max(1, w/2), max(1, h/2)
			mipBytes += int64(w * h * 4)
		}
	}
	const mib = 1 << 20
	t.Logf("GPU11 estimated vertex + index payload %.2f -> %.2f MiB (saved %.2f), CPU diffuse mips avoided %.2f MiB",
		float64(before)/mib, float64(after)/mib, float64(before-after)/mib, float64(mipBytes)/mib)
}
