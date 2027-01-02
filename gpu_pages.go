// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"fmt"
	"os"
	"sort"
)

// Read a batch of direct-light textures with one package handle. Honor
// pending edits, compressed sections and the usual per-surface size limits.
type lightBatch struct {
	a *App
	p *Package
	f *os.File
}

func (r lightBatch) read(o *Object) ([]byte, error) {
	if o == nil || o.Sec < 0 || o.Sec >= len(r.p.Sections) {
		return nil, fmt.Errorf("invalid light object")
	}
	sec := r.p.Sections[o.Sec]
	if o.Size < 0 || o.Size > 2<<20 || o.Off < 0 || o.Off > sec.Size()-o.Size {
		return nil, fmt.Errorf("invalid light range")
	}
	if r.f == nil || sec.Zip() != 0 || r.a.edit(r.p.Name, o.Index) != nil {
		return r.a.read(r.p)(o)
	}
	return readAt(r.f, sec.Off()+o.Off, o.Size)
}

// Preserve each part's original instance order in b.tiles. Only I/O order
// follows the physical layout of the package.
func (r lightBatch) order(lights [][]*Object) []*Object {
	byOffset := make(map[*Object]int64)
	var list []*Object
	for _, group := range lights {
		for _, o := range group {
			if o == nil {
				continue
			}
			if _, ok := byOffset[o]; ok {
				continue
			}
			obj := r.p.surface(o, 0)
			if obj == nil {
				obj = o
			}
			if obj.Sec < 0 || obj.Sec >= len(r.p.Sections) {
				continue
			}
			byOffset[o] = r.p.Sections[obj.Sec].Off()+obj.Off
			list = append(list, o)
			if len(list) == lightSide*(lightSide-1) {
				break
			}
		}
		if len(list) == lightSide*(lightSide-1) {
			break
		}
	}
	sort.SliceStable(list, func(i, j int) bool { return byOffset[list[i]] < byOffset[list[j]] })
	return list
}
