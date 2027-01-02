// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// Production installs the factory on the Windows UI thread. GUI tests use
// the same startup path without requiring OpenGL or opening a real window.
func previewFactory(t *testing.T, open func() (meshRenderer, error)) {
	t.Helper()
	old := openMeshRenderer
	openMeshRenderer = open
	t.Cleanup(func() { openMeshRenderer = old })
}

func showPreviewTriangle(s *screen) *MeshView {
	g := s.g
	g.home, g.page = false, pageMeshes
	v := gpuTriangle()
	g.panel = &panel{g: g, p: &Package{Name: "Test.pkg"}, o: &Object{Name: "Triangle", Type: kModel << 16},
		tabs: []string{tabPreview}, tab: tabPreview, mesh: v}
	s.step(Input{})
	return v
}

func TestGPUDefaultAndPreference(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"viewport":{"light":175}}`), 0600); err != nil {
		t.Fatal(err)
	}
	var opened []*previewRecorder
	previewFactory(t, func() (meshRenderer, error) {
		d := &previewRecorder{}
		opened = append(opened, d)
		return d, nil
	})
	screenForConfig := func() *screen { return newScreen(t, NewApp(dir), 1366, 700, 1) }
	s := screenForConfig()
	if len(opened) != 0 {
		t.Fatal("home screen opened the renderer")
	}
	v := showPreviewTriangle(s)
	if len(opened) != 1 || opened[0].draws == 0 || !v.onGPU || s.g.sceneOpen || v.style.light != 175 {
		t.Fatal("first mesh did not use GPU with the previous viewport settings")
	}
	s.click("preview/scene")
	s.click("gpu/on")
	s.step(Input{})
	if !opened[0].closed || len(opened) != 1 || v.onGPU || !NewApp(dir).cfg.SoftwarePreview {
		t.Fatal("manual CPU selection was lost")
	}
	s = screenForConfig()
	v = showPreviewTriangle(s)
	if len(opened) != 1 || v.onGPU {
		t.Fatal("CPU preference did not survive restart")
	}
	s.click("preview/scene")
	s.click("gpu/on")
	if len(opened) != 2 || !v.onGPU || NewApp(dir).cfg.SoftwarePreview {
		t.Fatal("GPU re-enable did not persist")
	}
	s.g.stopRenderer()
	s = screenForConfig()
	if v = showPreviewTriangle(s); !v.onGPU || len(opened) != 3 {
		t.Fatal("GPU did not reopen after restart")
	}
	s.g.stopRenderer()
}

func TestGPUDefaultRecovery(t *testing.T) {
	for _, failure := range []string{"open", "draw"} {
		t.Run(failure, func(t *testing.T) {
			attempts := 0
			bad := &failedPreview{}
			previewFactory(t, func() (meshRenderer, error) {
				attempts++
				if attempts > 1 {
					return &previewRecorder{}, nil
				}
				if failure == "open" {
					return nil, errors.New("simulated context failure")
				}
				return bad, nil
			})
			dir := t.TempDir()
			s := newScreen(t, NewApp(dir), 1366, 700, 1)
			v := showPreviewTriangle(s)
			s.step(Input{})
			s.click("preview/scene")
			if attempts != 1 || v.onGPU || !s.g.gpuFailed || s.g.renderer != nil ||
				len(v.z) == 0 || NewApp(dir).cfg.SoftwarePreview || (failure == "draw" && !bad.closed) {
				t.Fatal("fallback retried automatically, leaked resources or saved a temporary failure")
			}
			s.click("gpu/on")
			if attempts != 2 || !v.onGPU || s.g.gpuFailed {
				t.Fatal("manual retry did not restore GPU")
			}
			s.g.stopRenderer()
		})
	}
}

func TestGPUWithoutDriver(t *testing.T) {
	previewFactory(t, nil)
	s := newScreen(t, NewApp(t.TempDir()), 1366, 700, 1)
	v := showPreviewTriangle(s)
	if v.onGPU || len(v.z) == 0 || s.g.gpuFailed {
		t.Fatal("platform without a GPU backend should use software")
	}
}
