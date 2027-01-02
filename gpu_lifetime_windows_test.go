// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"os"
	"runtime"
	"testing"
)

func TestARCWorldLifetimeGL(t *testing.T) {
	if os.Getenv("ARC_GPU_TEST") != "1" {
		t.Skip("set ARC_GPU_TEST=1 for Windows OpenGL")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	for cycle := 0; cycle < 2; cycle++ {
		checkPreviewLifetime(t)
	}
	t.Log("GPU12 two GL contexts, failed upload recovery, stale depth rejection and eight pin/unpin cycles passed")
}

func checkPreviewLifetime(t *testing.T) {
	t.Helper()
	driver, err := openGLPreview()
	if err != nil {
		t.Fatal(err)
	}
	d := driver.(*glPreview)
	defer d.close()

	// Fail after allocating the first part, repair and retry the same key.
	first, last := gpuTriangle().m.Parts[0], gpuTriangle().m.Parts[0]
	bad := NewMeshView(&Model{Parts: []*MeshPart{first, last}})
	last.Tris[2] = 3
	if _, err := d.model(bad); err == nil || len(d.models) != 0 {
		t.Fatal("partial upload cached")
	}
	last.Tris[2] = 2
	m, err := d.model(bad)
	if err != nil || m.parts[1].count != 3 {
		t.Fatalf("retry did not upload second part: %v", err)
	}

	isTexture := d.dll.NewProc("glIsTexture")
	v := gpuTriangle()
	frame := func(view, scene *MeshView, size int) {
		t.Helper()
		view.fresh = false
		if _, err := view.drawMeshPixels(size, size, d, scene, 1); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 4; i++ {
		bg := gpuTriangle()
		bg.world = &levelWorld{overview: true, ground: 1, shadows: true}
		size := 81 + 2*i
		frame(bg, bg, size)
		if _, ok := d.pickMap(bg, .5, .5); !ok {
			t.Fatal("map center lost")
		}
		bg.world.overview = false
		if _, ok := d.pickMap(bg, .5, .5); ok {
			t.Fatal("depth pick accepted after leaving map")
		}
		frame(v, bg, size*2)
		id := d.sun.depth
		if alive, _, _ := isTexture.Call(id); byte(alive) == 0 || len(d.models) != 2 {
			t.Fatal("shadow target or active scene missing")
		}
		frame(v, nil, size)
		if alive, _, _ := isTexture.Call(id); byte(alive) != 0 || d.sun.fbo != 0 ||
			d.sun.world != nil || d.sun.suit != nil || d.mapView != nil ||
			len(d.models) != 1 || d.models[v.m] == nil {
			t.Fatal("texture, pick or model retained after unpin")
		}
	}
	d.close()
	d.close()
	if d.rc != 0 || d.dc != 0 || d.win != 0 || d.models != nil || d.pixels != nil || d.fn != nil {
		t.Fatal("closed preview retained resources")
	}
	v.fresh = false
	if _, err := v.drawMeshPixels(81, 81, d, nil, 1); err == nil {
		t.Fatal("closed preview accepted a draw")
	}
}
