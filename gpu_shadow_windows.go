// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"slices"
	"unsafe"
)

// A single local 48-unit depth map. Camera motion does not affect it.
// Keep only the last placement and release model references on unpin.
const sunEdge = 1536

type sunCache struct {
	fbo, depth  uintptr
	world, suit *Model
	worldOff, suitOff []bool
	transform [4]float32
	center [3]float32
	draws int
}

func (s *sunCache) matches(bg, v *MeshView, transform [4]float32, center [3]float32) bool {
	return s.world == bg.m && s.suit == v.m && s.transform == transform &&
		s.center == center && slices.Equal(s.worldOff, bg.off) && slices.Equal(s.suitOff, v.off)
}

// Keep the target while browsing the same world, but release both objects
// on unpin, when shadows are disabled or when initialization fails.
func (d *glPreview) releaseSun() {
	s := &d.sun
	d.drop("Framebuffers", s.fbo)
	d.drop("Textures", s.depth)
	*s = sunCache{draws: s.draws}
}

func (d *glPreview) initSun() bool {
	s := &d.sun
	if s.fbo != 0 {
		return s.depth != 0
	}
	s.fbo = d.create("Framebuffers")
	s.depth = d.create("Textures")
	d.call("BindTexture", glTexture, s.depth)
	d.call("TexImage2D", glTexture, 0, 0x81a6, sunEdge, sunEdge, 0, 0x1902, 0x1405, 0)
	for _, pair := range [][2]uintptr{
		{0x2801, 0x2601}, {0x2800, 0x2601}, // linear comparison filtering
		{0x2802, 0x812f}, {0x2803, 0x812f}, // clamp to edge
		{0x884c, 0x884e}, {0x884d, 0x0203}, // compare to reference, LEQUAL
	} {
		d.call("TexParameteri", glTexture, pair[0], pair[1])
	}
	d.call("BindTexture", glTexture, 0)
	d.call("BindFramebuffer", glFrame, s.fbo)
	d.call("FramebufferTexture2D", glFrame, 0x8d00, glTexture, s.depth, 0)
	d.call("DrawBuffer", 0)
	d.call("ReadBuffer", 0)
	status := uint32(d.call("CheckFramebufferStatus", glFrame))
	d.call("BindFramebuffer", glFrame, d.fbo)
	if err := d.check("sun depth target"); err != nil || status != 0x8cd5 {
		d.releaseSun()
		return false
	}
	return true
}

func (d *glPreview) castSun(view *MeshView, model *glModel, base [4]float32, params *[15][4]float32) {
	for i, part := range model.parts {
		if view.off[i] || part.count == 0 {
			continue
		}
		params[3][3] = 0
		if part.copies > 0 {
			params[3][3] = 1
		}
		params[5] = view.partTransform(base, i)
		d.data("Uniform4fv", unsafe.Pointer(&params[0][0]), d.params, uintptr(len(params)))
		d.call("BindVertexArray", part.vao)
		if part.copies > 0 {
			d.call("DrawElementsInstanced", 4, part.count, part.indexType, 0, part.copies)
		} else {
			d.call("DrawElements", 4, part.count, part.indexType, 0)
		}
	}
}

func (d *glPreview) prepareSun(v, bg *MeshView, params *[15][4]float32) error {
	s := &d.sun
	if bg == nil || bg.world == nil || v == bg || bg.world.overview ||
		!bg.world.shadows || v.mode == 3 {
		s.world, s.suit = nil, nil
		return nil
	}
	center := [3]float32{params[12][0], params[12][1], params[12][2]}
	transform := bg.world.atModel(v)
	if !s.matches(bg, v, transform, center) {
		d.call("ActiveTexture", 0x84c0)
		world, err := d.model(bg)
		if err != nil {
			return err
		}
		suit, err := d.model(v)
		if err != nil {
			return err
		}
		d.call("ActiveTexture", 0x84c3)
		d.call("BindTexture", glTexture, 0)
		if !d.initSun() {
			d.call("ActiveTexture", 0x84c0)
			bg.world.shadows = false
			return nil
		}
		d.call("BindFramebuffer", glFrame, s.fbo)
		d.call("Viewport", 0, 0, sunEdge, sunEdge)
		d.call("Clear", 0x0100)
		depth := *params
		depth[14] = [4]float32{center[0], center[1], center[2], -1}
		d.castSun(bg, world, transform, &depth)
		d.castSun(v, suit, [4]float32{0,0,0,1}, &depth)
		d.call("BindFramebuffer", glFrame, d.fbo)
		d.call("Viewport", 0, 0, uintptr(d.width), uintptr(d.height))
		if err := d.check("sun pass"); err != nil {
			d.call("ActiveTexture", 0x84c0)
			d.releaseSun()
			return err
		}
		s.world, s.suit, s.transform, s.center = bg.m, v.m, transform, center
		s.worldOff = append(s.worldOff[:0], bg.off...)
		s.suitOff = append(s.suitOff[:0], v.off...)
		s.draws++
	}
	params[14] = [4]float32{center[0], center[1], center[2], 1}
	d.call("ActiveTexture", 0x84c3)
	d.call("BindTexture", glTexture, s.depth)
	d.call("ActiveTexture", 0x84c0)
	return nil
}
