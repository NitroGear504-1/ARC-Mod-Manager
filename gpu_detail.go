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

// One high page covers 128 terrain samples. Keep only the clicked page
// and its neighbours. The low atlas remains available over the entire map.
const highEdge = 768

type terrainBank struct {
	table []byte
	stream *Object
	nx, nz int
}

type terrainPatch struct {
	rect image.Rectangle
	texture *mipTexture
	uv [4]float32
}

func highBank(p *Package, table, stream *Object, l *worldLand) *terrainBank {
	if table == nil || stream == nil || table.Size < 108 || table.Size > 1<<20 || stream.Size <= 0 {
		return nil
	}
	b, err := p.Read(table)
	if err != nil || len(b) < 28 {
		return nil
	}
	nx, nz := int(be.Uint32(b[16:])), int(be.Uint32(b[20:]))
	if nx < 1 || nz < 1 || nx > 16 || nz > 16 || nx*128 != l.width || nz*128 != l.depth ||
		be.Uint32(b[24:]) != 128 || len(b) < 28+nx*nz*80 {
		return nil
	}
	return &terrainBank{b[28:], stream, nx, nz}
}

func (b *terrainBank) window(x, z float64, step float32) image.Rectangle {
	unit := 128 * float64(step)
	if !(x >= 0 && z >= 0 && x < float64(b.nx)*unit && z < float64(b.nz)*unit) {
		return image.Rectangle{}
	}
	i := max(0, min(b.nx-3, int(x/unit)-1))
	j := max(0, min(b.nz-3, int(z/unit)-1))
	return image.Rect(i, j, min(i+3,b.nx), min(j+3,b.nz))
}

func (b *terrainBank) page(p *Package, i int) *image.NRGBA {
	if i < 0 || i >= b.nx*b.nz || len(b.table) < (i+1)*80 {
		return nil
	}
	r := b.table[i*80:]
	size, off := int64(be.Uint32(r[8:])), int64(be.Uint32(r[12:]))
	if size <= 0 || size > 2<<20 || off+size > b.stream.Size ||
		be.Uint32(r[16:]) != highEdge || be.Uint32(r[20:]) != highEdge ||
		be.Uint32(r[24:]) != highEdge*highEdge || be.Uint32(r[28:]) != 0 {
		return nil
	}
	raw, err := p.sectionBytes(b.stream.Sec, b.stream.Off+off, size)
	if err != nil {
		return nil
	}
	return highColor(raw)
}

func highColor(raw []byte) *image.NRGBA {
	z, err := zlib.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	defer z.Close()
	// Only decompress the first BC3 plane. Other channels follow it.
	data := make([]byte, highEdge*highEdge)
	if _, err := io.ReadFull(z, data); err != nil {
		return nil
	}
	for i := 0; i < len(data); i += 2 {
		data[i], data[i+1] = data[i+1], data[i]
	}
	return decodePixels(3, data, highEdge, highEdge)
}

func (b *terrainBank) load(p *Package, r image.Rectangle) *terrainPatch {
	if r.Empty() || r.Dx() > 3 || r.Dy() > 3 || !r.In(image.Rect(0,0,b.nx,b.nz)) {
		return nil
	}
	atlas := image.NewNRGBA(image.Rect(0,0,r.Dx()*highEdge,r.Dy()*highEdge))
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			im := b.page(p, y*b.nx+x)
			if im == nil {
				return nil
			}
			dst := image.Pt((x-r.Min.X)*highEdge, (y-r.Min.Y)*highEdge)
			draw.Draw(atlas, im.Bounds().Add(dst), im, image.Point{}, draw.Src)
		}
	}
	dx, dy := float32(r.Dx()), float32(r.Dy())
	return &terrainPatch{r, &mipTexture{levels: []*image.NRGBA{atlas}}, [4]float32{
		float32(b.nx)/dx, float32(b.nz)/dy, -float32(r.Min.X)/dx, -float32(r.Min.Y)/dy,
	}}
}

func (g *Gui) focusDetail(v, bg *MeshView, point [3]float64) {
	w := bg.world
	if !w.hd || w.land == nil || w.land.bank == nil {
		return
	}
	b := w.land.bank
	r := b.window(point[0], point[2], w.land.step)
	if r.Empty() || (w.patch != nil && w.patch.rect == r) {
		return
	}
	g.after = append(g.after, func() {
		var patch *terrainPatch
		g.run("Reading nearby terrain textures", func(say func(string)) error {
			patch = b.load(w.pkg, r)
			if patch == nil {
				return fmt.Errorf("high terrain pages unavailable, using the base texture")
			}
			return nil
		}, func() {
			if g.scenery == bg {
				w.patch, v.fresh, bg.fresh = patch, false, false
			}
		})
	})
}
