// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Attributes of a vertex, in the order they are stored in.
type vertexField struct {
	bit  uint32
	size int
}

var vertexFields = []vertexField{
	{0x1, 12},               // Position.
	{0x2, 4},                // Normal, one signed byte each.
	{0x8, 4},                // Texture coordinates, two halves.
	{0x10, 4},               // The second ones.
	{0x800, 4}, {0x1000, 4}, // Weights and bones.
	{0x4000, 4}, // Tangent.
	{0x8000, 4}, {0x10000, 4},
	{0x800000, 4 + 4},
}

type vertexStream struct {
	mask, stride uint32
	at           uint32
}

type MeshPart struct {
	Name      string    `json:"name"`
	Material  int       `json:"material"` // Index of the object, or -1.
	Texture   int       `json:"texture"`
	Positions []float32 `json:"-"`
	Normals   []float32 `json:"-"`
	UVs       []float32 `json:"-"`
	Tris      []uint32  `json:"-"`
	Bones     []uint16  `json:"-"`
	Weights   []uint8   `json:"-"`

	streams              []vertexStream
	mesh, vb, ib, vd, id *Object
	strip                bool
}

type Bone struct {
	Name   string     `json:"name"`
	Parent int        `json:"parent"`
	Pos    [3]float32 `json:"pos"`
}

type Model struct {
	Name  string
	Parts []*MeshPart
	Bones []Bone
}

func half(v uint16) float32 {
	e, m := int(v>>10&31), float64(v&1023)
	var f float64
	if e == 0 {
		f = math.Ldexp(m, -24)
	} else {
		f = math.Ldexp(1024+m, e-25)
	}
	if v&0x8000 != 0 {
		f = -f
	}
	return float32(f)
}

func toHalf(f float32) uint16 {
	b := math.Float32bits(f)
	sign, mag := uint16(b>>16&0x8000), b&0x7fffffff
	switch {
	case mag >= 0x47800000:
		return sign | 0x7bff
	case mag < 0x38800000:
		return sign | uint16(math.RoundToEven(float64(math.Float32frombits(mag))*(1<<24)))
	}
	h, rest := (mag-0x38000000)>>13, mag&0x1fff
	if rest > 0x1000 || rest == 0x1000 && h&1 == 1 {
		h++
	}
	return sign | uint16(min(h, 0x7bff))
}

func f32(b []byte) float32 { return math.Float32frombits(be.Uint32(b)) }

var errMesh = errors.New("the mesh has an unknown layout")

func parseStreams(b []byte) (count int, out []vertexStream, err error) {
	if len(b) < 36 {
		return 0, nil, errMesh
	}
	n := int(be.Uint32(b[16:]))
	if n < 1 || n > 4 || len(b) < 20+16*n {
		return 0, nil, errMesh
	}
	for i := 0; i < n; i++ {
		s := vertexStream{be.Uint32(b[20+16*i:]), be.Uint32(b[28+16*i:]), be.Uint32(b[32+16*i:])}
		size := uint32(0)
		for _, f := range vertexFields {
			if s.mask&f.bit != 0 {
				size += uint32(f.size)
			}
		}
		if s.stride < 4 || s.stride > 128 || size > s.stride {
			return 0, nil, errMesh
		}
		out = append(out, s)
	}
	return int(be.Uint32(b[12:])), out, nil
}

// field says where an attribute is in the data of the vertices.
func (m *MeshPart) field(bit uint32) (at, stride int) {
	for _, s := range m.streams {
		if s.mask&bit == 0 {
			continue
		}
		o := 0
		for _, f := range vertexFields {
			if f.bit == bit {
				return int(s.at) + o, int(s.stride)
			}
			if s.mask&f.bit != 0 {
				o += f.size
			}
		}
	}
	return -1, 0
}

type reader func(o *Object) ([]byte, error)

func (p *Package) linked(o *Object, kind int) *Object {
	for _, id := range p.Links(o) {
		if q := p.ByID[id]; q != nil && q.Kind() == kind {
			return q
		}
	}
	return nil
}

func (p *Package) loadPart(o *Object, read reader) (*MeshPart, error) {
	m := &MeshPart{Name: strings.TrimSuffix(o.Name, "_mesh"), Material: -1, Texture: -1, mesh: o}
	m.vb, m.ib = p.linked(o, kVB), p.linked(o, kIB)
	if m.vb == nil || m.ib == nil {
		return nil, errMesh
	}
	m.vd, m.id = p.ByName[m.vb.Name+"_gpudata"], p.ByName[m.ib.Name+"_gpudata"]
	if q := p.linked(m.vb, kVBData); q != nil {
		m.vd = q
	}
	if q := p.linked(m.ib, kIBData); q != nil {
		m.id = q
	}
	if m.vd == nil || m.id == nil {
		return nil, errMesh
	}
	if mat := p.linked(o, kMaterial); mat != nil {
		m.Material = mat.Index
		if t := p.diffuse(mat, read); t != nil {
			m.Texture = t.Index
		}
	}
	head, err := read(m.vb)
	if err != nil {
		return nil, err
	}
	n, streams, err := parseStreams(head)
	if err != nil {
		return nil, err
	}
	m.streams = streams
	d, err := read(m.vd)
	if err != nil {
		return nil, err
	}
	at, st := m.field(1)
	if at < 0 || n > 1<<20 {
		return nil, errMesh
	}
	for _, s := range streams {
		if int(s.at)+n*int(s.stride) > len(d) {
			return nil, errMesh
		}
	}
	m.Positions = make([]float32, 3*n)
	for i := range m.Positions {
		m.Positions[i] = f32(d[at+i/3*st+i%3*4:])
	}
	if at, st := m.field(2); at >= 0 {
		m.Normals = make([]float32, 3*n)
		for i := 0; i < n; i++ {
			for k := 0; k < 3; k++ {
				m.Normals[3*i+k] = float32(int8(d[at+i*st+3-k])) / 127
			}
		}
	}
	if at, st := m.field(8); at >= 0 {
		m.UVs = make([]float32, 2*n)
		for i := range m.UVs {
			m.UVs[i] = half(be.Uint16(d[at+i/2*st+i%2*2:]))
		}
	}
	if at, st := m.field(0x800); at >= 0 {
		mb, err := read(o)
		if err != nil || len(mb) < 0x38 {
			return nil, errMesh
		}
		cnt := (int(be.Uint32(mb[8:])) - 0x28) / 4
		if cnt < 0 || 0x38+4*cnt > len(mb) {
			return nil, errMesh
		}
		m.Weights, m.Bones = make([]uint8, 4*n), make([]uint16, 4*n)
		for i := 0; i < n; i++ {
			v := d[at+i*st:]
			for k := 0; k < 4; k++ {
				m.Weights[4*i+k] = v[3-k]
				if b := int(v[7-k]); v[3-k] != 0 && b < cnt {
					m.Bones[4*i+k] = uint16(be.Uint32(mb[0x38+4*b:]))
				}
			}
		}
	}
	ih, err := read(m.ib)
	if err != nil || len(ih) < 40 {
		return nil, errMesh
	}
	m.strip = be.Uint32(ih[24:]) == 1
	id, err := read(m.id)
	if err != nil {
		return nil, err
	}
	var run []uint32
	for i := 0; i+1 < len(id); i += 2 {
		v := uint32(be.Uint16(id[i:]))
		if v == 0xffff {
			run = run[:0]
			continue
		}
		if int(v) >= n {
			return nil, errMesh
		}
		run = append(run, v)
		k := len(run)
		if !m.strip {
			if k == 3 {
				m.Tris = append(m.Tris, run...)
				run = run[:0]
			}
			continue
		}
		if k < 3 {
			continue
		}
		a, b, c := run[k-3], run[k-2], run[k-1]
		if a == b || b == c || a == c {
			continue
		}
		if k%2 == 0 {
			a, b = b, a
		}
		m.Tris = append(m.Tris, a, b, c)
	}
	return m, nil
}

// diffuse finds the picture of a material.
func (p *Package) diffuse(mat *Object, read reader) *Object {
	var first *Object
	for _, id := range p.Links(mat) {
		q := p.ByID[id]
		if q == nil || q.Kind() != kTexture {
			continue
		}
		if n := strings.ToLower(q.Name); strings.Contains(n, "diffuse") || strings.Contains(n, "grimemap") {
			return q
		} else if first == nil && !strings.Contains(n, "normal") && !strings.Contains(n, "mask") {
			first = q
		}
	}
	return first
}

func (p *Package) LoadModel(o *Object, read reader) (*Model, error) {
	m := &Model{Name: o.Name}
	if o.Kind() == kMesh {
		part, err := p.loadPart(o, read)
		if err != nil {
			return nil, err
		}
		m.Parts = append(m.Parts, part)
		return m, nil
	}
	var last error
	for _, id := range p.Links(o) {
		q := p.ByID[id]
		if q == nil {
			continue
		}
		switch q.Kind() {
		case kMesh:
			part, err := p.loadPart(q, read)
			if err != nil {
				last = err
				continue
			}
			m.Parts = append(m.Parts, part)
		case kSkeleton:
			if b, err := read(q); err == nil {
				m.Bones = parseSkeleton(b)
			}
		}
	}
	if len(m.Parts) == 0 {
		if last == nil {
			last = errors.New("this model has no meshes in this package")
		}
		return nil, last
	}
	return m, nil
}

// parseSkeleton reads the matrices that take the model to each bone. The place of
// a bone is where its matrix gives zero.
func parseSkeleton(b []byte) []Bone {
	if len(b) < 16 {
		return nil
	}
	n := int(be.Uint32(b[12:]))
	if n > 512 || 16+76*n > len(b) {
		return nil
	}
	names := 8 + int(be.Uint32(b[8:])) + 4
	out := make([]Bone, n)
	for i := range out {
		r := b[16+76*i:]
		o := &out[i]
		o.Parent = int(int32(be.Uint32(r[4:])))
		if i == 0 || o.Parent >= i {
			o.Parent = -1
		}
		if at := names + int(be.Uint32(r[8:])); at < len(b) {
			o.Name = cstr(b, at)
		}
		for k := 0; k < 3; k++ {
			for c := 0; c < 3; c++ {
				o.Pos[k] -= f32(r[12+16*k+4*c:]) * f32(r[12+48+4*c:])
			}
		}
	}
	return out
}

func b64f(v []float32) string {
	b := make([]byte, 4*len(v))
	for i, f := range v {
		le.PutUint32(b[4*i:], math.Float32bits(f))
	}
	return base64.StdEncoding.EncodeToString(b)
}

func b64u(v []uint32) string {
	b := make([]byte, 4*len(v))
	for i, f := range v {
		le.PutUint32(b[4*i:], f)
	}
	return base64.StdEncoding.EncodeToString(b)
}

// ---- Export ----------------------------------------------------------------------------

func (m *Model) OBJ() []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "# %s\n", m.Name)
	base := 1
	for _, p := range m.Parts {
		fmt.Fprintf(&b, "o %s\n", strings.ReplaceAll(p.Name, " ", "_"))
		n := len(p.Positions) / 3
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "v %g %g %g\n", p.Positions[3*i], p.Positions[3*i+1], p.Positions[3*i+2])
		}
		for i := 0; i < n; i++ {
			u, v := float32(0), float32(0)
			if p.UVs != nil {
				u, v = p.UVs[2*i], p.UVs[2*i+1]
			}
			fmt.Fprintf(&b, "vt %g %g\n", u, 1-v)
		}
		for i := 0; i < n; i++ {
			x, y, z := float32(0), float32(1), float32(0)
			if p.Normals != nil {
				x, y, z = p.Normals[3*i], p.Normals[3*i+1], p.Normals[3*i+2]
			}
			fmt.Fprintf(&b, "vn %g %g %g\n", x, y, z)
		}
		for i := 0; i+2 < len(p.Tris); i += 3 {
			b.WriteString("f")
			for k := 0; k < 3; k++ {
				v := int(p.Tris[i+k]) + base
				fmt.Fprintf(&b, " %d/%d/%d", v, v, v)
			}
			b.WriteString("\n")
		}
		base += n
	}
	return b.Bytes()
}

// GLB writes a glTF file, with the bones and weights when there are any.
func (m *Model) GLB(textures map[int][]byte) []byte {
	type obj = map[string]any
	var bin bytes.Buffer
	var views, access []obj
	view := func(b []byte, target int) int {
		for bin.Len()%4 != 0 {
			bin.WriteByte(0)
		}
		v := obj{"buffer": 0, "byteOffset": bin.Len(), "byteLength": len(b)}
		if target != 0 {
			v["target"] = target
		}
		bin.Write(b)
		views = append(views, v)
		return len(views) - 1
	}
	acc := func(b []byte, target, comp, count int, kind string, extra obj) int {
		a := obj{"bufferView": view(b, target), "componentType": comp, "count": count, "type": kind}
		for k, v := range extra {
			a[k] = v
		}
		access = append(access, a)
		return len(access) - 1
	}
	floats := func(v []float32) []byte {
		b := make([]byte, 4*len(v))
		for i, f := range v {
			le.PutUint32(b[4*i:], math.Float32bits(f))
		}
		return b
	}
	var meshes, nodes, materials, images, texs []obj
	texOf := map[int]int{}
	roots := []int{}
	skinned := false
	if len(m.Bones) > 0 {
		for _, p := range m.Parts {
			skinned = skinned || p.Weights != nil
		}
	}
	for _, p := range m.Parts {
		n := len(p.Positions) / 3
		lo, hi := []float32{0, 0, 0}, []float32{0, 0, 0}
		for i, v := range p.Positions {
			if i < 3 {
				lo[i], hi[i] = v, v
			}
			lo[i%3], hi[i%3] = min(lo[i%3], v), max(hi[i%3], v)
		}
		attr := obj{"POSITION": acc(floats(p.Positions), 34962, 5126, n, "VEC3", obj{"min": lo, "max": hi})}
		if p.Normals != nil {
			nn := append([]float32(nil), p.Normals...)
			for i := 0; i+2 < len(nn); i += 3 {
				l := float32(math.Sqrt(float64(nn[i]*nn[i] + nn[i+1]*nn[i+1] + nn[i+2]*nn[i+2])))
				if l < 1e-4 {
					nn[i], nn[i+1], nn[i+2], l = 0, 1, 0, 1
				}
				nn[i], nn[i+1], nn[i+2] = nn[i]/l, nn[i+1]/l, nn[i+2]/l
			}
			attr["NORMAL"] = acc(floats(nn), 34962, 5126, n, "VEC3", nil)
		}
		if p.UVs != nil {
			attr["TEXCOORD_0"] = acc(floats(p.UVs), 34962, 5126, n, "VEC2", nil)
		}
		if skinned && p.Weights != nil {
			jb, wb := make([]byte, 8*n), make([]float32, 4*n)
			for i := 0; i < n; i++ {
				sum := 0
				for k := 0; k < 4; k++ {
					sum += int(p.Weights[4*i+k])
				}
				for k := 0; k < 4; k++ {
					le.PutUint16(jb[8*i+2*k:], p.Bones[4*i+k])
					wb[4*i+k] = float32(p.Weights[4*i+k]) / float32(max(sum, 1))
				}
			}
			attr["JOINTS_0"] = acc(jb, 34962, 5123, n, "VEC4", nil)
			attr["WEIGHTS_0"] = acc(floats(wb), 34962, 5126, n, "VEC4", nil)
		}
		ib := make([]byte, 4*len(p.Tris))
		for i, v := range p.Tris {
			le.PutUint32(ib[4*i:], v)
		}
		prim := obj{"attributes": attr, "indices": acc(ib, 34963, 5125, len(p.Tris), "SCALAR", nil)}
		pbr := obj{"metallicFactor": 0.0, "roughnessFactor": 0.6}
		if t := textures[p.Texture]; t != nil {
			k, ok := texOf[p.Texture]
			if !ok {
				k = len(texs)
				texOf[p.Texture] = k
				images = append(images, obj{"bufferView": view(t, 0), "mimeType": "image/png"})
				texs = append(texs, obj{"source": k})
			}
			pbr["baseColorTexture"] = obj{"index": k}
		}
		prim["material"] = len(materials)
		materials = append(materials, obj{"name": p.Name, "pbrMetallicRoughness": pbr, "doubleSided": true})
		node := obj{"name": p.Name, "mesh": len(meshes)}
		if _, ok := attr["JOINTS_0"]; ok {
			node["skin"] = 0
		}
		meshes = append(meshes, obj{"name": p.Name, "primitives": []obj{prim}})
		roots = append(roots, len(nodes))
		nodes = append(nodes, node)
	}
	doc := obj{"asset": obj{"version": "2.0", "generator": "Arc Mod Manager"}, "scene": 0}
	if skinned {
		first := len(nodes)
		joints := make([]int, len(m.Bones))
		inv := make([]float32, 0, 16*len(m.Bones))
		kids := make([][]int, len(m.Bones))
		for i, b := range m.Bones {
			joints[i] = first + i
			if b.Parent >= 0 {
				kids[b.Parent] = append(kids[b.Parent], first+i)
			} else {
				roots = append(roots, first+i)
			}
			inv = append(inv, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, -b.Pos[0], -b.Pos[1], -b.Pos[2], 1)
		}
		for i, b := range m.Bones {
			t := b.Pos
			if b.Parent >= 0 {
				for k := range t {
					t[k] -= m.Bones[b.Parent].Pos[k]
				}
			}
			n := obj{"name": b.Name, "translation": t}
			if len(kids[i]) > 0 {
				n["children"] = kids[i]
			}
			nodes = append(nodes, n)
		}
		doc["skins"] = []obj{{"joints": joints, "inverseBindMatrices": acc(floats(inv), 0, 5126, len(m.Bones), "MAT4", nil)}}
	}
	doc["scenes"] = []obj{{"nodes": roots}}
	doc["nodes"], doc["meshes"], doc["materials"] = nodes, meshes, materials
	if len(images) > 0 {
		doc["images"], doc["textures"] = images, texs
	}
	for bin.Len()%4 != 0 {
		bin.WriteByte(0)
	}
	doc["bufferViews"], doc["accessors"], doc["buffers"] = views, access, []obj{{"byteLength": bin.Len()}}
	js, _ := json.Marshal(doc)
	for len(js)%4 != 0 {
		js = append(js, ' ')
	}
	out := make([]byte, 20, 28+len(js)+bin.Len())
	copy(out, "glTF")
	le.PutUint32(out[4:], 2)
	le.PutUint32(out[8:], uint32(28+len(js)+bin.Len()))
	le.PutUint32(out[12:], uint32(len(js)))
	copy(out[16:], "JSON")
	out = append(out, js...)
	var h [8]byte
	le.PutUint32(h[:], uint32(bin.Len()))
	copy(h[4:], "BIN\x00")
	return append(append(out, h[:]...), bin.Bytes()...)
}

// ---- Import ----------------------------------------------------------------------------

type objGroup struct {
	name    string
	corners [][3]int
}

// parseOBJ reads a Wavefront file into parts with one index for each corner.
func parseOBJ(b []byte) ([]*MeshPart, error) {
	var v, vt, vn []float32
	var groups []*objGroup
	cur := &objGroup{}
	groups = append(groups, cur)
	num := func(f []string, n int) ([]float32, error) {
		out := make([]float32, n)
		if len(f) < n+1 {
			return nil, errors.New("the OBJ file is damaged")
		}
		for i := range out {
			x, err := strconv.ParseFloat(f[i+1], 32)
			if err != nil {
				return nil, errors.New("the OBJ file has a number that cannot be read")
			}
			out[i] = float32(x)
		}
		return out, nil
	}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		var err error
		var x []float32
		switch f[0] {
		case "v":
			x, err = num(f, 3)
			v = append(v, x...)
		case "vt":
			x, err = num(f, 2)
			vt = append(vt, x...)
		case "vn":
			x, err = num(f, 3)
			vn = append(vn, x...)
		case "o", "g":
			cur = &objGroup{name: strings.Join(f[1:], " ")}
			groups = append(groups, cur)
		case "f":
			var c [][3]int
			for _, s := range f[1:] {
				t := [3]int{-1, -1, -1}
				for k, q := range strings.SplitN(s, "/", 3) {
					if q == "" {
						continue
					}
					i, e := strconv.Atoi(q)
					n := []int{len(v) / 3, len(vt) / 2, len(vn) / 3}[k]
					if i < 0 {
						i += n + 1
					}
					if e != nil || i < 1 || i > n {
						return nil, errors.New("the OBJ file has a face with an unknown point")
					}
					t[k] = i - 1
				}
				if t[0] < 0 {
					return nil, errors.New("the OBJ file is damaged")
				}
				c = append(c, t)
			}
			for i := 2; i < len(c); i++ {
				cur.corners = append(cur.corners, c[0], c[i-1], c[i])
			}
		}
		if err != nil {
			return nil, err
		}
	}
	var out []*MeshPart
	for _, g := range groups {
		if len(g.corners) == 0 {
			continue
		}
		m := &MeshPart{Name: g.name, UVs: []float32{}, Normals: []float32{}}
		seen := map[[3]int]uint32{}
		hasN := true
		for _, c := range g.corners {
			i, ok := seen[c]
			if !ok {
				i = uint32(len(m.Positions) / 3)
				seen[c] = i
				m.Positions = append(m.Positions, v[3*c[0]:3*c[0]+3]...)
				if c[1] >= 0 {
					m.UVs = append(m.UVs, vt[2*c[1]], 1-vt[2*c[1]+1])
				} else {
					m.UVs = append(m.UVs, 0, 0)
				}
				if c[2] >= 0 {
					m.Normals = append(m.Normals, vn[3*c[2]:3*c[2]+3]...)
				} else {
					hasN = false
					m.Normals = append(m.Normals, 0, 0, 0)
				}
			}
			m.Tris = append(m.Tris, i)
		}
		if !hasN {
			m.makeNormals()
		}
		out = append(out, m)
	}
	if len(out) == 0 {
		return nil, errors.New("the OBJ file has no faces")
	}
	return out, nil
}

func cross(a, b [3]float32) [3]float32 {
	return [3]float32{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}

func (m *MeshPart) point(i uint32) [3]float32 {
	return [3]float32{m.Positions[3*i], m.Positions[3*i+1], m.Positions[3*i+2]}
}

func sub(a, b [3]float32) [3]float32 { return [3]float32{a[0] - b[0], a[1] - b[1], a[2] - b[2]} }

func norm(a [3]float32) [3]float32 {
	l := float32(math.Sqrt(float64(a[0]*a[0] + a[1]*a[1] + a[2]*a[2])))
	if l < 1e-12 {
		return [3]float32{0, 1, 0}
	}
	return [3]float32{a[0] / l, a[1] / l, a[2] / l}
}

func (m *MeshPart) makeNormals() {
	sum := map[[3]float32][3]float32{}
	for i := 0; i+2 < len(m.Tris); i += 3 {
		a, b, c := m.point(m.Tris[i]), m.point(m.Tris[i+1]), m.point(m.Tris[i+2])
		n := cross(sub(b, a), sub(c, a))
		for _, p := range [][3]float32{a, b, c} {
			s := sum[p]
			sum[p] = [3]float32{s[0] + n[0], s[1] + n[1], s[2] + n[2]}
		}
	}
	for i := 0; i < len(m.Positions)/3; i++ {
		n := norm(sum[m.point(uint32(i))])
		copy(m.Normals[3*i:], n[:])
	}
}

// tangents gives the direction of the texture at each vertex, and its handedness.
func (m *MeshPart) tangents() [][4]float32 {
	n := len(m.Positions) / 3
	s, t := make([][3]float32, n), make([][3]float32, n)
	for i := 0; i+2 < len(m.Tris); i += 3 {
		a, b, c := m.Tris[i], m.Tris[i+1], m.Tris[i+2]
		e, f := sub(m.point(b), m.point(a)), sub(m.point(c), m.point(a))
		u1, v1 := m.UVs[2*b]-m.UVs[2*a], m.UVs[2*b+1]-m.UVs[2*a+1]
		u2, v2 := m.UVs[2*c]-m.UVs[2*a], m.UVs[2*c+1]-m.UVs[2*a+1]
		d := u1*v2 - u2*v1
		if d == 0 {
			continue
		}
		for k := 0; k < 3; k++ {
			x, y := (e[k]*v2-f[k]*v1)/d, (f[k]*u1-e[k]*u2)/d
			for _, j := range []uint32{a, b, c} {
				s[j][k] += x
				t[j][k] += y
			}
		}
	}
	out := make([][4]float32, n)
	for i := range out {
		N := [3]float32{m.Normals[3*i], m.Normals[3*i+1], m.Normals[3*i+2]}
		d := N[0]*s[i][0] + N[1]*s[i][1] + N[2]*s[i][2]
		T := norm([3]float32{s[i][0] - N[0]*d, s[i][1] - N[1]*d, s[i][2] - N[2]*d})
		h := float32(1)
		if c := cross(N, T); c[0]*t[i][0]+c[1]*t[i][1]+c[2]*t[i][2] < 0 {
			h = -1
		}
		out[i] = [4]float32{T[0], T[1], T[2], h}
	}
	return out
}

const restart = 0xffff

// makeStrips joins triangles to strips.
func makeStrips(tris []uint32) []uint32 {
	type next struct{ tri, v uint32 }
	edges := make(map[uint64][]next, len(tris))
	key := func(a, b uint32) uint64 { return uint64(a)<<32 | uint64(b) }
	n := len(tris) / 3
	for i := 0; i < n; i++ {
		t := tris[3*i:]
		edges[key(t[0], t[1])] = append(edges[key(t[0], t[1])], next{uint32(i), t[2]})
		edges[key(t[1], t[2])] = append(edges[key(t[1], t[2])], next{uint32(i), t[0]})
		edges[key(t[2], t[0])] = append(edges[key(t[2], t[0])], next{uint32(i), t[1]})
	}
	used := make([]bool, n)
	var out []uint32
	for i := 0; i < n; i++ {
		if used[i] {
			continue
		}
		var best, bestTaken []uint32
		for turn := 0; turn < 3; turn++ {
			strip := []uint32{tris[3*i+turn], tris[3*i+(turn+1)%3], tris[3*i+(turn+2)%3]}
			taken := []uint32{uint32(i)}
			used[i] = true
			for {
				x, y := strip[len(strip)-2], strip[len(strip)-1]
				if len(strip)%2 == 1 {
					x, y = y, x
				}
				found := false
				for _, c := range edges[key(x, y)] {
					if !used[c.tri] {
						used[c.tri] = true
						taken = append(taken, c.tri)
						strip = append(strip, c.v)
						found = true
						break
					}
				}
				if !found {
					break
				}
			}
			for _, t := range taken {
				used[t] = false
			}
			if len(strip) > len(best) {
				best, bestTaken = strip, taken
			}
		}
		for _, t := range bestTaken {
			used[t] = true
		}
		if len(out) > 0 {
			out = append(out, restart)
		}
		out = append(out, best...)
	}
	return out
}

func snorm(f float32) byte { return byte(int8(math.Round(float64(max(-1, min(1, f)) * 127)))) }

// replace makes the data of a mesh from other vertices and triangles. What the
// file does not say comes from the nearest vertex of the old mesh.
func (m *MeshPart) replace(in *MeshPart, read reader) (map[int]Change, error) {
	n := len(in.Positions) / 3
	if n >= restart {
		return nil, fmt.Errorf("%s has %d vertices, and one mesh can have at most 65534", in.Name, n)
	}
	old, err := read(m.vd)
	if err != nil {
		return nil, err
	}
	oldN := len(m.Positions) / 3
	var out []byte
	near := nearest(m.Positions)
	from := make([]int, n)
	// Vertices that did not move keep everything, also what is not understood.
	type spot struct {
		p  [3]float32
		uv [2]uint16
		n  [3]int8
	}
	place := func(m *MeshPart, i int) (s spot) {
		s.p = m.point(uint32(i))
		if m.UVs != nil {
			s.uv = [2]uint16{toHalf(m.UVs[2*i]), toHalf(m.UVs[2*i+1])}
		}
		if m.Normals != nil {
			for k := range s.n {
				s.n[k] = int8(math.Round(float64(m.Normals[3*i+k]) * 16))
			}
		}
		return
	}
	known := map[spot]int{}
	for i := 0; i < oldN; i++ {
		known[place(m, i)] = i
	}
	kept := make([]bool, n)
	for i := range from {
		s := place(in, i)
		if m.UVs == nil {
			s.uv = [2]uint16{}
		}
		if m.Normals == nil {
			s.n = [3]int8{}
		}
		if from[i], kept[i] = known[s]; !kept[i] {
			from[i] = near(s.p)
		}
	}
	tan := in.tangents()
	flip := m.tangentSign(old)
	header, err := read(m.vb)
	if err != nil {
		return nil, err
	}
	header = append([]byte(nil), header...)
	be.PutUint32(header[12:], uint32(n))
	for si, s := range m.streams {
		for len(out)%16 != 0 {
			out = append(out, 0)
		}
		start := len(out)
		be.PutUint32(header[32+16*si:], uint32(start))
		st := int(s.stride)
		out = append(out, make([]byte, n*st)...)
		for i := 0; i < n; i++ {
			d := out[start+i*st : start+(i+1)*st]
			copy(d, old[int(s.at)+min(from[i], oldN-1)*st:])
			o := 0
			for _, f := range vertexFields {
				if s.mask&f.bit == 0 {
					continue
				}
				switch f.bit {
				case 1:
					for k := 0; k < 3; k++ {
						be.PutUint32(d[o+4*k:], math.Float32bits(in.Positions[3*i+k]))
					}
				case 2:
					for k := 0; k < 3; k++ {
						d[o+3-k] = snorm(in.Normals[3*i+k])
					}
				case 8:
					be.PutUint16(d[o:], toHalf(in.UVs[2*i]))
					be.PutUint16(d[o+2:], toHalf(in.UVs[2*i+1]))
				case 0x4000:
					if kept[i] {
						break
					}
					for k := 0; k < 3; k++ {
						d[o+3-k] = snorm(tan[i][k])
					}
					d[o] = snorm(tan[i][3] * flip)
				}
				o += f.size
			}
		}
	}
	for len(out)%16 != 0 {
		out = append(out, 0)
	}
	idx := in.Tris
	if m.strip {
		idx = makeStrips(in.Tris)
	}
	ib := make([]byte, 2*len(idx))
	for i, v := range idx {
		be.PutUint16(ib[2*i:], uint16(v))
	}
	ih, err := read(m.ib)
	if err != nil {
		return nil, err
	}
	ih = append([]byte(nil), ih...)
	be.PutUint32(ih[28:], uint32(len(in.Tris)/3))
	be.PutUint32(ih[32:], uint32(len(idx)))
	be.PutUint32(ih[36:], uint32(n))
	mb, err := read(m.mesh)
	if err != nil {
		return nil, err
	}
	mb = append([]byte(nil), mb...)
	lo, hi := bounds(in.Positions)
	putBounds(mb[16:], lo, hi)
	return map[int]Change{m.vd.Index: {Data: out}, m.vb.Index: {Data: header}, m.id.Index: {Data: ib},
		m.ib.Index: {Data: ih}, m.mesh.Index: {Data: mb}}, nil
}

// tangentSign tells which way the game writes the handedness, from the old mesh.
func (m *MeshPart) tangentSign(d []byte) float32 {
	at, st := m.field(0x4000)
	if at < 0 || m.UVs == nil || m.Normals == nil {
		return 1
	}
	sum := 0
	for i, t := range m.tangents() {
		s := int8(d[at+i*st])
		if s > 0 == (t[3] > 0) {
			sum++
		} else {
			sum--
		}
	}
	if sum < 0 {
		return -1
	}
	return 1
}

func bounds(p []float32) (lo, hi [3]float32) {
	for k := range lo {
		lo[k], hi[k] = float32(math.Inf(1)), float32(math.Inf(-1))
	}
	for i, v := range p {
		lo[i%3], hi[i%3] = min(lo[i%3], v), max(hi[i%3], v)
	}
	return
}

// putBounds writes the middle, the radius and the corners.
func putBounds(b []byte, lo, hi [3]float32) {
	put := func(i int, f float32) { be.PutUint32(b[4*i:], math.Float32bits(f)) }
	r := 0.0
	for k := 0; k < 3; k++ {
		put(k, (lo[k]+hi[k])/2)
		put(4+k, lo[k])
		put(7+k, hi[k])
		r += float64(hi[k]-lo[k]) * float64(hi[k]-lo[k])
	}
	put(3, float32(math.Sqrt(r)/2))
}

// nearest makes a function that finds the closest of some points.
func nearest(pts []float32) func([3]float32) int {
	n := len(pts) / 3
	lo, hi := bounds(pts)
	size := float32(1e-6)
	for k := 0; k < 3; k++ {
		size = max(size, hi[k]-lo[k])
	}
	size /= float32(max(1, int(math.Cbrt(float64(n)))))
	cell := func(p [3]float32) (c [3]int) {
		for k := range c {
			c[k] = int(math.Floor(float64((max(lo[k], min(hi[k], p[k])) - lo[k]) / size)))
		}
		return
	}
	grid := map[[3]int][]int{}
	for i := 0; i < n; i++ {
		c := cell([3]float32{pts[3*i], pts[3*i+1], pts[3*i+2]})
		grid[c] = append(grid[c], i)
	}
	return func(p [3]float32) int {
		c := cell(p)
		best, far := 0, float32(math.Inf(1))
		found := -1
		for r := 0; r < 200; r++ {
			if found >= 0 && r > found+1 {
				break
			}
			for x := c[0] - r; x <= c[0]+r; x++ {
				for y := c[1] - r; y <= c[1]+r; y++ {
					for z := c[2] - r; z <= c[2]+r; z++ {
						if r > 0 && x != c[0]-r && x != c[0]+r && y != c[1]-r && y != c[1]+r && z != c[2]-r && z != c[2]+r {
							continue
						}
						for _, i := range grid[[3]int{x, y, z}] {
							a, b, d := pts[3*i]-p[0], pts[3*i+1]-p[1], pts[3*i+2]-p[2]
							if e := a*a + b*b + d*d; e < far {
								best, far = i, e
								if found < 0 {
									found = r
								}
							}
						}
					}
				}
			}
		}
		return best
	}
}

// ImportOBJ replaces meshes of a model. Parts go by their names, or by their
// order when the names say nothing.
func (p *Package) ImportOBJ(o *Object, file []byte, read reader) (map[int]Change, int, error) {
	model, err := p.LoadModel(o, read)
	if err != nil {
		return nil, 0, err
	}
	in, err := parseOBJ(file)
	if err != nil {
		return nil, 0, err
	}
	match := map[*MeshPart]*MeshPart{}
	for _, q := range in {
		for _, m := range model.Parts {
			a, b := strings.ToLower(strings.ReplaceAll(m.Name, " ", "_")), strings.ToLower(q.Name)
			if match[m] == nil && (a == b || strings.HasPrefix(b, a+".") || strings.HasPrefix(b, a+"_")) {
				match[m] = q
				break
			}
		}
	}
	if len(match) == 0 {
		if len(in) != len(model.Parts) {
			return nil, 0, fmt.Errorf("the OBJ file has %d objects and the model has %d meshes. Name the objects like the meshes: %s",
				len(in), len(model.Parts), partNames(model))
		}
		for i, m := range model.Parts {
			match[m] = in[i]
		}
	}
	out := map[int]Change{}
	for m, q := range match {
		c, err := m.replace(q, read)
		if err != nil {
			return nil, 0, err
		}
		for k, v := range c {
			out[k] = v
		}
	}
	if o.Kind() == kModel {
		var all []float32
		for _, m := range model.Parts {
			if q := match[m]; q != nil {
				all = append(all, q.Positions...)
			} else {
				all = append(all, m.Positions...)
			}
		}
		b, err := read(o)
		if err != nil {
			return nil, 0, err
		}
		if len(b) >= 48 {
			b = append([]byte(nil), b...)
			lo, hi := bounds(all)
			putBounds(b[8:], lo, hi)
			out[o.Index] = Change{Data: b}
		}
	}
	return out, len(match), nil
}

func partNames(m *Model) string {
	var s []string
	for _, p := range m.Parts {
		s = append(s, p.Name)
	}
	return strings.Join(s, ", ")
}
