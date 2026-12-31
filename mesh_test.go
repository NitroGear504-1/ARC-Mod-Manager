// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"math"
	"testing"
)

func TestMeshes(t *testing.T) {
	masks := map[uint32]int{}
	bad := 0
	for _, f := range games(t) {
		p, _ := OpenPackage(f)
		n := 0
		for _, o := range p.Objects {
			if o.Kind() != kModel {
				continue
			}
			m, err := p.LoadModel(o, p.Read)
			if err != nil {
				bad++
				t.Error(p.Name, o.Name, err)
				continue
			}
			for _, q := range m.Parts {
				for _, s := range q.streams {
					masks[s.mask]++
				}
				// The texture coordinates and normals make sense.
				off := 0
				for i := 0; i+2 < len(q.Normals); i += 3 {
					l := math.Sqrt(float64(q.Normals[i]*q.Normals[i] + q.Normals[i+1]*q.Normals[i+1] + q.Normals[i+2]*q.Normals[i+2]))
					if l < 0.9 || l > 1.1 {
						off++
					}
				}
				if off*10 > len(q.Normals)/3 {
					t.Log("normals", o.Name, q.Name, off, len(q.Normals)/3, q.streams)
				}
				ih, _ := p.Read(q.ib)
				if int(be.Uint32(ih[28:])) != len(q.Tris)/3 {
					t.Log("tris", q.Name, be.Uint32(ih[28:]), len(q.Tris)/3)
				}
			}
			n++
			if n%20 == 1 {
				ch, k, err := p.ImportOBJ(o, m.OBJ(), p.Read)
				if err != nil || k != len(m.Parts) {
					t.Fatal(o.Name, err, k)
				}
				read := func(o *Object) ([]byte, error) {
					if c, ok := ch[o.Index]; ok {
						return c.Data, nil
					}
					return p.Read(o)
				}
				m2, err := p.LoadModel(o, read)
				if err != nil {
					t.Fatal(o.Name, err)
				}
				for i, a := range m.Parts {
					b := m2.Parts[i]
					if len(a.Tris) != len(b.Tris) {
						t.Error("tris", a.Name, len(a.Tris), len(b.Tris))
					}
					sum := func(m *MeshPart) (s float64) {
						for i := 0; i+2 < len(m.Tris); i += 3 {
							a, b, c := m.point(m.Tris[i]), m.point(m.Tris[i+1]), m.point(m.Tris[i+2])
							n := cross(sub(b, a), sub(c, a))
							s += math.Sqrt(float64(n[0]*n[0]+n[1]*n[1]+n[2]*n[2])) * (4 + float64(m.Normals[3*m.Tris[i]]+m.Normals[3*m.Tris[i+1]]+m.Normals[3*m.Tris[i+2]]))
						}
						return
					}
					if a.Normals != nil {
						if x, y := sum(a), sum(b); math.Abs(x-y) > 1e-3*(1+math.Abs(x)) {
							t.Error("area", a.Name, x, y)
						}
					}
					da, _ := p.Read(a.vd)
					db, _ := read(b.vd)
					ia, _ := p.Read(a.id)
					ib, _ := read(b.id)
					if at, st := a.field(0x4000); at >= 0 && n == 1 {
						bt, bs := b.field(0x4000)
						near := nearest(b.Positions)
						dot, sign, cnt := 0.0, 0, 0
						for i := 0; i < len(a.Positions)/3; i++ {
							j := near(a.point(uint32(i)))
							if a.UVs[2*i] != b.UVs[2*j] {
								continue
							}
							x, y := da[at+i*st:], db[bt+j*bs:]
							for k := 1; k < 4; k++ {
								dot += float64(int8(x[k])) / 127 * float64(int8(y[k])) / 127
							}
							if x[0] == y[0] {
								sign++
							}
							cnt++
						}
						t.Logf("%s tangents %.3f signs %.3f of %d", a.Name, dot/float64(cnt), float64(sign)/float64(cnt), cnt)
					}
					if n == 1 {
						t.Log(a.Name, "vb", len(da), len(db), "ib", len(ia), len(ib), "bones", len(m.Bones), "tex", a.Texture)
					}
				}
			}
		}
	}
	t.Log(masks, bad)
}
