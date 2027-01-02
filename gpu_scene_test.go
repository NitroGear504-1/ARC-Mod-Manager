// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGPUCompactGroups(t *testing.T) {
	parts := []*MeshPart{gpuTriangle().m.Parts[0], gpuTriangle().m.Parts[0], gpuTriangle().m.Parts[0]}
	for i := 0; i < 9; i += 3 {
		parts[1].Positions[i] += 2
		parts[2].Positions[i] += 100
		parts[2].Positions[i+1] -= 10
	}
	bg := NewMeshView(&Model{Parts: parts})
	a, ok := measureGroup(parts[:2], 0)
	b, ok2 := measureGroup(parts[2:], 2)
	if !ok || !ok2 {
		t.Fatal("valid geometry rejected")
	}
	bg.groups = []sceneGroup{a, b}
	lo, hi, size := bg.lo, bg.hi, bg.size
	bg.setCompact(true)
	if bg.size >= size || bg.lo[1] != 0 || len(bg.shifts) != 3 || bg.shifts[0] != bg.shifts[1] {
		t.Fatal("expected smaller bounds, shared floor and one offset per model")
	}
	base := [4]float32{1, 2, 3, 2}
	got := bg.partTransform(base, 2)
	if got[1] != 24 || got[3] != 2 || parts[2].Positions[0] != 99 {
		t.Fatal("wrong order of translation and scale or modified source")
	}
	bg.setCompact(false)
	if bg.lo != lo || bg.hi != hi || bg.size != size || bg.partTransform(base, 1) != base {
		t.Fatal("stored coordinates not restored")
	}
	parts[1].Positions[0] = float32(math.NaN())
	if _, ok := measureGroup(parts, 0); ok {
		t.Fatal("nonfinite coordinates entered scene")
	}
}

func TestGPUModelGroups(t *testing.T) {
	root := &Object{Index: 0, Type: 0x1a0010}
	model := &Object{Index: 1, Type: kModel<<16 | 0x10}
	x, y, z := &Object{Index: 2, Type: kMesh << 16}, &Object{Index: 3, Type: kMesh << 16}, &Object{Index: 4, Type: kMesh << 16}
	p := &Package{Objects: []*Object{root, model, x, y, z},
		ByID: map[uint32]*Object{1: root, 2: model, 3: x, 4: y, 5: z},
		links: map[int][]uint32{0: {2, 5, 3}, 1: {3, 4, 1}}}
	sets := levelGroups(p)
	if len(sets) != 2 || len(sets[0]) != 2 || sets[0][1] != y || len(sets[1]) != 1 || sets[1][0] != z {
		t.Fatal("model split or duplicate link followed")
	}
}

func TestGPUSceneLight(t *testing.T) {
	v, bg := gpuTriangle(), gpuTriangle()
	im := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	im.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 80, B: 10})
	bg.tex[0] = newMipTexture(im)
	bg.environment = bg.textureLight()
	if c := bg.environment.color; c[0] <= c[2] || c[3] <= 0 {
		t.Fatal("gloss alpha mistaken for transparency")
	}
	bg.off[0] = true
	if bg.textureLight().source != "" || snapshotScene(im, "").light.source != "" {
		t.Fatal("hidden part or transparent image contributed")
	}
	im.SetNRGBA(0, 0, color.NRGBA{A: 255})
	im.SetNRGBA(1, 0, color.NRGBA{G: 100, B: 255, A: 255})
	g := &Gui{scenery: bg, backdrop: snapshotScene(im, "right"), matchLight: true}
	light := g.sceneLighting(v)
	if light.source != "Image" || light.sun[0] <= 0 || light.color[2] <= light.color[0] {
		t.Fatalf("unexpected image lighting: %+v", light)
	}
	g.backdrop = nil
	if g.sceneLighting(v) != bg.environment {
		t.Fatal("image clear failed to restore scenery light")
	}
	g.matchLight = false
	if g.sceneLighting(v) != (sceneLight{}) {
		t.Fatal("studio light not restored")
	}
}

func TestGPUSceneSwitches(t *testing.T) {
	s := newScreen(t, NewApp(t.TempDir()), 1100, 680, 1)
	g := s.g
	driver := &previewRecorder{}
	g.home, g.page, g.renderer = false, pageMeshes, driver
	v := gpuTriangle()
	g.panel = &panel{g: g, p: &Package{Name: "Test.pkg"}, o: &Object{Name: "Triangle", Type: kModel << 16},
		tabs: []string{tabPreview}, tab: tabPreview, mesh: v}
	parts := []*MeshPart{gpuTriangle().m.Parts[0], gpuTriangle().m.Parts[0]}
	bg := NewMeshView(&Model{Parts: parts})
	for i, p := range parts {
		group, _ := measureGroup([]*MeshPart{p}, i)
		bg.groups = append(bg.groups, group)
	}
	bg.environment = sceneLight{color: [4]float32{1, .9, .85, .8}, sun: lightA, source: "Textures"}
	g.scenery = bg
	s.step(Input{})
	s.click("preview/scene")
	s.click("gpu/match")
	if v.lightingGPU != bg.environment {
		t.Fatal("scenery lighting did not reach the preview")
	}
	before := driver.draws
	s.click("gpu/compact")
	if len(bg.shifts) != 2 || driver.draws == before {
		t.Fatal("compact toggle did not redraw")
	}
	s.click("gpu/unpin")
	if v.lightingGPU != (sceneLight{}) || g.scenery != nil {
		t.Fatal("stale lighting after unpin")
	}
	s.edits(0)
}

// Test-only probe. Report structural counts and relative offsets only.
// A repeating basis near model references warrants investigation. It
// does not prove a placement format and never changes the preview.
func probeWorld(t *testing.T, p *Package, world *Object) {
	data, err := p.Read(world)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[uint32]bool{}
	maps := 0
	for _, id := range p.Links(world) {
		if o := p.ByID[id]; o != nil && o.Kind() == kModel && id != 0 {
			ids[id] = true
		}
	}
	for _, o := range p.Objects {
		if o.Kind() == kTexture && strings.HasSuffix(o.Name, "-DirectLight") {
			maps++
		}
	}
	strides, nearby := map[int]int{}, map[int]int{}
	last, refs, bases := -1, 0, 0
	for at := 0; at+4 <= len(data); at += 4 {
		if ids[be.Uint32(data[at:])] {
			refs++
		}
		if at+48 > len(data) {
			continue
		}
		var axes [3][3]float64
		valid := true
		for i := range axes {
			for j := range axes[i] {
				axes[i][j] = float64(f32(data[at+i*16+j*4:]))
			}
			if !(math.Abs(dot3(axes[i], axes[i])-1) < .01) {
				valid = false
				break
			}
		}
		if !valid || math.Abs(dot3(axes[0], axes[1])) > .01 || math.Abs(dot3(axes[0], axes[2])) > .01 || math.Abs(dot3(axes[1], axes[2])) > .01 {
			continue
		}
		bases++
		if last >= 0 && at-last <= 512 {
			strides[at-last]++
		}
		last = at
		for d := -64; d <= 128; d += 4 {
			pos := at+d
			if pos >= 0 && pos+4 <= len(data) && ids[be.Uint32(data[pos:])] {
				nearby[d]++
			}
		}
	}
	t.Logf("%s directLight=%d modelRefs=%d candidateBases=%d strideBytes=%v nearbyModelOffsets=%v", p.Name, maps, refs, bases, strides, nearby)
}

func TestARCPlacement(t *testing.T) {
	dir := os.Getenv("ARC_GPU_GAME")
	if dir == "" {
		t.Skip("set ARC_GPU_GAME to the extracted game folder")
	}
	a := NewApp(t.TempDir())
	for _, name := range []string{"DVD_Escape.pkg", "DVD_FirstFlight.pkg", "DVD_FrozenShip.pkg"} {
		p, err := OpenPackage(filepath.Join(dir, name))
		if err != nil {
			if name == "DVD_Escape.pkg" {
				t.Fatal(err)
			}
			t.Logf("%s unavailable", name)
			continue
		}
		for _, o := range p.Objects {
			if o.Kind() == 0x1a {
				probeWorld(t, p, o)
			}
		}
		if name == "DVD_Escape.pkg" {
			bg, total, err := a.buildScenery(p, nil, func(string) {})
			if err != nil {
				t.Fatal(err)
			}
			compact := bg.size
			bg.setCompact(false)
			textures := 0
			for _, tex := range bg.tex {
				if tex != nil {
					textures++
				}
			}
			t.Logf("%s groups=%d/%d meshes=%d textures=%d storedSize=%.2f compactSize=%.2f light=%q multiplier=%v",
				name, len(bg.groups), total, len(bg.m.Parts), textures, bg.size, compact, bg.environment.source, bg.environment.color)
		}
		p.forget()
	}
}
