// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"bytes"
	"compress/zlib"
	"image"
	"testing"
)

func TestGPUHighTerrain(t *testing.T) {
	b := terrainBank{nx:16, nz:16}
	if b.window(4095, 0, 2) != image.Rect(13,0,16,3) || !b.window(-1,0,1).Empty() ||
		b.window(512, 768, 2) != image.Rect(1,2,4,5) {
		t.Fatal("wrong HD window")
	}
	b.nx, b.nz = 2,2
	if b.window(100, 100, 8) != image.Rect(0,0,2,2) {
		t.Fatal("small level overrun")
	}
	raw := make([]byte, highEdge*highEdge)
	raw[8] = 0xf8 // BC3 color endpoint, big-endian 565 red.
	var buf bytes.Buffer
	z := zlib.NewWriter(&buf)
	if _, err := z.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if highColor(buf.Bytes()[:6]) != nil {
		t.Fatal("truncated page accepted")
	}
	im := highColor(buf.Bytes())
	if im == nil || im.NRGBAAt(0,0).R != 255 || im.NRGBAAt(4,0).R != 0 {
		t.Fatal("BC3 page or word order")
	}
}

func TestGPUWorldSupport(t *testing.T) {
	deck := &MeshPart{Positions: []float32{0,0,0, 2,0,0, 0,0,2}, Tris: []uint32{0,1,2}}
	bg := NewMeshView(&Model{Parts: []*MeshPart{deck}})
	bg.instances = [][]worldMatrix{{
		{{1,0,0,10},{0,1,0,3},{0,0,1,20}},
		{{1,0,0,10},{0,1,0,8},{0,0,1,20}},
	}}
	w := &levelWorld{ground:1}
	h, c, ok := w.support(bg,[3]float64{10.5,3.01,20.5})
	if !ok || h != 3 || c.copyID != 0 || c.u != .25 || c.v != .25 {
		t.Fatalf("wrong deck %v at height %v",c,h)
	}
	if _,_,_,ok := supportPoint([3]float32{},[3]float32{0,1,0},[3]float32{0,0,1},0,0); ok {
		t.Fatal("vertical wall accepted")
	}
	bg.off[0] = true
	if _,_,ok := w.support(bg,[3]float64{10.5,3,20.5}); ok {
		t.Fatal("invisible geometry caught model")
	}
}

func TestGPULightMean(t *testing.T) {
	im := image.NewNRGBA(image.Rect(0,0,2,1))
	copy(im.Pix, []byte{200,100,50,255,0,0,0,0})
	c := lightMean(im)
	if c.R != 200 || c.G != 100 || c.B != 50 {
		t.Fatal("black padding changed the light")
	}
	for i := 0; i < lightSide*(lightSide-1); i++ {
		x,y := lightMeanXY(i)
		if x < 0 || x >= 1536 || y < 1504 || y >= 1536 {
			t.Fatal("average overlaps the UV area")
		}
	}
}

func TestGPUContactLight(t *testing.T) {
	bg := gpuTriangle()
	im := image.NewNRGBA(image.Rect(0,0,1536,1536))
	x,y := lightMeanXY(0)
	copy(im.Pix[im.PixOffset(x,y):], []byte{255,0,0,255})
	b := &worldBake{atlas: &mipTexture{levels: []*image.NRGBA{im}}, tiles: [][]float32{{1}}}
	w := &levelWorld{bake:b, baked:true}
	if rgb,ok := w.contactLight(bg); !ok || rgb != [3]float64{1,0,0} {
		t.Fatal("instance average missed")
	}
	b.uv = map[*MeshPart][][2]float32{bg.m.Parts[0]: {{0,0},{1,0},{0,1}}}
	w.contact.u = 1
	copy(im.Pix[im.PixOffset(31,0):], []byte{0,255,0,255})
	if rgb,ok := w.contactLight(bg); !ok || rgb != [3]float64{0,1,0} {
		t.Fatal("UV sample missed")
	}
	w.baked = false
	if _,ok := w.contactLight(bg); ok {
		t.Fatal("light remained enabled")
	}
}
