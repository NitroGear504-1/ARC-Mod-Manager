// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

var be = binary.BigEndian
var le = binary.LittleEndian

const (
	fileAlign = 0x8000
	zAlign    = 0x10000
)

func alignUp(v, a int64) int64 { return (v + a - 1) / a * a }

// Section is one block of a package. A block of objects is followed by a table.
type Section struct {
	Words [7]uint32
}

func (s Section) Off() int64  { return int64(s.Words[1]) }
func (s Section) Size() int64 { return int64(s.Words[2]) }
func (s Section) Kind() int   { return int(s.Words[3] >> 16) }
func (s Section) Zip() int64  { return int64(s.Words[5]) }
func (s Section) Stored() int64 {
	if s.Zip() != 0 {
		return s.Zip()
	}
	return s.Size()
}

// Object is one resource of a package.
type Object struct {
	Index  int
	ID     uint32
	Name   string
	Type   uint32 // Kind of resource in the high half, alignment in the low one.
	Off    int64
	Size   int64
	Full   uint32
	End    uint32
	Sec    int
	Slot   int // Place in the table of its section.
	Parent int
}

func (o *Object) Kind() int { return int(o.Type >> 16) }

type Package struct {
	Path     string
	Name     string
	FileSize int64
	stamp    PatchedFile // Of the file when it was opened.
	Header   []byte
	Sections []Section
	Objects  []*Object
	Names    map[uint32]string
	Imports  []string
	ByName   map[string]*Object
	ByID     map[uint32]*Object
	imported map[uint32]string // Ids that no object of this package has.

	mu     sync.Mutex
	bodies map[int][]byte
	links  map[int][]uint32
	kids   map[int][]*Object
}

func readAt(f io.ReaderAt, off, n int64) ([]byte, error) {
	if n < 0 || n > 1<<30 {
		return nil, errors.New("the package is damaged")
	}
	b := make([]byte, n)
	m, err := f.ReadAt(b, off)
	if int64(m) == n {
		return b, nil
	}
	if err == nil || err == io.EOF {
		err = errors.New("the file is cut short")
	}
	return nil, err
}

func cstr(b []byte, at int) string {
	if at < 0 || at >= len(b) {
		return ""
	}
	if i := bytes.IndexByte(b[at:], 0); i >= 0 {
		return string(b[at : at+i])
	}
	return string(b[at:])
}

func isObjectSection(s, next Section) bool {
	return next.Words[3] == 1 && s.Words[3] != 1 && s.Kind() != 0
}

func OpenPackage(path string) (p *Package, err error) {
	defer func() {
		if r := recover(); r != nil {
			p, err = nil, errors.New("not an Iron Man package")
		}
	}()
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	p = &Package{Path: path, Name: filepath.Base(path), FileSize: st.Size(), stamp: PatchedFile{st.Size(), st.ModTime().UnixMilli()}, Names: map[uint32]string{},
		ByName: map[string]*Object{}, ByID: map[uint32]*Object{}, bodies: map[int][]byte{}, links: map[int][]uint32{}}
	if p.Header, err = readAt(f, 0, fileAlign); err != nil {
		return nil, errors.New("not an Iron Man package")
	}
	if be.Uint32(p.Header) != 0x02000100 {
		return nil, errors.New("not an Iron Man package")
	}
	n := int(be.Uint32(p.Header[0x1c:]))
	if n < 2 || n > 64 {
		return nil, errors.New("not an Iron Man package")
	}
	for i := 0; i < n; i++ {
		var s Section
		for k := range s.Words {
			s.Words[k] = be.Uint32(p.Header[0x20+28*i+4*k:])
		}
		if s.Off()+s.Stored() > st.Size() {
			return nil, errors.New("the package is cut short")
		}
		p.Sections = append(p.Sections, s)
	}
	nb, err := readAt(f, p.Sections[0].Off(), p.Sections[0].Size())
	if err != nil {
		return nil, err
	}
	nc := int(be.Uint32(nb))
	for i := 0; i < nc; i++ {
		p.Names[be.Uint32(nb[4+8*i:])] = cstr(nb, int(be.Uint32(nb[8+8*i:])))
	}
	if ib, err := readAt(f, p.Sections[1].Off(), p.Sections[1].Size()); err == nil && len(ib) >= 8 {
		ic := int(be.Uint32(ib[4:]))
		for i := 0; i < ic && 12+4*i <= len(ib); i++ {
			p.Imports = append(p.Imports, cstr(ib, int(be.Uint32(ib[8+4*i:]))))
		}
	}
	p.imported = map[uint32]string{}
	for id, k := uint32(0), 0; k < len(p.Imports) && id < be.Uint32(p.Header[0x18:]); id++ {
		if _, ok := p.Names[id]; !ok {
			p.imported[id] = p.Imports[k]
			k++
		}
	}
	for i := 0; i+1 < n; i++ {
		if !isObjectSection(p.Sections[i], p.Sections[i+1]) {
			continue
		}
		t, err := readAt(f, p.Sections[i+1].Off(), p.Sections[i+1].Size()+4)
		if err != nil {
			return nil, err
		}
		first, cnt := be.Uint32(t[4:]), int(be.Uint32(t[8:]))
		for k := 0; k < cnt; k++ {
			// The last word of the table is cut off and always 0.
			w := func(j int) uint32 {
				at := 16 + 20*k + 4*j
				if at+4 > len(t) {
					return 0
				}
				return be.Uint32(t[at:])
			}
			o := &Object{Index: len(p.Objects), ID: first + uint32(k), Off: int64(w(0)), Size: int64(w(1)), Type: w(2),
				Full: w(3), End: w(4), Sec: i, Slot: k, Parent: -1}
			o.Name = p.Names[o.ID]
			if o.Off+o.Size > p.Sections[i].Size() {
				return nil, fmt.Errorf("object %s is outside of its section", o.Name)
			}
			p.Objects = append(p.Objects, o)
			p.ByID[o.ID] = o
			if o.Name != "" {
				p.ByName[o.Name] = o
			}
		}
	}
	p.findParents()
	return p, nil
}

// The parts of textures and models hang below them in the list.
func (p *Package) findParents() {
	set := func(o *Object, name string) bool {
		if q := p.ByName[name]; q != nil && q != o && (q.Kind() == kTexture || q.Kind() == kModel) {
			o.Parent = q.Index
			return true
		}
		return false
	}
	for _, o := range p.Objects {
		switch o.Kind() {
		case kSurface, kSurfaceLow, kSurfaceHigh:
			if i := strings.LastIndex(o.Name, "_StreamingSurfaces"); i > 0 {
				set(o, o.Name[:i])
			}
		case kVBData, kIBData, kVB, kIB, kMesh:
			i := strings.LastIndexByte(o.Name, '_')
			if o.Kind() == kVBData || o.Kind() == kIBData {
				i = strings.LastIndexByte(o.Name[:max(i, 0)], '_')
			}
			if i <= 0 {
				break
			}
			base := o.Name[:i]
			for k := 0; k < 3 && base != "" && base[len(base)-1] >= '0' && base[len(base)-1] <= '9'; k++ {
				base = base[:len(base)-1]
				if set(o, base) {
					break
				}
			}
		case kMaterial:
			if i := strings.IndexByte(o.Name, '['); i > 0 {
				set(o, o.Name[:i])
			}
		case kSkeleton:
			set(o, strings.TrimSuffix(o.Name, "_skeleton"))
		}
	}
}

// Body returns the inflated content of a compressed section.
func (p *Package) body(sec int) ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if b := p.bodies[sec]; b != nil {
		return b, nil
	}
	s := p.Sections[sec]
	f, err := os.Open(p.Path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	z, err := zlib.NewReader(io.NewSectionReader(f, s.Off(), s.Zip()))
	if err != nil {
		return nil, err
	}
	b := make([]byte, s.Size())
	if _, err := io.ReadFull(z, b); err != nil {
		return nil, err
	}
	p.bodies[sec] = b
	return b, nil
}

func (p *Package) forget() {
	p.mu.Lock()
	p.bodies = map[int][]byte{}
	p.mu.Unlock()
}

func (p *Package) sectionBytes(sec int, off, n int64) ([]byte, error) {
	s := p.Sections[sec]
	if off < 0 || n < 0 || off+n > s.Size() {
		return nil, errors.New("the package is damaged")
	}
	if s.Zip() != 0 {
		b, err := p.body(sec)
		if err != nil {
			return nil, err
		}
		return append([]byte(nil), b[off:off+n]...), nil
	}
	f, err := os.Open(p.Path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readAt(f, s.Off()+off, n)
}

// Read returns the content of an object as it is in the package.
func (p *Package) Read(o *Object) ([]byte, error) { return p.sectionBytes(o.Sec, o.Off, o.Size) }

func (p *Package) prev(o *Object) *Object {
	if o.Slot == 0 {
		return nil
	}
	return p.Objects[o.Index-1]
}

// Links returns the ids an object refers to. They stand in front of it.
func (p *Package) Links(o *Object) []uint32 {
	if o.Type&0xffff != 0x10 {
		return nil
	}
	p.mu.Lock()
	l, ok := p.links[o.Index]
	p.mu.Unlock()
	if ok {
		return l
	}
	at := int64(0)
	if q := p.prev(o); q != nil {
		at = alignUp(q.Off+q.Size, 4)
	}
	if b, err := p.sectionBytes(o.Sec, at, o.Off-at); err == nil && len(b) >= 4 {
		n := int(be.Uint32(b))
		for i := 0; i < n && 8+4*i <= len(b); i++ {
			l = append(l, be.Uint32(b[4+4*i:]))
		}
	}
	p.mu.Lock()
	p.links[o.Index] = l
	p.mu.Unlock()
	return l
}

// NameOf names an id of this package, also when it is in another one.
func (p *Package) NameOf(id uint32) string {
	if n := p.Names[id]; n != "" {
		return n
	}
	return p.imported[id]
}

// Change is the new content of an object.
type Change struct {
	Data []byte
	Full uint32 // Size when it is not compressed, or 0 for that of Data.
}

type piece struct {
	from, size int64  // Of the old section.
	data       []byte // Or this.
}

// Build writes the package with some objects replaced. Everything else stays,
// and so does the size of the file as long as the new content has room.
func (p *Package) Build(out io.Writer, changes map[int]Change) error {
	src, err := os.Open(p.Path)
	if err != nil {
		return err
	}
	defer src.Close()

	type stored struct {
		sec    int
		pieces []piece
		size   int64 // In the file.
	}
	news := map[int]*stored{}
	secs := append([]Section(nil), p.Sections...)
	touched := map[int]bool{}
	for i := range changes {
		if i < 0 || i >= len(p.Objects) {
			return errors.New("the package has no such object")
		}
		touched[p.Objects[i].Sec] = true
	}
	for sec := range touched {
		table, err := readAt(src, secs[sec+1].Off(), secs[sec+1].Size())
		if err != nil {
			return err
		}
		put := func(slot, word int, v uint32) {
			if at := 16 + 20*slot + 4*word; at+4 <= len(table) {
				be.PutUint32(table[at:], v)
			}
		}
		var objs []*Object
		for _, o := range p.Objects {
			if o.Sec == sec {
				objs = append(objs, o)
			}
		}
		linked := objs[0].Type&0xffff == 0x10
		var pieces []piece
		pos := int64(0) // In the new section.
		keep := func(from, size int64) {
			if size <= 0 {
				return
			}
			pos += size
			if n := len(pieces); n > 0 && pieces[n-1].data == nil && pieces[n-1].from+pieces[n-1].size == from {
				pieces[n-1].size += size
				return
			}
			pieces = append(pieces, piece{from: from, size: size})
		}
		add := func(b []byte) {
			if len(b) > 0 {
				pieces = append(pieces, piece{data: b, size: int64(len(b))})
				pos += int64(len(b))
			}
		}
		pad := func(a int64) { add(make([]byte, alignUp(pos, a)-pos)) }
		keep(0, objs[0].Off)
		for k, o := range objs {
			at := pos
			size := o.Size
			if c, ok := changes[o.Index]; ok {
				add(c.Data)
				size = int64(len(c.Data))
				full := c.Full
				if full == 0 {
					full = uint32(size)
				}
				put(o.Slot, 1, uint32(size))
				put(o.Slot, 3, full)
			} else {
				keep(o.Off, o.Size)
			}
			put(o.Slot, 0, uint32(at))
			oldEnd := o.Off + o.Size
			next := secs[sec].Size()
			if k+1 < len(objs) {
				next = objs[k+1].Off
			}
			moved := at - o.Off + size - o.Size
			end := pos
			if o.End != 0 {
				if linked {
					end = alignUp(end, 4)
				}
				put(o.Slot, 4, uint32(end))
			}
			if moved == 0 {
				keep(oldEnd, next-oldEnd)
				continue
			}
			if k+1 == len(objs) {
				break
			}
			if linked {
				pad(4)
				start := alignUp(oldEnd, 4)
				head, err := p.sectionBytes(sec, start, 4)
				if err != nil {
					return err
				}
				n := 4 + 4*int64(be.Uint32(head))
				if start+n > next {
					return errors.New("the package has an unknown layout")
				}
				keep(start, n)
			}
			pad(max(int64(objs[k+1].Type&0xffff), 16))
		}
		if pos > 0xffffffff {
			return errors.New("the section is too large")
		}
		secs[sec].Words[2] = uint32(pos)
		news[sec+1] = &stored{sec + 1, []piece{{data: table, size: int64(len(table))}}, int64(len(table))}
		if secs[sec].Zip() != 0 {
			body, err := p.body(sec)
			if err != nil {
				return err
			}
			best := []byte(nil)
			for _, level := range []int{6, 9} {
				var z bytes.Buffer
				w, _ := zlib.NewWriterLevel(&z, level)
				for _, c := range pieces {
					if c.data != nil {
						w.Write(c.data)
					} else {
						w.Write(body[c.from : c.from+c.size])
					}
				}
				w.Close()
				best = z.Bytes()
				if int64(len(best)) <= p.room(sec) {
					break
				}
			}
			size := alignUp(int64(len(best)), zAlign)
			best = append(best, make([]byte, size-int64(len(best)))...)
			secs[sec].Words[5] = uint32(size)
			news[sec] = &stored{sec, []piece{{data: best, size: size}}, size}
		} else {
			news[sec] = &stored{sec, pieces, pos}
		}
	}

	// The place of the sections in the file.
	order := make([]int, len(secs))
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(a, b int) bool { return p.Sections[order[a]].Off() < p.Sections[order[b]].Off() })
	shift := int64(0)
	for _, i := range order {
		secs[i].Words[1] = uint32(p.Sections[i].Off() + shift)
		if n := news[i]; n != nil {
			if room := p.room(i); n.size > room {
				shift += alignUp(n.size-room, fileAlign)
			}
		}
	}
	if p.FileSize+shift > 0xffffffff {
		return errors.New("the package would be too large")
	}
	header := append([]byte(nil), p.Header...)
	for i, s := range secs {
		for k, w := range s.Words {
			be.PutUint32(header[0x20+28*i+4*k:], w)
		}
	}
	if _, err := out.Write(header); err != nil {
		return err
	}
	at := int64(len(header))
	zero := func(to int64) error {
		if to < at {
			return errors.New("the package has an unknown layout")
		}
		_, err := io.CopyN(out, zeros{}, to-at)
		at = to
		return err
	}
	for _, i := range order {
		if err := zero(int64(secs[i].Words[1])); err != nil {
			return err
		}
		old := p.Sections[i]
		n := news[i]
		if n == nil {
			size := p.room(i)
			if _, err := io.Copy(out, io.NewSectionReader(src, old.Off(), size)); err != nil {
				return err
			}
			at += size
			continue
		}
		for _, c := range n.pieces {
			if c.data != nil {
				_, err = out.Write(c.data)
			} else {
				_, err = io.CopyN(out, io.NewSectionReader(src, old.Off()+c.from, c.size), c.size)
			}
			if err != nil {
				return err
			}
			at += c.size
		}
	}
	return zero(p.FileSize + shift)
}

// room is how much a section can take in the file before the next one.
func (p *Package) room(sec int) int64 {
	off, next := p.Sections[sec].Off(), p.FileSize
	for _, s := range p.Sections {
		if s.Off() > off && s.Off() < next {
			next = s.Off()
		}
	}
	return next - off
}

type zeros struct{}

func (zeros) Read(b []byte) (int, error) {
	for i := range b {
		b[i] = 0
	}
	return len(b), nil
}
