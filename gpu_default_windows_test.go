// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"os"
	"runtime"
	"testing"
)

func TestARCOpenGLDefault(t *testing.T) {
	if os.Getenv("ARC_GPU_TEST") != "1" {
		t.Skip("set ARC_GPU_TEST=1 for Windows OpenGL")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	previewFactory(t, openGLPreview)
	s := newScreen(t, NewApp(t.TempDir()), 1366, 700, 1)
	defer s.g.stopRenderer()
	v := showPreviewTriangle(s)
	d, ok := s.g.renderer.(*glPreview)
	if !ok || !v.onGPU || s.g.sceneOpen || d.models[v.m] == nil || d.width == 0 {
		t.Fatal("first preview did not render through OpenGL with Scene closed")
	}
	t.Logf("GPU12A first mesh automatically used %s at %dx%d", d.description(0x1f01), d.width, d.height)
}
