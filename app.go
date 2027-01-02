// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

type Recent struct {
	Path   string `json:"path"`
	Time   int64  `json:"time"`
	Pinned bool   `json:"pinned"`
}

// Explicit fields preserve black (zero) and a disabled grid in config.json.
type savedViewport struct {
	Scale      int   `json:"renderScale,omitempty"`
	Metal      bool  `json:"metal,omitempty"`
	Orbit      bool  `json:"orbit,omitempty"`
	Light      int   `json:"light"`
	Background Color `json:"background"`
	Grid       bool  `json:"grid"`
}

func (p previewOptions) saved() savedViewport {
	return savedViewport{Light: p.light, Background: p.background, Grid: p.grid, Scale: p.scale, Metal: p.metal, Orbit: p.orbit}
}

type Config struct {
	Working string   `json:"working"`
	Theme   string   `json:"theme"`
	Suits   string   `json:"suits,omitempty"` // The folder of Iron Man Recomp.
	Recent  []Recent `json:"recent"`

	// Absence in older configurations selects the default OpenGL preview.
	SoftwarePreview bool `json:"softwarePreview,omitempty"`

	ShowBones bool               `json:"showBones"`
	Viewport  savedViewport      `json:"viewport"`
	Widths    map[string]float64 `json:"panelWidths,omitempty"`
}

type App struct {
	cfgPath   string
	cfg       Config
	game      string
	single    string // The package, when it is open without its game.
	packages  []*Package
	broken    map[string]string
	bankNames []string
	banks     map[string]*Bank
	edits     []*Edit
	installed *Installed
	classes   map[uint32]*Class
	texts     map[uint32]string
	font      *Font // For the text in films.
}

func NewApp(dir string) *App {
	a := &App{cfgPath: filepath.Join(dir, "config.json"), installed: &Installed{Files: map[string]PatchedFile{}}}
	// Apply defaults before decoding so older configs and partial settings work.
	defaults := defaultPreview().saved()
	a.cfg.Viewport = defaults
	if b, err := os.ReadFile(a.cfgPath); err == nil {
		json.Unmarshal(b, &a.cfg)
	}
	switch a.cfg.Viewport.Scale {
	case 50, 75, 200:
	default:
		a.cfg.Viewport.Scale = 0 // Native, including configs from older versions.
	}
	if a.cfg.Viewport.Light < 50 || a.cfg.Viewport.Light > 250 {
		a.cfg.Viewport.Light = defaults.Light
	}
	if a.cfg.Viewport.Background > 0xffffff {
		a.cfg.Viewport.Background = defaults.Background
	}
	for key, width := range a.cfg.Widths {
		if width <= 0 || width >= 1 {
			delete(a.cfg.Widths, key)
		}
	}
	if a.cfg.Working == "" {
		home, _ := os.UserHomeDir()
		a.cfg.Working = filepath.Join(home, "Documents", "Arc Mod Manager")
	}
	if a.cfg.Theme == "" {
		a.cfg.Theme = "black"
	}
	return a
}

func (a *App) save() error { return writeJSON(a.cfgPath, a.cfg) }

func (a *App) pkg(name string) *Package {
	for _, p := range a.packages {
		if p.Name == name {
			return p
		}
	}
	return nil
}

func (a *App) bank(name string) (*Bank, error) {
	if b := a.banks[name]; b != nil {
		return b, nil
	}
	if a.realName(name) != name {
		return nil, errors.New("the game has no " + name)
	}
	b, err := OpenBank(a.pristine(name))
	if err != nil {
		return nil, err
	}
	a.banks[name] = b
	return b, nil
}

// OpenGame reads the lists of all packages of a folder.
func (a *App) OpenGame(dir string) error {
	dir = filepath.Clean(strings.Trim(strings.TrimSpace(dir), `"`))
	list, err := os.ReadDir(dir)
	if err != nil {
		return errors.New("this folder cannot be opened")
	}
	var names, banks []string
	for _, e := range list {
		switch strings.ToLower(filepath.Ext(e.Name())) {
		case ".pkg":
			names = append(names, e.Name())
		case ".fsb":
			banks = append(banks, e.Name())
		}
	}
	if len(names) == 0 {
		return errors.New("this folder has no .pkg files. Choose the one with Default.xex and IronMan.pkg in it")
	}
	old := *a.view()
	a.game, a.single, a.bankNames, a.banks = dir, "", banks, map[string]*Bank{}
	a.packages, a.broken, a.classes, a.texts = nil, map[string]string{}, nil, nil
	a.installed = a.loadInstalled()
	pk, errs := make([]*Package, len(names)), make([]error, len(names))
	var wg sync.WaitGroup
	slots := make(chan bool, max(2, runtime.NumCPU()/2))
	for i, n := range names {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- true
			defer func() { <-slots }()
			pk[i], errs[i] = OpenPackage(a.pristine(n))
			if pk[i] != nil {
				pk[i].Name = n
				for _, s := range pk[i].Names {
					learn(s)
				}
			}
		}()
	}
	wg.Wait()
	for i, p := range pk {
		if p != nil {
			a.packages = append(a.packages, p)
		} else {
			a.broken[names[i]] = errs[i].Error()
		}
	}
	if len(a.packages) == 0 {
		a.restore(old)
		return errors.New("none of the .pkg files here belong to Iron Man for the Xbox 360")
	}
	sort.Slice(a.packages, func(i, k int) bool {
		return strings.ToLower(a.packages[i].Name) < strings.ToLower(a.packages[k].Name)
	})
	a.loadNames(a.packages)
	a.loadEdits()
	a.remember(dir)
	return nil
}

// remember puts a game or package on top of the recent ones.
func (a *App) remember(dir string) {
	keep := []Recent{{Path: dir, Time: time.Now().UnixMilli()}}
	for _, r := range a.cfg.Recent {
		if strings.EqualFold(r.Path, dir) {
			keep[0].Pinned = r.Pinned
		} else if len(keep) < 30 {
			keep = append(keep, r)
		}
	}
	a.cfg.Recent = keep
	a.save()
}

type opened struct {
	game     string
	single   string
	packages []*Package
	broken   map[string]string
	names    []string
	banks    map[string]*Bank
	inst     *Installed
	classes  map[uint32]*Class
	texts    map[uint32]string
}

func (a *App) view() *opened {
	return &opened{a.game, a.single, a.packages, a.broken, a.bankNames, a.banks, a.installed, a.classes, a.texts}
}

func (a *App) restore(o opened) {
	a.game, a.single, a.packages, a.broken, a.bankNames, a.banks, a.installed, a.classes, a.texts =
		o.game, o.single, o.packages, o.broken, o.names, o.banks, o.inst, o.classes, o.texts
}

var quoted = regexp.MustCompile(`["']([A-Za-z_][\w \-.]{1,63})["']`)

// loadNames collects the classes of entities, the English texts and names that
// only appear as hashes elsewhere.
func (a *App) loadNames(from []*Package) {
	a.classes, a.texts = map[uint32]*Class{}, map[uint32]string{}
	for _, p := range from {
		for _, o := range p.Objects {
			k := o.Kind()
			if k != kClasses && k != kScript && (k != kStrings || !strings.Contains(p.Name, "English")) && (k != kRegistry || p.Name != "CoreGameCode.pkg") {
				continue
			}
			b, err := p.Read(o)
			if err != nil {
				continue
			}
			switch k {
			case kClasses:
				c, err := parseClasses(b)
				if err != nil {
					continue
				}
				for i := range c {
					learn(c[i].Name)
					a.classes[c[i].Hash] = &c[i]
					for _, q := range c[i].Props {
						learn(q.Name)
					}
				}
			case kScript:
				if s, _, err := scriptText(b); err == nil {
					for _, m := range quoted.FindAllStringSubmatch(s, -1) {
						learn(m[1])
					}
				}
			case kStrings:
				l, _ := parseStrings(b)
				for _, t := range l {
					a.texts[t.hash] = t.text
				}
			case kRegistry:
				if r, err := parseRegistry(b); err == nil {
					for _, n := range r.nodes {
						learn(n.name)
						if n.typ == 8 && n.value != 0xffffffff {
							learn(cstr(b, r.values+int(n.value)))
						}
					}
				}
			}
		}
		p.forget()
	}
}

// ---- Edits ------------------------------------------------------------------------------

func (a *App) editsDir() string {
	if a.single != "" {
		return a.singleDir()
	}
	return filepath.Join(a.cfg.Working, "Edits")
}

func (a *App) editPath(e *Edit) string {
	return filepath.Join(a.editsDir(), safeName(e.File), fmt.Sprintf("%05d.bin", e.Index))
}

func (a *App) loadEdits() {
	a.edits = nil
	var l []*Edit
	if b, err := os.ReadFile(filepath.Join(a.editsDir(), "edits.json")); err == nil {
		json.Unmarshal(b, &l)
	}
	for _, e := range l {
		if e == nil || gameFile(e.File) != nil || a.realName(e.File) != e.File {
			continue
		}
		if _, err := os.Stat(a.editPath(e)); err == nil {
			a.edits = append(a.edits, e)
		}
	}
}

func (a *App) saveEdits() error {
	sort.Slice(a.edits, func(i, k int) bool {
		x, y := a.edits[i], a.edits[k]
		return x.File < y.File || x.File == y.File && x.Index < y.Index
	})
	l := a.edits
	if l == nil {
		l = []*Edit{}
	}
	return writeJSON(filepath.Join(a.editsDir(), "edits.json"), l)
}

func (a *App) edit(file string, index int) *Edit {
	for _, e := range a.edits {
		if e.Index == index && e.File == file {
			return e
		}
	}
	return nil
}

// read gives the content of an object with the changes made here.
func (a *App) read(p *Package) reader {
	return func(o *Object) ([]byte, error) {
		if e := a.edit(p.Name, o.Index); e != nil {
			return os.ReadFile(a.editPath(e))
		}
		return p.Read(o)
	}
}

func (a *App) full(p *Package, o *Object) int {
	if e := a.edit(p.Name, o.Index); e != nil {
		return int(e.Full)
	}
	return int(o.Full)
}

// change keeps new content for objects. Content like the original removes the edit.
func (a *App) change(p *Package, ch map[int]Change) error {
	for i, c := range ch {
		o := p.Objects[i]
		orig, err := p.Read(o)
		if err != nil {
			return err
		}
		if sum(orig) == sum(c.Data) {
			a.drop(p.Name, i)
			continue
		}
		full := c.Full
		if full == 0 {
			full = uint32(len(c.Data))
		}
		e := &Edit{File: p.Name, Index: i, Name: o.Name, Type: o.Type, Full: full, Orig: sum(orig), Size: len(c.Data), Old: o.Size}
		if err := writeFile(a.editPath(e), c.Data); err != nil {
			return err
		}
		a.drop2(p.Name, i)
		a.edits = append(a.edits, e)
	}
	return a.saveEdits()
}

func (a *App) drop2(file string, index int) *Edit {
	for k, e := range a.edits {
		if e.File == file && e.Index == index {
			a.edits = append(a.edits[:k:k], a.edits[k+1:]...)
			return e
		}
	}
	return nil
}

func (a *App) drop(file string, index int) {
	if e := a.drop2(file, index); e != nil {
		os.Remove(a.editPath(e))
	}
}

func (p *Package) surface(o *Object, i int) *Object {
	return p.ByName[fmt.Sprintf("%s_StreamingSurfaces%d", o.Name, i)]
}
