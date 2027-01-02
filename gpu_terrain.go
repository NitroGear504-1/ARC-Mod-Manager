// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"image"
	"image/draw"
	"io"
)

// The finest stream consists of row-major 64x64 pages. Each page spans
// four 32x32 collision cells. Keep a compact height array for LOD changes.
type worldLand struct {
	width, depth int
	step         float32
	height       []int16
	normals      [][3]int8
	validNormals int
	color        *mipTexture
	bank         *terrainBank
}

func readLand(p *Package, terrain *Object) (*worldLand, error) {
	bad := fmt.Errorf("unknown terrain layout")
	if terrain.Size < 72 || terrain.Size > 1<<20 {
		return nil, bad
	}
	b, err := p.Read(terrain)
	if err != nil {
		return nil, err
	}
	nx, nz := int(be.Uint32(b[40:])), int(be.Uint32(b[44:]))
	step := f32(b[68:])
	if nx < 2 || nx > 64 || nz < 2 || nz > 64 || nx%2 != 0 || nz%2 != 0 ||
		be.Uint32(b[48:]) != 6 || !(step > 0 && step <= 1024) {
		return nil, bad
	}
	var stream, table, colors, high, highData *Object
	for _, id := range p.Links(terrain) {
		if o := p.ByID[id]; o != nil {
			switch {
			case o.Kind() == 0x2a && o.Name == "TerrainMegaTextureHigh":
				high = o
			case o.Kind() == 0x29 && o.Name == "TerrainMegaTextureHighStream":
				highData = o
			case o.Kind() == 0x29 && o.Name == "TerrainStream":
				stream = o
			case o.Kind() == 0x2a && o.Name == "TerrainMegaTextureLow":
				table = o
			case o.Kind() == 0x29 && o.Name == "TerrainMegaTextureLowStream":
				colors = o
			}
		}
	}
	land := &worldLand{width: nx*32, depth: nz*32, step: step}
	size := int64(land.width * land.depth * 16)
	if stream == nil || stream.Size < size {
		return nil, bad
	}
	// Read only the base pages, excluding the following coarser LODs.
	raw, err := p.sectionBytes(stream.Sec, stream.Off, size)
	if err != nil {
		return nil, err
	}
	land.unpack(raw)
	land.bank = highBank(p, high, highData, land)
	if table != nil && colors != nil {
		land.color = terrainColor(p, table, colors)
	}
	return land, nil
}

func (l *worldLand) unpack(raw []byte) {
	l.height = make([]int16, l.width*l.depth)
	l.normals = make([][3]int8, len(l.height))
	l.validNormals = 0
	for z := 0; z < l.depth; z++ {
		for x := 0; x < l.width; x += 64 {
			page := (z/64)*(l.width/64) + x/64
			at := (page*4096 + (z%64)*64)*16
			for i := 0; i < 64; i++ {
				k := z*l.width + x + i
				r := raw[at+i*16:]
				l.height[k] = int16(be.Uint16(r))
				// First packed normal is signed Z,Y,X after a flag byte.
				nx, ny, nz := int8(r[7]), int8(r[6]), int8(r[5])
				d := int(nx)*int(nx) + int(ny)*int(ny) + int(nz)*int(nz)
				if ny >= 0 && d >= 120*120 && d <= 130*130 {
					l.normals[k] = [3]int8{nx, ny, nz}
					l.validNormals++
				}
			}
		}
	}
}

// Signed fixed-point heights. The 1/32 unit estimate is based on slopes
// compared with the packed terrain normals. The second short is a LOD value.
func (l *worldLand) y(x, z int) float32 {
	x, z = max(0, min(x, l.width-1)), max(0, min(z, l.depth-1))
	return float32(l.height[z*l.width+x]) / 32
}

func (l *worldLand) surfaceNormal(x, z int) [3]float32 {
	if k := z*l.width + x; k < len(l.normals) {
		if n := l.normals[k]; n != [3]int8{} {
			return norm([3]float32{float32(n[0]), float32(n[1]), float32(n[2])})
		}
	}
	return norm([3]float32{l.y(x-1, z)-l.y(x+1, z), 2*l.step, l.y(x, z-1)-l.y(x, z+1)})
}

func (l *worldLand) mesh(stride int) *MeshPart {
	nx, nz := (l.width-2)/stride+2, (l.depth-2)/stride+2
	p := &MeshPart{Name: "Terrain", Material: -1, Texture: -2,
		Positions: make([]float32, nx*nz*3), Normals: make([]float32, nx*nz*3),
		UVs: make([]float32, nx*nz*2), Tris: make([]uint32, 0, (nx-1)*(nz-1)*6)}
	for j := 0; j < nz; j++ {
		z := min(j*stride, l.depth-1)
		for i := 0; i < nx; i++ {
			x := min(i*stride, l.width-1)
			v := j*nx+i
			p.Positions[3*v], p.Positions[3*v+1], p.Positions[3*v+2] = float32(x)*l.step, l.y(x, z), float32(z)*l.step
			n := l.surfaceNormal(x, z)
			copy(p.Normals[3*v:], n[:])
			p.UVs[2*v], p.UVs[2*v+1] = (float32(x)+.5)/float32(l.width), (float32(z)+.5)/float32(l.depth)
			if i+1 < nx && j+1 < nz {
				a, b := uint32(v), uint32(v+nx)
				p.Tris = append(p.Tris, a, b, a+1, a+1, b, b+1)
			}
		}
	}
	return p
}

// The first plane of each low megatexture page is a linear, word-swapped
// 256x256 BC3 color image. No need to inflate the high-detail texture bank.
func terrainColor(p *Package, table, stream *Object) *mipTexture {
	if table.Size < 108 || table.Size > 1<<20 || stream.Size <= 0 || stream.Size > 32<<20 {
		return nil
	}
	b, err := p.Read(table)
	if err != nil {
		return nil
	}
	nx, nz := int(be.Uint32(b[16:])), int(be.Uint32(b[20:]))
	if nx < 1 || nz < 1 || nx > 8 || nz > 8 || be.Uint32(b[24:]) != 256 || len(b) < 28+nx*nz*80 {
		return nil
	}
	raw, err := p.Read(stream)
	if err != nil {
		return nil
	}
	atlas := image.NewNRGBA(image.Rect(0, 0, nx*256, nz*256))
	for i := 0; i < nx*nz; i++ {
		r := b[28+i*80:]
		size, off := int(be.Uint32(r[8:])), int(be.Uint32(r[12:]))
		if size < 1 || off < 0 || size > len(raw) || off > len(raw)-size ||
			be.Uint32(r[16:]) != 256 || be.Uint32(r[20:]) != 256 || be.Uint32(r[24:]) != 65536 {
			return nil
		}
		pic := terrainPage(raw[off:off+size])
		if pic == nil {
			return nil
		}
		at := image.Pt((i%nx)*256, (i/nx)*256)
		draw.Draw(atlas, pic.Bounds().Add(at), pic, image.Point{}, draw.Src)
	}
	return newMipTexture(atlas)
}

func terrainPage(packed []byte) *image.NRGBA {
	z, err := zlib.NewReader(bytes.NewReader(packed))
	if err != nil {
		return nil
	}
	defer z.Close()
	data := make([]byte, 65536)
	if _, err := io.ReadFull(z, data); err != nil {
		return nil
	}
	for i := 0; i < len(data); i += 2 {
		data[i], data[i+1] = data[i+1], data[i]
	}
	return decodePixels(3, data, 256, 256)
}

// Estimate horizon occlusion from the same full-resolution height field
// at every LOD. The direction tracks the fixed world light in arcVertex.
func (l *worldLand) horizon(x, z int) (float32, float32) {
	y := l.y(x, z)
	var block, rim float32
	for _, d := range [...]int{1, 2, 4, 8, 16, 32} {
		run := float32(d) * l.step
		slope := (l.y(x+(d*5+3)/6, z+d) - y) / run
		block = max(block, slope)
		if d == 2 || d == 8 || d == 32 {
			var sum float32
			for _, h := range [...]float32{l.y(x+d, z), l.y(x-d, z), l.y(x, z+d), l.y(x, z-d)} {
				sum += min(float32(1), max(float32(0), (h-y)/run))
			}
			rim = max(rim, sum*.25)
		}
	}
	return min(float32(1), max(float32(0), (block-1.52)/.65)), rim
}
