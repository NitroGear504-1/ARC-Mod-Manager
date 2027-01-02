// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func gpuTriangle() *MeshView {
	v := NewMeshView(&Model{Name: "Triangle", Parts: []*MeshPart{{
		Positions: []float32{-1, -1, 0, 1, -1, 0, 0, 1, 0},
		Tris:      []uint32{0, 1, 2},
		UVs:       []float32{0, 0, 1, 0, .5, 1},
	}}})
	v.style.grid, v.yaw, v.pitch = false, 0, 0
	return v
}

type failedPreview struct{ closed bool }

func (f *failedPreview) close() { f.closed = true }
func (f *failedPreview) draw(*MeshView, *camera, *MeshView, float64) error {
	return errors.New("simulated GL error")
}

func TestGPUFallback(t *testing.T) {
	driver := &failedPreview{}
	g := &Gui{UI: &UI{}, renderer: driver}
	v := gpuTriangle()
	pix := g.renderMesh(v, 80, 80)
	if !driver.closed || g.renderer != nil || v.onGPU || len(pix) != 6400 || pix[3240] == uint32(v.style.background) {
		t.Fatal("driver failure did not restore the CPU picture")
	}
	p := v.m.Parts[0]
	data := gpuVertices(p, nil)
	if len(data) != 36 || data[5] != 1 || p.Normals != nil {
		t.Fatal("bad layout or source mutated")
	}
	x := stageTransform(v, v, .5)
	if x[3] != 2 || x[1]+v.lo[1]*x[3] != v.lo[1] || x[2]+v.hi[2]*x[3] >= v.lo[2] {
		t.Fatal("incorrect floor alignment or depth")
	}
}

func TestGPULevelLinks(t *testing.T) {
	root := &Object{Index: 0, Type: 0x1a0010}
	model := &Object{Index: 1, Type: kModel<<16 | 0x10}
	mesh := &Object{Index: 2, Type: kMesh<<16 | 0x10}
	other := &Object{Index: 3, Type: kMesh<<16 | 0x10}
	p := &Package{Objects: []*Object{root, model, mesh, other},
		ByID: map[uint32]*Object{1: root, 2: model, 3: mesh, 4: other},
		links: map[int][]uint32{0: {2, 3, 99}, 1: {3, 1}}}
	if found := levelLinks(p); len(found) != 1 || found[0] != mesh {
		t.Fatal("duplicate, missing or unrelated level geometry")
	}
}

// Explicit opt-in. Report format metadata only, no payloads or asset exports.
func TestARCInventory(t *testing.T) {
	dir := os.Getenv("ARC_GPU_GAME")
	if dir == "" {
		t.Skip("set ARC_GPU_GAME to a game folder")
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, f := range files {
		if f.IsDir() || !strings.EqualFold(filepath.Ext(f.Name()), ".pkg") {
			continue
		}
		p, err := OpenPackage(filepath.Join(dir, f.Name()))
		if err != nil {
			t.Logf("%s unreadable", f.Name())
			continue
		}
		count++
		kinds := map[int]int{}
		example := map[int]*Object{}
		for _, o := range p.Objects {
			k := o.Kind()
			kinds[k]++
			if example[k] == nil {
				example[k] = o
			}
		}
		if kinds[3]+kinds[5]+kinds[6]+kinds[0x1a]+kinds[0xe]+kinds[0x29]+kinds[0x3c] == 0 {
			continue
		}
		links := levelLinks(p)
		decoded := 0
		// Bound the probe and skip unrelated models. Only counts are logged.
		samples := min(len(links), 16)
		for _, mesh := range links[:samples] {
			if model, err := p.LoadModel(mesh, p.Read); err == nil && len(model.Parts) > 0 {
				decoded++
			}
		}
		if samples > 0 {
			t.Logf("%s decoded level meshes: %d/%d sampled", f.Name(), decoded, samples)
		}
		t.Logf("%s shader=%d VS=%d PS=%d constants=%d materials=%d models=%d world=%d terrain=%d streams=%d sky=%d linkedMeshes=%d",
			f.Name(), kinds[3], kinds[5], kinds[6], kinds[12], kinds[4], kinds[8], kinds[26], kinds[14], kinds[41], kinds[60], len(links))
		for _, k := range []int{3, 5, 6, 12, 26, 14, 41} {
			if o := example[k]; o != nil {
				refs := map[string]int{}
				for _, id := range p.Links(o) {
					kind := "external"
					if dst := p.ByID[id]; dst != nil {
						kind = fmt.Sprintf("%02x", dst.Kind())
					}
					refs[kind]++
				}
				t.Logf("  %s sample=%q bytes=%d alignment=%d linkedTypes=%v", kindNames[k], o.Name, o.Size, o.Type&65535, refs)
			}
		}
		p.forget()
	}
	if count == 0 {
		t.Fatal("no readable packages")
	}
	t.Logf("%d packages inspected", count)
}

func TestGPUParameterDefaults(t *testing.T) {
	m := readGPUValues([]Prop{
		{Name: "modulationColor", Type: "vec4", Value: []float32{.3, .4, .5, 0}},
		{Name: "LightEmissionTextureMultiplier", Type: "vec4", Value: []float32{1, 2, 0, 1}},
		{Name: "SpecularSharpness", Type: "vec4", Value: []float32{64, 0, 0, 0}},
		{Name: "SpecularMultiplierValue", Type: "vec4", Value: []float32{2, 1, 0, 0}},
		{Name: "DirectionalDiffuseAmount", Type: "vec4", Value: []float32{.8, 0, 0, 0}},
	})
	if !m.used || m.tint != [4]float32{.3, .4, .5, .8} || m.specular != [4]float32{2, 1, 0, 64} ||
		m.emission != [4]float32{1, 2, 0, 0} {
		t.Fatalf("unexpected package parameters: %+v", m)
	}
	m = readGPUValues([]Prop{
		{Name: "modulationColor", Type: "vec4", Value: []float32{1}},
		{Name: "other", Type: "vec4", Value: []float32{1, 2, 3, 4}},
	})
	if m.used || m.tint != [4]float32{1, 1, 1, 1} || m.specular[3] != 16 {
		t.Fatal("invalid or unsupported parameters should leave studio defaults intact")
	}
}

func TestGPUSceneryOffsets(t *testing.T) {
	v, bg := gpuTriangle(), gpuTriangle()
	start := stageTransform(v, bg, .25)
	bg.offset = [3]float64{1, -.5, 2}
	moved := stageTransform(v, bg, .25)
	for i, a := range bg.offset {
		if moved[i] != start[i]+float32(a*v.size) {
			t.Fatalf("wrong translation on axis %d", i)
		}
	}
	if moved[3] != start[3] || bg.m.Parts[0].Positions[0] != -1 {
		t.Fatal("moving the scenery changed scale or source geometry")
	}
}

type previewRecorder struct {
	draws  int
	closed bool
}

func (p *previewRecorder) close() { p.closed = true }
func (p *previewRecorder) draw(*MeshView, *camera, *MeshView, float64) error {
	p.draws++
	return nil
}

func TestGPUSceneControls(t *testing.T) {
	s := newScreen(t, NewApp(t.TempDir()), 1100, 680, 1)
	g := s.g
	driver := &previewRecorder{}
	g.home, g.page, g.renderer = false, pageMeshes, driver
	v := gpuTriangle()
	g.panel = &panel{g: g, p: &Package{Name: "Test.pkg"}, o: &Object{Name: "Triangle", Type: kModel << 16},
		tabs: []string{tabPreview}, tab: tabPreview, mesh: v}
	s.step(Input{})
	s.click("preview/scene")
	s.click("gpu/values")
	if !v.useValues || !v.onGPU || driver.draws < 2 {
		t.Fatal("game values did not trigger a GPU redraw")
	}
	s.click("gpu/pin")
	s.menu("gpu/axis", "Height")
	if g.scenery == nil || g.sceneAxis != 2 {
		t.Fatal("missing scenery controls")
	}
	g.scenery.offset[1] = 1
	s.click("gpu/align")
	if g.scenery.offset != [3]float64{} {
		t.Fatal("center failed")
	}
	s.click("gpu/unpin")
	s.click("gpu/on")
	if g.scenery != nil || v.onGPU || !driver.closed || g.renderer != nil {
		t.Fatal("failed to release preview")
	}
	s.edits(0)
}
