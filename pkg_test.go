// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"bytes"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

var gameDir = func() string {
	if d := os.Getenv("IMGAME"); d != "" {
		return d
	}
	return "/mnt/user-data/uploads/Iron Man"
}()

func games(t *testing.T) []string {
	l, _ := filepath.Glob(filepath.Join(gameDir, "*.pkg"))
	if len(l) == 0 {
		t.Skip("no game files")
	}
	return l
}

func same(t *testing.T, a, b string) bool {
	x, _ := os.ReadFile(a)
	y, _ := os.ReadFile(b)
	return bytes.Equal(x, y)
}

// Replacing objects by themselves gives the same file, unless a section has to be compressed again.
func TestIdentity(t *testing.T) {
	for _, f := range games(t) {
		p, err := OpenPackage(f)
		if err != nil {
			t.Fatal(f, err)
		}
		ch := map[int]Change{}
		seen := map[int]bool{}
		for _, o := range p.Objects {
			if !seen[o.Sec] && p.Sections[o.Sec].Zip() == 0 {
				seen[o.Sec] = true
				b, err := p.Read(o)
				if err != nil {
					t.Fatal(err)
				}
				ch[o.Index] = Change{b, o.Full}
			}
		}
		out := filepath.Join(t.TempDir(), "x.pkg")
		w, _ := os.Create(out)
		if err := p.Build(w, ch); err != nil {
			t.Fatal(f, err)
		}
		w.Close()
		if !same(t, f, out) {
			t.Error("differs", f)
		}
	}
}

func check(t *testing.T, p *Package, ch map[int]Change) *Package {
	t.Helper()
	out := filepath.Join(t.TempDir(), p.Name)
	w, _ := os.Create(out)
	if err := p.Build(w, ch); err != nil {
		t.Fatal(p.Name, err)
	}
	w.Close()
	q, err := OpenPackage(out)
	if err != nil {
		t.Fatal(p.Name, err)
	}
	if len(q.Objects) != len(p.Objects) {
		t.Fatal("objects lost")
	}
	// Compare whole sections in memory, or this takes ages.
	get := func(p *Package) func(o *Object) []byte {
		m := map[int][]byte{}
		return func(o *Object) []byte {
			if m[o.Sec] == nil {
				b, err := p.sectionBytes(o.Sec, 0, p.Sections[o.Sec].Size())
				if err != nil {
					t.Fatal(err)
				}
				m[o.Sec] = b
			}
			return m[o.Sec][o.Off : o.Off+o.Size]
		}
	}
	a, b := get(p), get(q)
	for i, o := range p.Objects {
		n := q.Objects[i]
		want, full := a(o), o.Full
		if c, ok := ch[i]; ok {
			want, full = c.Data, c.Full
			if full == 0 {
				full = uint32(len(want))
			}
		}
		if n.Name != o.Name || n.Type != o.Type || n.Full != full || !bytes.Equal(b(n), want) {
			t.Fatal(p.Name, "object changed", o.Name)
		}
		if n.Off%max(int64(n.Type&0xffff), 1) != 0 {
			t.Fatal(p.Name, "not aligned", o.Name)
		}
		if i%7 == 0 || len(p.Objects) < 1000 {
			x, y := p.Links(o), q.Links(n)
			if len(x) != len(y) {
				t.Fatal("links", o.Name)
			}
			for k := range x {
				if x[k] != y[k] {
					t.Fatal("links", o.Name)
				}
			}
		}
	}
	return q
}

func TestResize(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for _, f := range games(t) {
		p, err := OpenPackage(f)
		if err != nil {
			t.Fatal(err)
		}
		ch := map[int]Change{}
		for k := 0; k < 12; k++ {
			o := p.Objects[r.Intn(len(p.Objects))]
			b, _ := p.Read(o)
			switch r.Intn(3) {
			case 0:
				b = b[:len(b)/2]
			case 1:
				b = append(b, bytes.Repeat([]byte{7}, r.Intn(300000))...)
			case 2:
				b = append(b, 1)
			}
			ch[o.Index] = Change{Data: b}
		}
		q := check(t, p, ch)
		t.Log(p.Name, p.FileSize, q.FileSize, len(p.Objects))
	}
}
