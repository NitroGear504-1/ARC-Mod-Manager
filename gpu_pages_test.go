// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"image"
	"os"
	"path/filepath"
	"testing"
)

func TestGPUStreamingLights(t *testing.T) {
	a, b := &Object{Name: "a", Off: 1}, &Object{Name: "b", Off: 2}
	p := &Package{Sections: []Section{{Words: [7]uint32{0,0,9}}}, ByName: map[string]*Object{
		"a_StreamingSurfaces0": {Off: 7}, "b_StreamingSurfaces0": {Off: 5},
	}}
	path := filepath.Join(t.TempDir(), "batch")
	if err := os.WriteFile(path, []byte("0123456789"), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r := lightBatch{a: &App{}, p: p, f: f}
	group := [][]*Object{{a, nil, b}, {b, a}}
	list := r.order(group)
	if len(list) != 2 || list[0] != b || list[1] != a || group[0][0] != a {
		t.Fatal("lost original instance order or read a repeated map twice")
	}
	if data, err := r.read(&Object{Off: 4, Size: 5}); err != nil || string(data) != "45678" {
		t.Fatal("short light read")
	}
	if _, err := r.read(&Object{Off: 8, Size: 2}); err == nil {
		t.Fatal("light outside section accepted")
	}
}

func TestGPUPageBounce(t *testing.T) {
	im := image.NewNRGBA(image.Rect(0,0,128,128))
	for i := 0; i < len(im.Pix); i += 4 {
		im.Pix[i], im.Pix[i+2] = 200, 10
	}
	patch := &terrainPatch{texture: &mipTexture{levels: []*image.NRGBA{im}}, uv: [4]float32{4,4,-2,-1}}
	c, ok := patch.bounce(.625, .375)
	if !ok || c.R != 200 || c.B != 10 {
		t.Fatal("HD local tint missed")
	}
	if _, ok := patch.bounce(.5, .25); ok {
		t.Fatal("accepted HD page border")
	}
}
