// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"image"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestARCOpenGL(t *testing.T) {
	if os.Getenv("ARC_GPU_TEST") != "1" {
		t.Skip("set ARC_GPU_TEST=1 for the Windows OpenGL test")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	driver, err := openGLPreview()
	if err != nil {
		t.Fatal(err)
	}
	defer driver.close()
	gl := driver.(*glPreview)
	t.Logf("OpenGL %s | %s | %s", gl.description(0x1f02), gl.description(0x1f00), gl.description(0x1f01))
	v := gpuTriangle()
	im := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	copy(im.Pix, []byte{192, 24, 16, 255})
	v.tex[0] = newMipTexture(im)
	render := func(w int) uint32 {
		t.Helper()
		v.fresh = false
		pix, err := v.drawMeshPixels(w, 80, driver, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		if pix[0] != uint32(v.style.background) {
			t.Fatal("outside of triangle lost its backdrop")
		}
		return pix[40*w+w/2]
	}
	red := render(80)
	if red>>16 < 100 || (red&255) > 40 {
		t.Fatalf("expected red, got %06x", red)
	}
	v.values = []gpuMaterial{readGPUValues([]Prop{
		{Name: "modulationColor", Type: "vec4", Value: []float32{0, 1, 1, 1}},
	})}
	v.useValues = true
	if pixel := render(80); pixel>>16 != 0 || pixel&255 == 0 {
		t.Fatalf("material tint not applied: %06x", pixel)
	}
	v.useValues = false
	if render(80) != red {
		t.Fatal("material switch left stale uniforms")
	}
	v.lightingGPU = sceneLight{sun: lightA, color: [4]float32{.75, 1, 1.2, .8}}
	if pixel := render(80); pixel>>16 >= red>>16 {
		t.Fatalf("scene exposure and tint did not dim red: %06x", pixel)
	}
	v.lightingGPU = sceneLight{}
	if render(80) != red {
		t.Fatal("studio lighting failed to return")
	}
	v.mode = 1
	if render(108) == red {
		t.Fatal("solid mode did not change pixel")
	}
	v.mode, v.style.metal = 0, true
	v.materials = []sceneMaterial{{mask: v.tex[0]}}
	if render(108) == red {
		t.Fatal("material maps ignored")
	}
	v.off[0] = true
	if render(80) != uint32(v.style.background) {
		t.Fatal("hidden part remains visible")
	}
	bg := gpuTriangle()
	v.fresh = false
	pix, err := v.drawMeshPixels(80, 80, driver, bg, .25)
	if err != nil || pix[3240] == uint32(v.style.background) {
		t.Fatalf("pinned triangle missing: %v", err)
	}
	bg.shifts, v.fresh = [][3]float32{{10, 0, 0}}, false
	pix, err = v.drawMeshPixels(80, 80, driver, bg, .25)
	if err != nil || pix[3240] != uint32(v.style.background) {
		t.Fatalf("group offset not applied: %v", err)
	}
	bg.shifts = nil
	bg.offset[0], v.fresh = 4, false
	pix, err = v.drawMeshPixels(80, 80, driver, bg, .25)
	if err != nil || pix[3240] != uint32(v.style.background) {
		t.Fatalf("pinned triangle did not move: %v", err)
	}
	t.Log("OpenGL texture, resize, material values, visibility, scene lighting and group offsets passed")
}

// A translated second copy must be visible even if the first is off screen.
func TestARCWorldGL(t *testing.T) {
	if os.Getenv("ARC_GPU_TEST") != "1" {
		t.Skip("set ARC_GPU_TEST=1 for Windows OpenGL")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	d, err := openGLPreview()
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()
	v := gpuTriangle()
	v.instances = [][]worldMatrix{{
		{{1, 0, 0, 20}, {0, 1, 0, 0}, {0, 0, 1, 0}},
		{{1, 0, 0, 0}, {0, 1, 0, 0}, {0, 0, 1, 0}},
	}}
	render := func(v *MeshView) bool {
		pix, err := v.drawMeshPixels(80, 80, d, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		return pix[3240] != uint32(v.style.background)
	}
	if !render(v) {
		t.Fatal("missing second instance")
	}
	away := gpuTriangle()
	away.instances = [][]worldMatrix{v.instances[0][:1]}
	if render(away) || !render(gpuTriangle()) {
		t.Fatal("invalid transform or stale instance attributes")
	}
}

func TestARCWorldPickGL(t *testing.T) {
	if os.Getenv("ARC_GPU_TEST") != "1" {
		t.Skip("set ARC_GPU_TEST=1 for Windows OpenGL")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	d, err := openGLPreview()
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()
	gl := d.(*glPreview)
	bg := gpuTriangle()
	bg.instances = [][]worldMatrix{{{{1, 0, 0, 0}, {0, 1, 0, 0}, {0, 0, 1, 0}}}}
	w := &levelWorld{overview: true, ground: 1}
	bg.world = w
	white := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	copy(white.Pix, []byte{255, 255, 255, 255})
	w.bake = &worldBake{
		atlas: newMipTexture(white), tiles: [][]float32{{1}},
		uv: map[*MeshPart][][2]float32{bg.m.Parts[0]: {{0, 0}, {1, 0}, {.5, 1}}},
	}
	center := func(v *MeshView) uint32 {
		v.fresh = false
		pix, err := v.drawMeshPixels(81, 81, d, bg, 1)
		if err != nil {
			t.Fatal(err)
		}
		return pix[40*81+40]
	}
	unlit := center(bg)
	w.baked = true
	if center(bg) == unlit {
		t.Fatal("baked lighting did not change static geometry")
	}
	p, hit := gl.pickMap(bg, .5, .5)
	if !hit || p[0] != 0 || p[1] != 0 || p[2] < -.001 || p[2] > .001 {
		t.Fatalf("wrong center depth: %v, hit %v", p, hit)
	}
	if _, hit := gl.pickMap(bg, .01, .01); hit {
		t.Fatal("sky produced a hit")
	}
	v := gpuTriangle()
	g := &Gui{renderer: d}
	g.placeWorld(v, bg, .5, .5, true)
	if !w.picked || w.overview || w.anchor != p {
		t.Fatal("picked surface lost when switching to model view")
	}
	v.pitch, v.yaw = 0, 0
	red := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	copy(red.Pix, []byte{255, 0, 0, 255})
	v.tex[0] = newMipTexture(red)
	// Put the white wall in front of the red triangle.
	w.anchor = [3]float64{0, -1, -.5}
	w.onTop = false
	if center(v)&0xff == 0 {
		t.Fatal("wall did not hide model")
	}
	w.onTop = true
	if col := center(v); col&0xffff != 0 || col>>16 == 0 {
		t.Fatalf("on-top pass did not show model: %06x", col)
	}
	if _, hit := gl.pickMap(bg, .5, .5); hit {
		t.Fatal("accepted a stale map after drawing a model")
	}
	t.Log("Map picking, sky rejection, baked lighting and on-top depth passed")
}

func TestARCWorldSunGL(t *testing.T) {
	if os.Getenv("ARC_GPU_TEST") != "1" {
		t.Skip("set ARC_GPU_TEST=1 for Windows OpenGL")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	driver, err := openGLPreview()
	if err != nil {
		t.Fatal(err)
	}
	defer driver.close()
	gl := driver.(*glPreview)
	bg, v := gpuTriangle(), gpuTriangle()
	w := &levelWorld{shadows: true}
	bg.world = w
	frame := func(n int) {
		v.fresh = false
		if _, err := v.drawMeshPixels(96, 64, driver, bg, 1); err != nil {
			t.Fatal(err)
		}
		if gl.sun.draws != n || (gl.sun.depth != 0) != w.shadows || (gl.sun.fbo != 0) != w.shadows {
			t.Fatalf("expected %d sun draws, got %d", n, gl.sun.draws)
		}
	}
	frame(1)
	v.Turn(2, 5)
	frame(1)
	w.lift = 1
	frame(2)
	bg.off[0] = true
	frame(3)
	v.off[0] = true
	frame(4)
	w.shadows = false
	frame(4)
	w.shadows = true
	frame(5)
	t.Log("GPU08 sun depth target, orbit reuse, lift, visibility and toggle passed")
}

func TestARCWorldNormalGL(t *testing.T) {
	if os.Getenv("ARC_GPU_TEST") != "1" {
		t.Skip("set ARC_GPU_TEST=1 for Windows OpenGL")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	d, err := openGLPreview()
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()
	bg := gpuTriangle()
	bg.instances = [][]worldMatrix{{{{1, 0, 0, 0}, {0, 1, 0, 0}, {0, 0, 1, 0}}}}
	n := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	copy(n.Pix, []byte{128, 237, 190, 255})
	bg.values = []gpuMaterial{{bump: newMipTexture(n)}}
	im := image.NewNRGBA(n.Rect)
	copy(im.Pix, []byte{110, 110, 110, 255})
	bg.world = &levelWorld{ground: 1, bake: &worldBake{
		atlas: newMipTexture(im), tiles: [][]float32{{1}},
		uv: map[*MeshPart][][2]float32{bg.m.Parts[0]: {{0, 0}, {1, 0}, {.5, 1}}},
	}}
	frame := func(values, baked bool) uint32 {
		bg.fresh, bg.useValues, bg.world.baked = false, values, baked
		pix, err := bg.drawMeshPixels(81, 81, d, bg, 1)
		if err != nil {
			t.Fatal(err)
		}
		return pix[40*81+40]
	}
	plain, bump := frame(false, false), frame(true, false)
	baked, both := frame(false, true), frame(true, true)
	if plain == bump || baked == both || both == bump || frame(false, false) != plain {
		t.Fatalf("normal and baked texture bindings %06x %06x %06x %06x", plain, bump, baked, both)
	}
	bg.world.overview = true
	if frame(true, true) != baked {
		t.Fatal("overview should skip close-up normals")
	}
	t.Log("GPU09 static normal, baked atlas, Game values toggle and overview passed")
}

// With the suit hidden, no plane should cast patterned shadows on itself.
// Sample a small footprint spanning several shadow texels at close range.
func TestARCWorldReceiverGL(t *testing.T) {
	if os.Getenv("ARC_GPU_TEST") != "1" {
		t.Skip("set ARC_GPU_TEST=1 for Windows OpenGL")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	d, err := openGLPreview()
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()
	v := gpuTriangle()
	v.off[0], v.pitch, v.dist = true, 1.55, .25
	v.style.light = 80
	for _, rise := range []float32{-1.6, 0, 1.6} {
		// Aim away from the independent ambient contact at the feet.
		v.mid = [3]float64{1.5, -1 + float64(rise)*.375, 0}
		plane := &MeshPart{
			Positions: []float32{-4, -rise, -4, 4, rise, -4, 0, 0, 4},
			Tris: []uint32{0, 2, 1},
		}
		bg := NewMeshView(&Model{Parts: []*MeshPart{plane}})
		bg.world = &levelWorld{}
		var base int
		for _, shadows := range []bool{false, true} {
			bg.world.shadows, v.fresh = shadows, false
			pix, err := v.drawMeshPixels(96, 96, d, bg, 1)
			if err != nil {
				t.Fatal(err)
			}
			if !shadows {
				base = int(pix[48*96+48] >> 16 & 255)
				if base < 30 || base > 250 {
					t.Fatalf("unexpected receiver color %d", base)
				}
			}
			for y := 10; y < 86; y++ {
				for x := 10; x < 86; x++ {
					if r := int(pix[y*96+x] >> 16 & 255); r < base-2 || r > base+2 {
						t.Fatalf("self-shadow at %d,%d rise=%v red=%d expected=%d", x, y, rise, r, base)
					}
				}
			}
		}
	}
	t.Log("GPU10 flat and sloped shadow receivers passed")
}

// Measure complete preview calls, including readback, with a small foreground
// fixture so the result does not depend on the selected suit or its materials.
func TestARCWorldUploadGL(t *testing.T) {
	root := os.Getenv("ARC_GPU_GAME")
	if root == "" || os.Getenv("ARC_GPU_TEST") != "1" || os.Getenv("ARC_GPU_BENCH") != "1" {
		t.Skip("set ARC_GPU_GAME, ARC_GPU_TEST=1 and ARC_GPU_BENCH=1 to profile Escape")
	}
	p, err := OpenPackage(filepath.Join(root, "DVD_Escape.pkg"))
	if err != nil {
		t.Fatal(err)
	}
	defer p.forget()
	a := NewApp(t.TempDir())
	bg, err := a.buildWorld(p, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	w, v := bg.world, gpuTriangle()
	if w.land == nil || w.patch == nil || w.patch.texture == nil || !w.useStand(v, bg) {
		t.Fatal("missing terrain, HD window or Home placement")
	}
	w.bake = w.bakeMaps(a, bg.m, func(string) {})
	w.baked, w.shadows, w.hd = true, true, true
	v.lightingGPU, v.useValues = w.modelLight(bg), true

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	driver, err := openGLPreview()
	if err != nil {
		t.Fatal(err)
	}
	defer driver.close()
	gl := driver.(*glPreview)
	frame := func(scale int, scene *MeshView) {
		t.Helper()
		v.fresh = false
		if _, err := v.drawMeshPixels(948*scale, 378*scale, driver, scene, 1); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Now()
	frame(1, bg)
	t.Logf("GPU11 Escape first draw with upload, shadow and readback: %v", time.Since(start).Round(time.Millisecond))
	m := gl.models[bg.m]
	hd := w.patch.texture
	if m == nil || m.textures[hd] == 0 || m.parts[w.ground].indexType != 0x1405 ||
		gl.models[v.m].parts[0].indexType != 0x1403 || gl.sun.draws != 1 {
		t.Fatal("missing HD, shadow or mixed-width index buffers")
	}
	for _, scale := range []int{1, 2} {
		frame(scale, bg)
		start = time.Now()
		const n = 8
		for i := 0; i < n; i++ {
			v.Turn(2, 0)
			frame(scale, bg)
		}
		t.Logf("GPU11 Escape %dx%d orbit mean with readback (%d frames): %v",
			948*scale, 378*scale, n, (time.Since(start)/n).Round(time.Microsecond))
	}
	if gl.sun.draws != 1 || gl.models[bg.m] != m {
		t.Fatal("orbit or resize rebuilt shadow or world")
	}
	count := len(m.textures)
	w.hd = false
	frame(1, bg)
	if m.detail != nil || m.textures[hd] != 0 || len(m.textures) != count-1 {
		t.Fatal("HD texture still cached after disabling")
	}
	w.hd = true
	frame(1, bg)
	if gl.models[bg.m] != m || m.textures[hd] == 0 || len(m.textures) != count {
		t.Fatal("HD texture not restored in place")
	}
	frame(1, nil)
	if len(gl.models) != 1 || gl.models[bg.m] != nil || gl.sun.depth != 0 || gl.sun.fbo != 0 {
		t.Fatal("world cache retained after unpin")
	}
	t.Log("GPU11 mixed indices, orbit reuse, HD release, restore and unpin passed")
}
