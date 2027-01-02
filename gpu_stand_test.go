// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"math"
	"testing"
)

func TestGPUStandGroundAndHorizon(t *testing.T) {
	l := &worldLand{width: 64, depth: 64, step: 1, height: make([]int16, 64*64)}
	if sun, sky := l.horizon(32, 32); sun != 0 || sky != 0 {
		t.Fatal("unobstructed plain in shadow")
	}
	for z := 33; z <= 40; z++ {
		for x := 20; x <= 45; x++ {
			l.height[z*64+x] = 32*10
		}
	}
	if sun, sky := l.horizon(32, 32); sun < .9 || sky <= 0 {
		t.Fatal("ridge did not occlude sun and sky")
	}
	bg := NewMeshView(&Model{Parts: []*MeshPart{l.mesh(1)}})
	bg.mid = [3]float64{32, 0, 32}
	w := &levelWorld{land: l, overview: true, lift: 4, onTop: true}
	bg.world = w
	w.home = w.findStand(bg, nil)
	v := gpuTriangle()
	if !w.useStand(v, bg) || w.picked || w.anchor[1] != 0 || w.anchor[2] > 26 ||
		w.onTop || w.lift != 0 || w.overview || v.yaw != 0 {
		t.Fatalf("camera blocked or model misplaced: %+v", w.home)
	}
	bg.off[0] = true
	if w.useStand(v, bg) || w.findStand(bg, nil).valid {
		t.Fatal("standing on hidden terrain")
	}
}

func TestGPUStandOnDeck(t *testing.T) {
	p := &MeshPart{Positions: []float32{-15,0,-15, 15,0,-15, -15,0,15, 15,0,15},
		Tris: []uint32{0,2,1, 1,2,3}}
	bg := NewMeshView(&Model{Parts: []*MeshPart{p, p}})
	matrix := worldMatrix{{1,0,0,25},{0,1,0,9},{0,0,1,30}}
	water := matrix
	water[1][3] = 3
	bg.instances = [][]worldMatrix{{water}, {matrix}}
	bg.mid = [3]float64{25, 8, 30}
	w := &levelWorld{ground: 2}
	bg.world = w
	w.home = w.findStand(bg, []bool{true, false})
	if !w.useStand(gpuTriangle(), bg) || !w.picked || w.contact.part != 1 ||
		w.anchor != [3]float64{25,9,30} {
		t.Fatalf("lost deck contact: %+v", w.home)
	}
	h, _, ok := w.support(bg, w.anchor)
	if !ok || math.Abs(h-w.anchor[1]) > 1e-5 {
		t.Fatal("support and automatic placement disagree")
	}
	bg.off[1] = true
	if w.findStand(bg, []bool{true, false}).valid {
		t.Fatal("selected open water")
	}
}

func TestGPUStandVoid(t *testing.T) {
	l := &worldLand{width: 32, depth: 32, step: 8, height: make([]int16, 32*32)}
	for i := range l.height {
		l.height[i] = -32767
	}
	bg := NewMeshView(&Model{Parts: []*MeshPart{l.mesh(1)}})
	w := &levelWorld{land: l, overview: true}
	if w.findStand(bg, nil).valid {
		t.Fatal("selected the bottom of an empty height field")
	}
}
