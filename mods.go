// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const modExt = ".arcmod"
const gameTitle = "Iron Man (Xbox 360)"

func sum(b []byte) string { h := sha1.Sum(b); return hex.EncodeToString(h[:]) }

// writeFile never leaves half a file behind.
func writeFile(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(path, b)
}

// Edit is an object that was changed here and waits to go into a patch.
type Edit struct {
	File    string `json:"file"` // Package or sound bank.
	Index   int    `json:"index"`
	Name    string `json:"name"`
	Type    uint32 `json:"type"`
	Full    uint32 `json:"full,omitempty"`
	Samples int    `json:"samples,omitempty"`
	Orig    string `json:"orig"`
	Size    int    `json:"size"`
	Old     int64  `json:"old"`
}

// ModObject is one object in a patch.
type ModObject struct {
	Index   int    `json:"index"`
	Name    string `json:"name"`
	Type    uint32 `json:"type"`
	Full    uint32 `json:"full,omitempty"`
	Samples int    `json:"samples,omitempty"`
	Orig    string `json:"orig"`
	Diff    bool   `json:"diff,omitempty"` // Only the bytes that differ.
	Data    string `json:"data"`
}

type ModFile struct {
	File    string      `json:"file"`
	Objects []ModObject `json:"objects"`
}

type Mod struct {
	Format      int       `json:"format"`
	Game        string    `json:"game"`
	Name        string    `json:"name"`
	Version     string    `json:"version"`
	Author      string    `json:"author"`
	Description string    `json:"description"`
	Created     string    `json:"created"`
	Files       []ModFile `json:"files"`
}

// makeDiff lists the places where two contents of the same size differ.
func makeDiff(a, b []byte) []byte {
	var out []byte
	put := func(v int) {
		var x [4]byte
		be.PutUint32(x[:], uint32(v))
		out = append(out, x[:]...)
	}
	for i := 0; i < len(a); {
		if a[i] == b[i] {
			i++
			continue
		}
		// Whole words, so that patches of neighbours do not mix half values.
		start, end := i&^3, i+1
		for k := i; k < len(a) && k < end+8; k++ {
			if a[k] != b[k] {
				end = k + 1
			}
		}
		end = min((end+3)&^3, len(a))
		put(start)
		put(end - start)
		out = append(out, b[start:end]...)
		i = end
	}
	return out
}

func applyDiff(b, d []byte) ([]byte, [][2]int, error) {
	out := append([]byte(nil), b...)
	var where [][2]int
	for len(d) > 0 {
		if len(d) < 8 {
			return nil, nil, errors.New("the patch is damaged")
		}
		at, n := int(be.Uint32(d)), int(be.Uint32(d[4:]))
		d = d[8:]
		if n > len(d) || at < 0 || at+n > len(out) {
			return nil, nil, errors.New("the patch is damaged")
		}
		copy(out[at:], d[:n])
		where = append(where, [2]int{at, at + n})
		d = d[n:]
	}
	return out, where, nil
}

var badChars = regexp.MustCompile(`[^\p{L}\p{N} ._()-]+`)

func safeName(s string) string {
	s = strings.Trim(badChars.ReplaceAllString(s, "_"), " .")
	if len(s) > 120 {
		s = s[:120]
	}
	if s == "" {
		s = "unnamed"
	}
	return s
}

// gameFile accepts plain names only, as a patch can come from anywhere.
func gameFile(name string) error {
	l := strings.ToLower(name)
	if name != filepath.Base(name) || strings.ContainsAny(name, `/\:*?"<>|`) || !(strings.HasSuffix(l, ".pkg") || strings.HasSuffix(l, ".fsb")) {
		return fmt.Errorf("the patch wants to change %q, which is not a package of the game", name)
	}
	return nil
}

func readZip(z *zip.Reader, name string, limit int64) ([]byte, error) {
	for _, f := range z.File {
		if f.Name == name {
			r, err := f.Open()
			if err != nil {
				return nil, err
			}
			defer r.Close()
			b, err := io.ReadAll(io.LimitReader(r, limit+1))
			if err == nil && int64(len(b)) > limit {
				err = errors.New("the patch is too large")
			}
			return b, err
		}
	}
	return nil, errors.New("the patch is damaged: " + name + " is missing")
}

func parseMod(z *zip.Reader) (*Mod, error) {
	b, err := readZip(z, "mod.json", 64<<20)
	if err != nil {
		return nil, errors.New("this is not an Arc patch")
	}
	m := &Mod{}
	if err := json.Unmarshal(b, m); err != nil || m.Format < 1 || m.Name == "" {
		return nil, errors.New("this is not an Arc patch")
	}
	if m.Format > 1 {
		return nil, errors.New("this patch needs a newer version of Arc Mod Manager")
	}
	for _, f := range m.Files {
		if err := gameFile(f.File); err != nil {
			return nil, err
		}
	}
	return m, nil
}

func readMod(path string) (*Mod, error) {
	z, err := zip.OpenReader(path)
	if err != nil {
		return nil, errors.New("this is not an Arc patch")
	}
	defer z.Close()
	return parseMod(&z.Reader)
}

// Installed is what the program did to a game folder.
type Installed struct {
	Mods  []InstalledMod         `json:"mods"` // Later ones win.
	Files map[string]PatchedFile `json:"files"`
}

type InstalledMod struct {
	File    string `json:"file"`
	Enabled bool   `json:"enabled"`
}

type PatchedFile struct {
	Size int64 `json:"size"`
	Time int64 `json:"time"`
}

// Report is the result of an installation.
type Report struct {
	Lines []string `json:"lines"`
	Warn  []string `json:"warn"`
}

func (r *Report) say(f string, a ...any)  { r.Lines = append(r.Lines, fmt.Sprintf(f, a...)) }
func (r *Report) warn(f string, a ...any) { r.Warn = append(r.Warn, fmt.Sprintf(f, a...)) }

func fileState(path string) (PatchedFile, error) {
	st, err := os.Stat(path)
	if err != nil {
		return PatchedFile{}, err
	}
	return PatchedFile{st.Size(), st.ModTime().UnixMilli()}, nil
}

func (a *App) statePath() string    { return filepath.Join(a.originals(), "installed.json") }
func (a *App) modsDir() string      { return filepath.Join(a.cfg.Working, "Mods") }
func (a *App) patchesDir() string   { return filepath.Join(a.cfg.Working, "Patches") }
func (a *App) extractedDir() string { return filepath.Join(a.cfg.Working, "Extracted") }

// originals is where the untouched packages of the open game are kept.
func (a *App) originals() string {
	key := sum([]byte(strings.ToLower(filepath.Clean(a.game))))[:10]
	return filepath.Join(a.cfg.Working, "Originals", safeName(filepath.Base(a.game))+" "+key)
}

func (a *App) loadInstalled() *Installed {
	s := &Installed{}
	if b, err := os.ReadFile(a.statePath()); err == nil {
		json.Unmarshal(b, s)
	}
	if s.Files == nil {
		s.Files = map[string]PatchedFile{}
	}
	return s
}

// pristine is the path of a file of the game as it was before any patch.
func (a *App) pristine(name string) string {
	game := filepath.Join(a.game, name)
	if f, ok := a.installed.Files[name]; ok {
		back := filepath.Join(a.originals(), name)
		if now, err := fileState(game); err == nil && now == f {
			if _, err := os.Stat(back); err == nil {
				return back
			}
		}
	}
	return game
}

type merged struct {
	data    []byte
	orig    []byte
	full    uint32
	samples int
	by      string
	where   map[string][][2]int
}

// merge puts the objects of several mods together.
func (a *App) merge(r *Report, progress func(string)) (map[string]map[int]*merged, error) {
	out := map[string]map[int]*merged{}
	for _, im := range a.installed.Mods {
		if !im.Enabled {
			continue
		}
		path := filepath.Join(a.modsDir(), im.File)
		z, err := zip.OpenReader(path)
		if err != nil {
			r.warn("%s cannot be read and was left out", im.File)
			continue
		}
		m, err := parseMod(&z.Reader)
		if err != nil {
			z.Close()
			return nil, fmt.Errorf("%s: %w", im.File, err)
		}
		progress("Reading " + m.Name)
		for _, f := range m.Files {
			name := a.realName(f.File)
			if name == "" {
				r.warn("%s: the game has no %s", m.Name, f.File)
				continue
			}
			if out[name] == nil {
				out[name] = map[int]*merged{}
			}
			for _, o := range f.Objects {
				i, orig, err := a.findObject(name, o)
				if err != nil {
					r.warn("%s: %v", m.Name, err)
					continue
				}
				if o.Orig != sum(orig) {
					if o.Diff {
						r.warn("%s: %s in %s is not the version the patch was made for, so it was left out", m.Name, o.Name, name)
						continue
					}
					r.warn("%s: %s in %s is not the version the patch was made for. It was replaced anyway", m.Name, o.Name, name)
				}
				d, err := readZip(&z.Reader, o.Data, 1<<30)
				if err != nil {
					z.Close()
					return nil, err
				}
				g := out[name][i]
				if g == nil {
					g = &merged{data: orig, orig: orig, full: o.Full, samples: o.Samples, where: map[string][][2]int{}}
					out[name][i] = g
				}
				if o.Diff {
					if len(g.data) != len(orig) {
						r.warn("%s and %s both change %s in %s. Only the changes of %s were used", g.by, m.Name, o.Name, name, g.by)
						continue
					}
					n, where, err := applyDiff(g.data, d)
					if err != nil {
						z.Close()
						return nil, fmt.Errorf("%s: %w", m.Name, err)
					}
					for other, w := range g.where {
						if overlap(w, where) {
							r.warn("%s and %s change the same values of %s in %s. Those of %s were used", other, m.Name, o.Name, name, m.Name)
						}
					}
					g.data = n
					g.where[m.Name] = where
				} else {
					if g.by != "" {
						r.warn("%s and %s both replace %s in %s. The one of %s was used", g.by, m.Name, o.Name, name, m.Name)
					}
					g.data = d
					g.where = map[string][][2]int{}
				}
				g.full, g.samples, g.by = o.Full, o.Samples, m.Name
			}
		}
		z.Close()
	}
	return out, nil
}

func overlap(a, b [][2]int) bool {
	for _, x := range a {
		for _, y := range b {
			if x[0] < y[1] && y[0] < x[1] {
				return true
			}
		}
	}
	return false
}

// realName finds a file of the game without regard to upper and lower case.
func (a *App) realName(name string) string {
	for _, p := range a.packages {
		if strings.EqualFold(p.Name, name) {
			return p.Name
		}
	}
	for _, n := range a.bankNames {
		if strings.EqualFold(n, name) {
			return n
		}
	}
	return ""
}

// findObject finds the object a patch means, by its name and kind.
func (a *App) findObject(file string, o ModObject) (int, []byte, error) {
	missing := fmt.Errorf("%s has no %s", file, o.Name)
	if strings.HasSuffix(strings.ToLower(file), ".fsb") {
		b, err := a.bank(file)
		if err != nil {
			return 0, nil, err
		}
		if o.Index < 0 || o.Index >= len(b.Sounds) || b.Sounds[o.Index].Name != o.Name {
			return 0, nil, missing
		}
		d, err := b.Read(b.Sounds[o.Index])
		return o.Index, d, err
	}
	p := a.pkg(file)
	if p == nil {
		return 0, nil, missing
	}
	q := p.ByName[o.Name]
	if o.Index >= 0 && o.Index < len(p.Objects) && p.Objects[o.Index].Name == o.Name {
		q = p.Objects[o.Index]
	}
	if q == nil || q.Type != o.Type {
		return 0, nil, missing
	}
	d, err := p.Read(q)
	return q.Index, d, err
}

func copyFile(from, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	tmp := to + ".tmp"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if e := out.Close(); err == nil {
		err = e
	}
	if err == nil {
		os.Chtimes(tmp, st.ModTime(), st.ModTime())
		err = os.Rename(tmp, to)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// refresh opens packages again that somebody else changed in the meantime.
func (a *App) refresh() error {
	for i, p := range a.packages {
		path := a.pristine(p.Name)
		if now, err := fileState(path); path == p.Path && err == nil && now == p.stamp {
			continue
		}
		q, err := OpenPackage(path)
		if err != nil {
			return fmt.Errorf("%s: %w", p.Name, err)
		}
		q.Name = p.Name
		a.packages[i] = q
	}
	a.banks = map[string]*Bank{}
	return nil
}

// Apply makes the game folder match the list of mods. Every package is built
// from the untouched one, so the order of installing and removing never matters.
func (a *App) Apply(progress func(string)) (*Report, error) {
	r := &Report{}
	// The originals are read from where they are afterwards.
	defer func() {
		for _, p := range a.packages {
			p.mu.Lock()
			p.Path = a.pristine(p.Name)
			p.mu.Unlock()
		}
		a.banks = map[string]*Bank{}
	}()
	if err := a.refresh(); err != nil {
		return r, err
	}
	all, err := a.merge(r, progress)
	if err != nil {
		return r, err
	}
	names := map[string]bool{}
	for n, l := range all {
		if len(l) > 0 {
			names[n] = true
		}
	}
	for n := range a.installed.Files {
		names[n] = true
	}
	var order []string
	for n := range names {
		order = append(order, n)
	}
	sort.Strings(order)
	for _, name := range order {
		game := filepath.Join(a.game, name)
		back := filepath.Join(a.originals(), name)
		src := a.pristine(name)
		if len(all[name]) == 0 {
			if src == back {
				progress("Restoring " + name)
				if err := copyFile(back, game); err != nil {
					return r, fmt.Errorf("%s cannot be restored: %w", name, err)
				}
				r.say("%s is the original again", name)
			} else {
				r.warn("%s was changed by something else since the patches were installed, so it was left alone", name)
			}
			delete(a.installed.Files, name)
			writeJSON(a.statePath(), a.installed)
			os.Remove(back)
			continue
		}
		if src == game {
			if _, ok := a.installed.Files[name]; ok {
				r.warn("%s was changed by something else since the last installation. The current file counts as the original now", name)
			}
			progress("Keeping the original " + name)
			if err := copyFile(game, back); err != nil {
				return r, fmt.Errorf("%s cannot be backed up: %w", name, err)
			}
		}
		progress("Patching " + name)
		tmp := game + ".arcnew"
		grown, err := buildPatched(back, tmp, all[name])
		if err == nil {
			err = os.Rename(tmp, game)
		}
		if err != nil {
			os.Remove(tmp)
			return r, fmt.Errorf("%s cannot be patched: %w", name, err)
		}
		st, err := fileState(game)
		if err != nil {
			return r, err
		}
		a.installed.Files[name] = st
		if err := writeJSON(a.statePath(), a.installed); err != nil {
			return r, err
		}
		s := fmt.Sprintf("%s: %d object(s) patched", name, len(all[name]))
		if grown > 0 {
			s += fmt.Sprintf(", and the file is %d KB larger", grown/1024)
		}
		r.say("%s", s)
	}
	if len(order) == 0 {
		r.say("Nothing to change")
	}
	return r, nil
}

// buildPatched writes a patched file and reads it again to be sure.
func buildPatched(from, to string, objs map[int]*merged) (grown int64, err error) {
	out, err := os.Create(to)
	if err != nil {
		return 0, err
	}
	if strings.HasSuffix(strings.ToLower(from), ".fsb") {
		b, err := OpenBank(from)
		if err == nil {
			ch := map[int]SoundChange{}
			for i, m := range objs {
				ch[i] = SoundChange{m.data, m.samples}
			}
			err = b.Build(out, ch)
		}
		if e := out.Close(); err == nil {
			err = e
		}
		if err != nil {
			return 0, err
		}
		n, err := OpenBank(to)
		if err != nil {
			return 0, err
		}
		for i, m := range objs {
			d, err := n.Read(n.Sounds[i])
			if err != nil || !bytes.HasPrefix(d, m.data) {
				return 0, errors.New("the new file is not right")
			}
		}
		return n.size - b.size, nil
	}
	p, err := OpenPackage(from)
	if err == nil {
		ch := map[int]Change{}
		for i, m := range objs {
			ch[i] = Change{m.data, m.full}
		}
		err = p.Build(out, ch)
	}
	if e := out.Close(); err == nil {
		err = e
	}
	if err != nil {
		return 0, err
	}
	n, err := OpenPackage(to)
	if err != nil {
		return 0, err
	}
	if len(n.Objects) != len(p.Objects) {
		return 0, errors.New("the new file is not right")
	}
	for i, m := range objs {
		d, err := n.Read(n.Objects[i])
		if err != nil || !bytes.Equal(d, m.data) || n.Objects[i].Name != p.Objects[i].Name {
			return 0, errors.New("the new file is not right")
		}
	}
	return n.FileSize - p.FileSize, nil
}

// CreateMod packs edits into a patch.
func (a *App) CreateMod(m Mod, edits []*Edit) (string, error) {
	if len(edits) == 0 {
		return "", errors.New("there is nothing to put into a patch yet. Change an object first")
	}
	if strings.TrimSpace(m.Name) == "" {
		return "", errors.New("the patch needs a name")
	}
	m.Format, m.Game, m.Created = 1, gameTitle, time.Now().Format(time.RFC3339)
	files := map[string]*ModFile{}
	var order []string
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for i, e := range edits {
		d, err := os.ReadFile(a.editPath(e))
		if err != nil {
			return "", err
		}
		o := ModObject{Index: e.Index, Name: e.Name, Type: e.Type, Full: e.Full, Samples: e.Samples, Orig: e.Orig, Data: fmt.Sprintf("data/%04d.bin", i)}
		_, orig, err := a.findObject(e.File, o)
		if err != nil {
			return "", err
		}
		if len(orig) == len(d) {
			if x := makeDiff(orig, d); len(x) < len(d) {
				d, o.Diff = x, true
			}
		}
		w, err := z.Create(o.Data)
		if err != nil {
			return "", err
		}
		if _, err := w.Write(d); err != nil {
			return "", err
		}
		if files[e.File] == nil {
			files[e.File] = &ModFile{File: e.File}
			order = append(order, e.File)
		}
		files[e.File].Objects = append(files[e.File].Objects, o)
	}
	for _, n := range order {
		m.Files = append(m.Files, *files[n])
	}
	js, _ := json.MarshalIndent(m, "", "  ")
	w, err := z.Create("mod.json")
	if err != nil {
		return "", err
	}
	w.Write(js)
	if err := z.Close(); err != nil {
		return "", err
	}
	path := filepath.Join(a.patchesDir(), safeName(m.Name)+modExt)
	return path, writeFile(path, buf.Bytes())
}
