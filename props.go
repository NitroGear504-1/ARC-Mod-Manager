// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Prop is one line of the property editor.
type Prop struct {
	Key    string `json:"k"` // Empty when it cannot be changed.
	Name   string `json:"n"`
	Type   string `json:"t"`
	Value  any    `json:"v,omitempty"`
	Parent int    `json:"p"` // Index of the line above it in the tree, or -1.
	Note   string `json:"note,omitempty"`
	Max    int    `json:"max,omitempty"`
	at     int
	node   int
}

// ClassProp is a property that a class of entities has.
type ClassProp struct {
	Hash, Type, Offset uint32
	Default            []byte
	Flags              uint32
	Name               string
	at                 int // Of the default value.
}

type Class struct {
	Hash, Size uint32
	Name       string
	Props      []ClassProp
}

func hex32(v uint32) string { return fmt.Sprintf("0x%08X", v) }

func hashText(v uint32) string {
	if s, ok := nameOfHash(v); ok && v != 0 {
		return s
	}
	return hex32(v)
}

// parseClasses reads the definitions of entities and events.
func parseClasses(b []byte) (out []Class, err error) {
	defer guard(&err)
	n := int(be.Uint32(b[4:]))
	base := 8 + 4*n
	for i := 0; i < n; i++ {
		h := b[base+int(be.Uint32(b[8+4*i:])):]
		w := func(k int) int { return int(be.Uint32(h[4*k:])) }
		d := h[24:]
		c := Class{Hash: be.Uint32(d[w(0):]), Size: be.Uint32(d[w(1):]), Name: cstr(d, w(5))}
		l := d[w(4):]
		cnt := int(be.Uint32(l))
		for k := 0; k < cnt; k++ {
			q := l[4+4*cnt+int(be.Uint32(l[4+4*k:])):]
			o := func(j int) int { return int(be.Uint32(q[4*j:])) }
			v := q[24:]
			c.Props = append(c.Props, ClassProp{be.Uint32(v), be.Uint32(v[4:]), be.Uint32(v[8:]),
				v[o(3):o(4)], be.Uint32(v[o(4):]), cstr(v, o(5)), len(b) - len(v) + o(3)})
		}
		out = append(out, c)
	}
	return
}

func guard(err *error) {
	if recover() != nil {
		*err = errors.New("this object has an unknown layout")
	}
}

type valueType struct {
	name string
	size int
}

// Types of the values of entities.
var valueTypes = map[uint32]valueType{
	0: {"int", 4}, 1: {"int", 4}, 4: {"float", 4}, 8: {"bool", 4}, 9: {"text", 256}, 10: {"entity", 4},
	11: {"matrix", 64}, 12: {"vec3", 12}, 14: {"color", 16}, 15: {"resource", 4}, 17: {"pointer", 4},
	18: {"enum", 4}, 19: {"vec2", 8}, 20: {"id", 4},
}

func floatsAt(b []byte, n int) []float32 {
	out := make([]float32, n)
	for i := range out {
		out[i] = f32(b[4*i:])
		if f := float64(out[i]); math.IsNaN(f) || math.IsInf(f, 0) {
			out[i] = 0
		}
	}
	return out
}

func decodeValue(b []byte, at int, t string) any {
	d := b[at:]
	switch t {
	case "int", "enum", "entity", "resource", "pointer":
		return int32(be.Uint32(d))
	case "bool":
		return be.Uint32(d) != 0
	case "float":
		return floatsAt(d, 1)[0]
	case "vec2":
		return floatsAt(d, 2)
	case "vec3":
		return floatsAt(d, 3)
	case "color", "vec4":
		return floatsAt(d, 4)
	case "matrix":
		return floatsAt(d, 16)
	case "id":
		return hashText(be.Uint32(d))
	}
	return nil
}

func editable(t string) bool { return t != "resource" && t != "pointer" }

func (l *propList) value(parent int, name string, b []byte, at int, t string, max int) int {
	p := Prop{Name: name, Type: t, Parent: parent, at: at, node: -1, Max: max}
	if t == "text" {
		p.Value = strings.ToValidUTF8(cstr(b[:at+max], at), "?")
	} else {
		p.Value = decodeValue(b, at, t)
	}
	if editable(t) {
		p.Key = strconv.Itoa(at) + ":" + t
	}
	l.p = append(l.p, p)
	return len(l.p) - 1
}

func (l *propList) group(parent int, name, note string) int {
	l.p = append(l.p, Prop{Name: name, Type: "group", Parent: parent, Note: note, node: -1})
	return len(l.p) - 1
}

type propList struct{ p []Prop }

func classProps(b []byte) ([]Prop, error) {
	c, err := parseClasses(b)
	if err != nil {
		return nil, err
	}
	l := &propList{}
	for _, c := range c {
		g := l.group(-1, c.Name, fmt.Sprintf("%d bytes, defaults", c.Size))
		for _, q := range c.Props {
			t, ok := valueTypes[q.Type]
			if !ok || len(q.Default) < t.size {
				l.group(g, q.Name, "inner object")
				continue
			}
			l.value(g, q.Name, b, q.at, t.name, t.size)
		}
	}
	return l.p, nil
}

func entityProps(b []byte, classes map[uint32]*Class) (out []Prop, err error) {
	defer guard(&err)
	l := &propList{}
	n := int(be.Uint32(b[12:]))
	base := 16 + 4*n
	type element struct {
		name string
		d    []byte
		at   int
		h    [6]int
	}
	var els []element
	for i := 0; i < n; i++ {
		at := base + int(be.Uint32(b[16+4*i:]))
		var e element
		for k := range e.h {
			e.h[k] = int(be.Uint32(b[at+4*k:]))
		}
		e.at = at + 24
		e.name = cstr(b, e.at+e.h[1])
		els = append(els, e)
	}
	for i, e := range els {
		at := e.at + e.h[2]
		hash, size := be.Uint32(b[at:]), int(be.Uint32(b[at+4:]))
		c := classes[hash]
		note := hashText(hash)
		if c != nil {
			note = c.Name
		}
		g := l.group(-1, e.name, note)
		l.p[g].Name = fmt.Sprintf("%d  %s", i, e.name)
		if at+size > len(b) {
			return nil, errors.New("this object has an unknown layout")
		}
		if c == nil {
			continue
		}
		for _, q := range c.Props {
			t, ok := valueTypes[q.Type]
			o := int(q.Offset)
			if !ok || o < 8 || o+t.size > size {
				l.group(g, q.Name, "inner object")
				continue
			}
			k := l.value(g, q.Name, b, at+o, t.name, t.size)
			if r := int(int32(be.Uint32(b[at+o:]))); t.name == "entity" && r >= 0 && r < len(els) {
				l.p[k].Note = els[r].name
			}
		}
	}
	return l.p, nil
}

// ---- Registries: trees of settings --------------------------------------------------

type regNode struct {
	name       string
	at         int // Of its eight words.
	value, typ uint32
	parent     int
}

type registry struct {
	names, values, lists int
	nodes                []regNode
}

func parseRegistry(b []byte) (r *registry, err error) {
	defer guard(&err)
	r = &registry{16 + int(be.Uint32(b[4:])), 16 + int(be.Uint32(b[8:])), 16 + int(be.Uint32(b[12:])), nil}
	n := int(be.Uint32(b[16:]))
	base := 20 + 4*n
	for i := 0; i < n; i++ {
		at := base + int(be.Uint32(b[20+4*i:]))
		w := func(k int) uint32 { return be.Uint32(b[at+32+int(be.Uint32(b[at+4*k:])):]) }
		node := regNode{at: at + 32, value: w(1), typ: w(2), parent: int(int32(w(4)))}
		if v := w(0); v != 0xffffffff {
			node.name = cstr(b, r.names+int(v))
		}
		if node.parent >= n {
			return nil, errors.New("this object has an unknown layout")
		}
		r.nodes = append(r.nodes, node)
	}
	return
}

var regTypes = map[uint32]string{1: "int", 2: "float", 4: "vec3", 8: "string", 9: "id"}

func registryProps(b []byte) (out []Prop, err error) {
	defer guard(&err)
	r, err := parseRegistry(b)
	if err != nil {
		return nil, err
	}
	l := &propList{}
	for i, n := range r.nodes {
		name := n.name
		if name == "" {
			name = "(root)"
		}
		if n.typ == 0 {
			l.group(n.parent, name, "")
			continue
		}
		t := regTypes[n.typ]
		if n.value == 0xffffffff || t == "" {
			l.group(n.parent, name, fmt.Sprintf("type %d", n.typ))
			continue
		}
		at := r.values + int(n.value)
		if t == "string" {
			l.p = append(l.p, Prop{Key: fmt.Sprintf("node%d:string", i), Name: name, Type: "string",
				Value: strings.ToValidUTF8(cstr(b, at), "?"), Parent: n.parent, node: i})
			continue
		}
		l.value(n.parent, name, b, at, t, 0)
		if t != "id" {
			l.p[i].Key = fmt.Sprintf("node%d:%s", i, t)
			l.p[i].node = i
		}
	}
	return l.p, nil
}

// setRegistry gives a setting a value of its own. Settings can share one, so
// the new value goes to the end of the values unless nothing else uses it.
func setRegistry(b []byte, i int, val []byte, align int) ([]byte, error) {
	r, err := parseRegistry(b)
	if err != nil || i < 0 || i >= len(r.nodes) {
		return nil, errors.New("this object has an unknown layout")
	}
	n := r.nodes[i]
	size := map[uint32]int{1: 4, 2: 4, 4: 12, 9: 4}[n.typ]
	at := r.values + int(n.value)
	if n.typ == 8 {
		size = len(cstr(b, at)) + 1
	}
	shared := false
	for k, o := range r.nodes {
		if k == i || o.value == 0xffffffff {
			continue
		}
		s := map[uint32]int{1: 4, 2: 4, 4: 12, 9: 4}[o.typ]
		if o.typ == 8 {
			s = len(cstr(b, r.values+int(o.value))) + 1
		}
		shared = shared || int(o.value) < int(n.value)+size && int(n.value) < int(o.value)+s
	}
	if !shared && len(val) <= size {
		out := append([]byte(nil), b...)
		copy(out[at:at+size], make([]byte, size))
		copy(out[at:], val)
		return out, nil
	}
	old := append([]byte(nil), b[r.values:r.lists]...)
	for len(old)%align != 0 {
		old = append(old, 0)
	}
	to := len(old)
	old = append(old, val...)
	for len(old)%16 != (r.lists-r.values)%16 {
		old = append(old, 0)
	}
	out := append(append([]byte(nil), b[:r.values]...), old...)
	out = append(out, b[r.lists:]...)
	be.PutUint32(out[12:], uint32(r.values-16+len(old)))
	be.PutUint32(out[n.at+4:], uint32(to))
	return out, nil
}

// ---- Materials ---------------------------------------------------------------------

func materialProps(b []byte, names []string) (out []Prop, err error) {
	defer guard(&err)
	l := &propList{}
	head := 0x1c + int(be.Uint32(b[0x18:]))
	d := head + 24
	w := func(at int) uint32 { return be.Uint32(b[at:]) }
	if n := int(w(d)); n > 0 {
		g := l.group(-1, "Textures", "")
		for i := 0; i < n; i++ {
			at := d + 4 + 16*i
			name := ""
			if k := int(w(at)); k < len(names) {
				name = names[k]
			}
			l.p = append(l.p, Prop{Name: hashText(w(at + 12)), Type: "link", Value: name, Parent: g, node: -1})
		}
	}
	q := d + int(w(head+8))
	if n := int(w(q)); n > 0 {
		g := l.group(-1, "Parameters", "")
		vals := d + int(w(head+16))
		for i := 0; i < n; i++ {
			at := q + 4 + 16*i
			l.value(g, hashText(w(at+12)), b, vals+int(w(at)), "vec4", 0)
		}
	}
	return l.p, nil
}

// ---- Tables of text ------------------------------------------------------------------

type textLine struct {
	hash uint32
	text string
}

func parseStrings(b []byte) (out []textLine, err error) {
	defer guard(&err)
	if len(b) < 16 {
		return nil, nil
	}
	n := int(be.Uint32(b[12:]))
	base := 16 + 4*n
	for i := 0; i < n; i++ {
		e := b[base+int(be.Uint32(b[16+4*i:])):]
		out = append(out, textLine{be.Uint32(e[12:]), cstr(e, 20)})
	}
	return
}

func buildStrings(old []byte, l []textLine) []byte {
	out := append([]byte(nil), old[:16]...)
	base := 16 + 4*len(l)
	out = append(out, make([]byte, 4*len(l))...)
	for i, t := range l {
		for len(out)%4 != 0 {
			out = append(out, 0)
		}
		be.PutUint32(out[16+4*i:], uint32(len(out)-base))
		var h [20]byte
		be.PutUint32(h[4:], 4)
		be.PutUint32(h[8:], 8)
		be.PutUint32(h[12:], t.hash)
		be.PutUint32(h[16:], uint32(len(t.text)+1))
		out = append(append(append(out, h[:]...), t.text...), 0)
	}
	return out
}

func stringProps(b []byte) ([]Prop, error) {
	t, err := parseStrings(b)
	if err != nil {
		return nil, err
	}
	l := &propList{}
	for i, s := range t {
		l.p = append(l.p, Prop{Key: fmt.Sprintf("line%d:string", i), Name: hashText(s.hash), Type: "string",
			Value: strings.ToValidUTF8(s.text, "?"), Parent: -1, node: i})
	}
	return l.p, nil
}

// ---- Scripts -------------------------------------------------------------------------

func scriptText(b []byte) (text, path string, err error) {
	defer guard(&err)
	end := 16 + int(be.Uint32(b[12:]))
	return string(b[20 : 20+int(be.Uint32(b[16:]))]), cstr(b, end), nil
}

func setScript(b []byte, text string) (out []byte, err error) {
	defer guard(&err)
	tail := append([]byte(nil), b[16+int(be.Uint32(b[12:])):]...)
	out = append([]byte(nil), b[:20]...)
	be.PutUint32(out[16:], uint32(len(text)))
	out = append(out, text...)
	for len(out)%4 != 0 {
		out = append(out, 0)
	}
	be.PutUint32(out[12:], uint32(len(out)-16))
	return append(out, tail...), nil
}

// ---- Changes ---------------------------------------------------------------------------

func parseFloats(v any, n int) ([]byte, error) {
	var l []any
	if a, ok := v.([]any); ok {
		l = a
	} else {
		l = []any{v}
	}
	if len(l) != n {
		return nil, fmt.Errorf("this needs %d numbers", n)
	}
	b := make([]byte, 4*n)
	for i, x := range l {
		f, ok := x.(float64)
		if !ok || math.IsInf(f, 0) || math.IsNaN(f) || math.Abs(f) > math.MaxFloat32 {
			return nil, errors.New("this is not a number the game can use")
		}
		be.PutUint32(b[4*i:], math.Float32bits(float32(f)))
	}
	return b, nil
}

func encodeValue(t string, v any, max int) ([]byte, error) {
	switch t {
	case "int", "enum", "entity":
		f, ok := v.(float64)
		if !ok || f != math.Trunc(f) || f < math.MinInt32 || f > math.MaxUint32 {
			return nil, errors.New("this needs a whole number")
		}
		b := make([]byte, 4)
		be.PutUint32(b, uint32(int64(f)))
		return b, nil
	case "bool":
		on, ok := v.(bool)
		if !ok {
			return nil, errors.New("this needs yes or no")
		}
		if on {
			return []byte{0, 0, 0, 1}, nil
		}
		return make([]byte, 4), nil
	case "float":
		return parseFloats(v, 1)
	case "vec2":
		return parseFloats(v, 2)
	case "vec3":
		return parseFloats(v, 3)
	case "color", "vec4":
		return parseFloats(v, 4)
	case "matrix":
		return parseFloats(v, 16)
	case "id":
		s, ok := v.(string)
		if !ok {
			return nil, errors.New("this needs a name")
		}
		b := make([]byte, 4)
		if x, err := strconv.ParseUint(strings.TrimPrefix(strings.ToLower(s), "0x"), 16, 32); err == nil && strings.HasPrefix(strings.ToLower(s), "0x") {
			be.PutUint32(b, uint32(x))
		} else {
			learn(s)
			be.PutUint32(b, HashID(s))
		}
		return b, nil
	case "text", "string":
		s, ok := v.(string)
		if !ok || !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
			return nil, errors.New("this needs a text")
		}
		if t == "text" {
			if len(s) >= max {
				return nil, fmt.Errorf("this text can have at most %d bytes", max-1)
			}
			return append([]byte(s), make([]byte, max-len(s))...), nil
		}
		return append([]byte(s), 0), nil
	}
	return nil, errors.New("this value cannot be changed")
}

// setProp changes one value of an object. `props` are those of the content `b`.
func setProp(kind int, b []byte, props []Prop, key string, v any) ([]byte, error) {
	var p *Prop
	for i := range props {
		if props[i].Key == key && key != "" {
			p = &props[i]
			break
		}
	}
	if p == nil {
		return nil, errors.New("this object has no such value")
	}
	val, err := encodeValue(p.Type, v, p.Max)
	if err != nil {
		return nil, err
	}
	switch {
	case kind == kStrings:
		l, err := parseStrings(b)
		if err != nil {
			return nil, err
		}
		l[p.node].text = string(val[:len(val)-1])
		return buildStrings(b, l), nil
	case kind == kRegistry && p.node >= 0:
		align := 4
		if p.Type == "string" {
			align = 1
		}
		return setRegistry(b, p.node, val, align)
	}
	out := append([]byte(nil), b...)
	if p.at+len(val) > len(out) {
		return nil, errors.New("this object has an unknown layout")
	}
	copy(out[p.at:], val)
	return out, nil
}
