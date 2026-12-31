// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// What the interface can do with the open game.

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func kindName(k int) string {
	if n := kindNames[k]; n != "" {
		return n
	}
	return fmt.Sprintf("Type 0x%02X", k)
}

func (o *Object) KindName() string { return kindName(o.Kind()) }

// SetWorking changes where edits, patches and exports go.
func (a *App) SetWorking(p string) error {
	p = filepath.Clean(strings.Trim(strings.TrimSpace(p), `"`))
	if !filepath.IsAbs(p) {
		return errors.New("this is not a full path of a folder")
	}
	if err := os.MkdirAll(p, 0o755); err != nil {
		return errors.New("this folder cannot be created")
	}
	test := filepath.Join(p, ".arc")
	if err := os.WriteFile(test, nil, 0o644); err != nil {
		return errors.New("this folder cannot be written to")
	}
	os.Remove(test)
	a.cfg.Working = p
	return a.save()
}

// recents lists the games opened before, pinned ones first.
func (a *App) recents() []Recent {
	l := append([]Recent(nil), a.cfg.Recent...)
	sort.SliceStable(l, func(i, k int) bool {
		if l[i].Pinned != l[k].Pinned {
			return l[i].Pinned
		}
		return l[i].Time > l[k].Time
	})
	return l
}

func matches(o *Object, name, typ string, exact bool) bool {
	if name != "" && !strings.Contains(strings.ToLower(o.Name), name) {
		return false
	}
	if typ == "" {
		return true
	}
	k := strings.ToLower(o.KindName())
	if exact {
		return k == typ
	}
	return strings.Contains(k, typ)
}

// kidsOf finds the parts of an object. The list is made once.
func (p *Package) kidsOf(o *Object) []*Object {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.kids == nil {
		p.kids = map[int][]*Object{}
		for _, q := range p.Objects {
			if q.Parent >= 0 {
				p.kids[q.Parent] = append(p.kids[q.Parent], q)
			}
		}
	}
	return p.kids[o.Index]
}

func (p *Package) withParts(o *Object) []*Object {
	return append([]*Object{o}, p.kidsOf(o)...)
}

// edited tells whether an object or one of its parts was changed.
func (a *App) edited(p *Package, o *Object) bool {
	if len(a.edits) == 0 {
		return false
	}
	if a.edit(p.Name, o.Index) != nil {
		return true
	}
	for _, x := range p.kidsOf(o) {
		if a.edit(p.Name, x.Index) != nil {
			return true
		}
	}
	return false
}

func (a *App) editsIn(file string) int {
	n := 0
	for _, e := range a.edits {
		if e.File == file {
			n++
		}
	}
	return n
}

func (a *App) copies(p *Package, o *Object) int {
	n := 0
	for _, x := range a.packages {
		if c := x.ByName[o.Name]; x != p && c != nil && c.Type == o.Type {
			n++
		}
	}
	return n
}

func (a *App) ImportRaw(p *Package, o *Object, b []byte) error {
	full := uint32(len(b))
	if k := o.Kind(); k == kSurface || k == kSurfaceLow || k == kSurfaceHigh {
		if _, err := lzfUnpack(b, int(o.Full)); err != nil {
			return errors.New("this is not the raw data of this surface. To replace the picture, select the texture itself and import a PNG or DDS file")
		}
		full = o.Full
	}
	return a.change(p, map[int]Change{o.Index: {b, full}})
}

func (a *App) SetWord(p *Package, o *Object, at int, v uint32) error {
	b, err := a.read(p)(o)
	if err != nil {
		return err
	}
	if at < 0 || at+4 > len(b) {
		return errors.New("this is outside of the object")
	}
	b = append([]byte(nil), b...)
	be.PutUint32(b[at:], v)
	return a.change(p, map[int]Change{o.Index: {b, uint32(a.full(p, o))}})
}

func (a *App) Revert(p *Package, o *Object) error {
	for _, x := range p.withParts(o) {
		a.drop(p.Name, x.Index)
	}
	return a.saveEdits()
}

func (a *App) RevertAll() error {
	for len(a.edits) > 0 {
		a.drop(a.edits[0].File, a.edits[0].Index)
	}
	return a.saveEdits()
}

// Spread makes the same changes to the copies of an object in other packages.
// Levels have their own copies of what they share. One that differs is left alone.
func (a *App) Spread(p *Package, o *Object) (string, error) {
	done, other := 0, 0
	for _, x := range a.packages {
		c := x.ByName[o.Name]
		if x == p || c == nil || c.Type != o.Type {
			continue
		}
		ch := map[int]Change{}
		same := true
		for _, part := range p.withParts(o) {
			e := a.edit(p.Name, part.Index)
			if e == nil {
				continue
			}
			t := x.ByName[part.Name]
			if t == nil || t.Type != part.Type {
				same = false
				break
			}
			orig, err := x.Read(t)
			if err != nil {
				return "", err
			}
			if sum(orig) != e.Orig {
				same = false
				break
			}
			d, err := os.ReadFile(a.editPath(e))
			if err != nil {
				return "", err
			}
			ch[t.Index] = Change{d, e.Full}
		}
		if !same || len(ch) == 0 {
			other++
			continue
		}
		if err := a.change(x, ch); err != nil {
			return "", err
		}
		done++
	}
	note := fmt.Sprintf("Changed in %d other package(s) too", done)
	if other > 0 {
		note += fmt.Sprintf(". %d have a different version and were left alone", other)
	}
	return note, nil
}

// ---- Properties ------------------------------------------------------------------------

func hasProps(k int) bool {
	return k == kClasses || k == kEntities || k == kRegistry || k == kStrings || k == kMaterial
}

func (a *App) propsOf(p *Package, o *Object, b []byte) ([]Prop, error) {
	switch o.Kind() {
	case kClasses:
		return classProps(b)
	case kEntities:
		return entityProps(b, a.classes)
	case kRegistry:
		return registryProps(b)
	case kStrings:
		return stringProps(b)
	case kMaterial:
		var names []string
		for _, id := range p.Links(o) {
			names = append(names, p.NameOf(id))
		}
		return materialProps(b, names)
	}
	return nil, nil
}

func (a *App) Props(p *Package, o *Object) ([]Prop, error) {
	b, err := a.read(p)(o)
	if err != nil {
		return nil, err
	}
	l, err := a.propsOf(p, o, b)
	if err != nil {
		return nil, err
	}
	for i := range l {
		if v, ok := l[i].Value.(string); ok && l[i].Type == "id" {
			h := HashID(v)
			if strings.HasPrefix(v, "0x") {
				x, _ := strconv.ParseUint(v[2:], 16, 32)
				h = uint32(x)
			}
			l[i].Note = a.texts[h]
		}
	}
	return l, nil
}

func (a *App) SetProp(p *Package, o *Object, key string, v any) ([]Prop, error) {
	b, err := a.read(p)(o)
	if err != nil {
		return nil, err
	}
	l, err := a.propsOf(p, o, b)
	if err != nil {
		return nil, err
	}
	n, err := setProp(o.Kind(), b, l, key, v)
	if err != nil {
		return nil, err
	}
	if err := a.change(p, map[int]Change{o.Index: {Data: n}}); err != nil {
		return nil, err
	}
	return a.Props(p, o)
}

func (a *App) Script(p *Package, o *Object) (text, path string, err error) {
	b, err := a.read(p)(o)
	if err != nil {
		return "", "", err
	}
	t, path, err := scriptText(b)
	return strings.ToValidUTF8(t, "?"), path, err
}

func (a *App) SetScript(p *Package, o *Object, text string) error {
	b, err := a.read(p)(o)
	if err != nil {
		return err
	}
	n, err := setScript(b, text)
	if err != nil {
		return err
	}
	return a.change(p, map[int]Change{o.Index: {Data: n}})
}

// ---- Textures ------------------------------------------------------------------------------

func (a *App) TexInfo(p *Package, o *Object) (*TexInfo, error) {
	if o.Kind() != kTexture {
		return nil, errors.New("this is not a texture")
	}
	b, err := a.read(p)(o)
	if err != nil {
		return nil, err
	}
	t, err := parseTexture(b)
	if err != nil {
		return nil, err
	}
	n := strings.ToLower(o.Name)
	t.Normal = t.Surfaces[0].Format == 6 || strings.HasSuffix(n, "normal") || strings.HasSuffix(n, "_n")
	return t, nil
}

// Picture gives a level of a texture. With a surface of -1 it is the largest.
func (a *App) Picture(p *Package, o *Object, surf, mip int) (*image.NRGBA, error) {
	t, err := a.TexInfo(p, o)
	if err != nil {
		return nil, err
	}
	if surf < 0 {
		surf = len(t.Surfaces) - 1
		if p.surface(o, surf) == nil {
			surf = 0
		}
	}
	d := p.surface(o, surf)
	if d == nil || surf >= len(t.Surfaces) {
		return nil, errors.New("the picture of this texture is in another package")
	}
	b, err := a.read(p)(d)
	if err != nil {
		return nil, err
	}
	im, _, err := t.Surfaces[surf].decode(b, a.full(p, d), mip)
	return im, err
}

func (a *App) dds(p *Package, o *Object) ([]byte, error) {
	t, err := a.TexInfo(p, o)
	if err != nil {
		return nil, err
	}
	for i := len(t.Surfaces) - 1; i >= 0; i-- {
		if d := p.surface(o, i); d != nil {
			b, err := a.read(p)(d)
			if err != nil {
				return nil, err
			}
			return writeDDS(t.Surfaces[i], b, a.full(p, d))
		}
	}
	return nil, errors.New("the picture of this texture is in another package")
}

// ImportTexture replaces all sizes of a texture. With own, it gets the size of the picture.
func (a *App) ImportTexture(p *Package, o *Object, src *texSource, own bool) (note string, err error) {
	t, err := a.TexInfo(p, o)
	if err != nil {
		return "", err
	}
	src.normal = t.Normal
	W, H := src.im.Rect.Dx(), src.im.Rect.Dy()
	note = "Texture replaced"
	ch := map[int]Change{}
	last := t.Surfaces[len(t.Surfaces)-1]
	if W != last.W || H != last.H {
		if own {
			if len(t.Surfaces) != 1 {
				return "", errors.New("this texture is streamed in two sizes, so it has to keep its size")
			}
			if W&(W-1) != 0 || H&(H-1) != 0 || W < 4 || H < 4 || W > 2048 || H > 2048 {
				return "", errors.New("a new size has to be a power of two from 4 to 2048")
			}
			x := &t.Surfaces[0]
			x.W, x.H = W, H
			if x.Mips > 1 {
				x.Mips = log2ceil(max(W, H)) + 1
			}
			b, err := a.read(p)(o)
			if err != nil {
				return "", err
			}
			b = append([]byte(nil), b...)
			be.PutUint32(b[12:], uint32(W))
			be.PutUint32(b[16:], uint32(H))
			be.PutUint32(b[20:], uint32(x.Mips))
			ch[o.Index] = Change{Data: b}
		} else {
			note = fmt.Sprintf("The picture was resized from %d x %d to %d x %d", W, H, last.W, last.H)
		}
	}
	for i, x := range t.Surfaces {
		d := p.surface(o, i)
		if d == nil {
			if len(t.Surfaces) == 1 {
				return "", errors.New("the picture of this texture is in another package")
			}
			continue
		}
		b, full := x.encode(src)
		ch[d.Index] = Change{b, full}
	}
	return note, a.change(p, ch)
}

// ---- Models ----------------------------------------------------------------------------------

func (a *App) Model(p *Package, o *Object) (*Model, error) {
	if o.Kind() != kModel && o.Kind() != kMesh {
		return nil, errors.New("this is not a model")
	}
	return p.LoadModel(o, a.read(p))
}

func (a *App) ImportModel(p *Package, o *Object, b []byte) (string, error) {
	ch, n, err := p.ImportOBJ(o, b, a.read(p))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%d mesh(es) replaced", n), a.change(p, ch)
}

// ---- Sounds -------------------------------------------------------------------------------------

// SoundData gives a sound with the change made here, if there is one.
func (a *App) SoundData(bank string, i int) (*Sound, []byte, error) {
	b, err := a.bank(bank)
	if err != nil {
		return nil, nil, err
	}
	if i < 0 || i >= len(b.Sounds) {
		return nil, nil, errors.New("the bank has no such sound")
	}
	x := b.Sounds[i]
	if e := a.edit(bank, i); e != nil {
		d, err := os.ReadFile(a.editPath(e))
		c := *x
		c.Samples, c.Size = e.Samples, int64(e.Size)
		return &c, d, err
	}
	d, err := b.Read(x)
	return x, d, err
}

func (a *App) ImportSound(bank string, i int, file []byte) error {
	b, err := a.bank(bank)
	if err != nil {
		return err
	}
	if i < 0 || i >= len(b.Sounds) {
		return errors.New("the bank has no such sound")
	}
	x := b.Sounds[i]
	c, err := x.replaceMP3(file)
	if err != nil {
		return err
	}
	orig, err := b.Read(x)
	if err != nil {
		return err
	}
	e := &Edit{File: bank, Index: i, Name: x.Name, Samples: c.Samples, Orig: sum(orig), Size: len(c.Data), Old: x.Size}
	if err := writeFile(a.editPath(e), c.Data); err != nil {
		return err
	}
	a.drop2(bank, i)
	a.edits = append(a.edits, e)
	return a.saveEdits()
}

func (a *App) RevertSound(bank string, i int) error {
	a.drop(bank, i)
	return a.saveEdits()
}

// ExportSound writes a WAV file with all channels, and for stereo MP3 the file itself.
func (a *App) ExportSound(bank string, i int) (string, error) {
	x, d, err := a.SoundData(bank, i)
	if err != nil {
		return "", err
	}
	ext := ".wav"
	if x.Codec == "MP3" && x.Channels <= 2 {
		ext = ".mp3"
	} else {
		ch, err := x.decode(d)
		if err != nil {
			return "", err
		}
		d = wavBytes(ch, x.Rate)
	}
	path := filepath.Join(a.extractedDir(), safeName(strings.TrimSuffix(bank, filepath.Ext(bank))), safeName(x.Name)+ext)
	return path, writeFile(path, d)
}

// ---- Export ---------------------------------------------------------------------------------------

// exportFormats of a kind of object, as extension and description.
func exportFormats(k int) [][2]string {
	var l [][2]string
	switch k {
	case kTexture:
		l = [][2]string{{"png", "PNG picture"}, {"dds", "DDS with all sizes"}}
	case kModel, kMesh:
		l = [][2]string{{"glb", "GLB for Blender"}, {"obj", "OBJ"}}
	case kScript:
		l = [][2]string{{"lua", "Lua file"}}
	}
	return append(l, [2]string{"bin", "Raw data"})
}

func (a *App) Export(p *Package, o *Object, format string) (string, error) {
	var b []byte
	var err error
	switch format {
	case "png":
		var im *image.NRGBA
		if im, err = a.Picture(p, o, -1, 0); err == nil {
			b = pngBytes(im)
		}
	case "dds":
		b, err = a.dds(p, o)
	case "obj", "glb":
		var m *Model
		if m, err = a.Model(p, o); err != nil {
			return "", err
		}
		if format == "obj" {
			b = m.OBJ()
			break
		}
		tex := map[int][]byte{}
		for _, x := range m.Parts {
			if x.Texture >= 0 && tex[x.Texture] == nil {
				if t, err := a.Picture(p, p.Objects[x.Texture], -1, 0); err == nil {
					tex[x.Texture] = pngBytes(t)
				}
			}
		}
		b = m.GLB(tex)
	case "lua":
		var t string
		t, _, err = a.Script(p, o)
		b = []byte(t)
	default:
		format = "bin"
		b, err = a.read(p)(o)
	}
	if err != nil {
		return "", err
	}
	path := filepath.Join(a.extractedDir(), safeName(strings.TrimSuffix(p.Name, filepath.Ext(p.Name))), safeName(o.Name)+"."+format)
	return path, writeFile(path, b)
}

// Asset is an object together with its package.
type Asset struct {
	P *Package
	O *Object
}

func (a *App) ExportMany(l []Asset, format string, say func(string)) *Report {
	r := &Report{}
	n := 0
	for i, x := range l {
		say(fmt.Sprintf("%d of %d: %s", i+1, len(l), x.O.Name))
		if _, err := a.Export(x.P, x.O, format); err != nil {
			if len(r.Warn) < 50 {
				r.warn("%s: %v", x.O.Name, err)
			}
		} else {
			n++
		}
	}
	r.say("%d of %d files are in %s", n, len(l), a.extractedDir())
	return r
}

// ---- Patches ----------------------------------------------------------------------------------------

func editKind(e *Edit) string {
	if strings.HasSuffix(strings.ToLower(e.File), ".pkg") {
		return kindName(int(e.Type >> 16))
	}
	return "Sound"
}

func (a *App) KeepMod(name string, b []byte) error {
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return errors.New("this is not an Arc patch")
	}
	if _, err := parseMod(z); err != nil {
		return err
	}
	name = safeName(strings.TrimSuffix(filepath.Base(name), filepath.Ext(name))) + modExt
	if err := writeFile(filepath.Join(a.modsDir(), name), b); err != nil {
		return err
	}
	for i, m := range a.installed.Mods {
		if strings.EqualFold(m.File, name) {
			a.installed.Mods[i].Enabled = true
			return a.saveMods()
		}
	}
	a.installed.Mods = append(a.installed.Mods, InstalledMod{name, true})
	return a.saveMods()
}

func (a *App) saveMods() error { return writeJSON(a.statePath(), a.installed) }

func (a *App) RemoveMod(i int) error {
	m := a.installed.Mods[i]
	a.installed.Mods = append(a.installed.Mods[:i:i], a.installed.Mods[i+1:]...)
	os.Remove(filepath.Join(a.modsDir(), m.File))
	return a.saveMods()
}

func sizeText(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 10240:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	case n < 1<<20:
		return fmt.Sprintf("%d KB", int(math.Round(float64(n)/1024)))
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}
