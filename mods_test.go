// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testApp(t *testing.T, names ...string) *App {
	games(t)
	dir := t.TempDir()
	game := filepath.Join(dir, "game")
	for _, n := range names {
		if err := copyFile(filepath.Join(gameDir, n), filepath.Join(game, n)); err != nil {
			t.Skip(err)
		}
	}
	a := NewApp(filepath.Join(dir, "conf"))
	a.cfg.Working = filepath.Join(dir, "work")
	if err := a.OpenGame(game); err != nil {
		t.Fatal(err)
	}
	return a
}

func quiet(string) {}

func (a *App) setValue(t *testing.T, pkg, obj, name string, v any) {
	t.Helper()
	p := a.pkg(pkg)
	o := p.ByName[obj]
	b, err := a.read(p)(o)
	if err != nil {
		t.Fatal(err)
	}
	l, err := a.propsOf(p, o, b)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range l {
		if x.Name == name && x.Key != "" {
			n, err := setProp(o.Kind(), b, l, x.Key, v)
			if err != nil {
				t.Fatal(err)
			}
			if err := a.change(p, map[int]Change{o.Index: {Data: n}}); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatal("no value", name)
}

func value(t *testing.T, path, obj, name string) any {
	t.Helper()
	p, err := OpenPackage(path)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := p.Read(p.ByName[obj])
	l, err := registryProps(b)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range l {
		if x.Name == name && x.Key != "" {
			return x.Value
		}
	}
	return nil
}

func (a *App) pack(t *testing.T, name string) {
	t.Helper()
	path, err := a.CreateMod(Mod{Name: name}, a.edits)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	if err := a.KeepMod(path, b); err != nil {
		t.Fatal(err)
	}
	for len(a.edits) > 0 {
		a.drop(a.edits[0].File, a.edits[0].Index)
	}
}

func TestMods(t *testing.T) {
	const core, obj = "CoreGameCode.pkg", "PowerUpProfiles"
	a := testApp(t, core, "CISST_English.pkg", "UI_Global.pkg")
	game := filepath.Join(a.game, core)
	orig, _ := os.ReadFile(game)
	apply := func() *Report {
		t.Helper()
		r, err := a.Apply(quiet)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	a.setValue(t, core, obj, "TotalTime", 77.0)
	a.pack(t, "One")
	a.setValue(t, core, obj, "BoostCostMultiplier", 9.0)
	a.pack(t, "Two")
	r := apply()
	if len(r.Warn) != 0 {
		t.Error("two patches for different values of one object", r.Warn)
	}
	if v := value(t, game, obj, "TotalTime"); v != float32(77) {
		t.Error(v)
	}
	if v := value(t, game, obj, "BoostCostMultiplier"); v != float32(9) {
		t.Error(v)
	}
	// The same value: the later one wins, with a warning.
	a.setValue(t, core, obj, "TotalTime", 88.0)
	a.pack(t, "Three")
	if r = apply(); len(r.Warn) != 1 || !strings.Contains(r.Warn[0], "Three") {
		t.Error(r.Warn)
	}
	if v := value(t, game, obj, "TotalTime"); v != float32(88) {
		t.Error(v)
	}
	// Turning one off.
	a.installed.Mods[2].Enabled = false
	apply()
	if v := value(t, game, obj, "TotalTime"); v != float32(77) {
		t.Error(v)
	}
	// A new start of the program still knows the originals.
	b := NewApp(filepath.Dir(a.cfgPath))
	b.cfg.Working = a.cfg.Working
	if err := b.OpenGame(a.game); err != nil {
		t.Fatal(err)
	}
	if b.pristine(core) == game || len(b.installed.Mods) != 3 {
		t.Error("the originals are forgotten")
	}
	a = b
	for i := range a.installed.Mods {
		a.installed.Mods[i].Enabled = false
	}
	apply()
	if now, _ := os.ReadFile(game); !bytes.Equal(now, orig) {
		t.Error("not restored")
	}
	if l, _ := filepath.Glob(filepath.Join(a.originals(), "*.pkg")); len(l) != 0 {
		t.Error("originals left", l)
	}
	// Somebody else changes a patched file: it is not overwritten by an old original.
	a.installed.Mods[0].Enabled = true
	apply()
	other := append([]byte(nil), orig...)
	other[len(other)-1] ^= 1
	os.WriteFile(game, other, 0o644)
	a.installed.Mods[0].Enabled = false
	if r = apply(); len(r.Warn) != 1 {
		t.Error(r)
	}
	if now, _ := os.ReadFile(game); !bytes.Equal(now, other) {
		t.Error("a foreign file was overwritten")
	}
	// A foreign file becomes the new original, also when its objects moved.
	a.installed.Mods[0].Enabled = true
	apply()
	p, _ := OpenPackage(filepath.Join(gameDir, core))
	o := p.Objects[0]
	d, _ := p.Read(o)
	var moved bytes.Buffer
	if err := p.Build(&moved, map[int]Change{0: {Data: append(d, make([]byte, 5000)...)}}); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(game, moved.Bytes(), 0o644)
	if r = apply(); len(r.Warn) != 1 {
		t.Error(r)
	}
	if v := value(t, game, obj, "TotalTime"); v != float32(77) {
		t.Error(v)
	}
	a.installed.Mods[0].Enabled = false
	apply()
	if now, _ := os.ReadFile(game); !bytes.Equal(now, moved.Bytes()) {
		t.Error("the foreign file is not back")
	}
}

func TestHostilePatch(t *testing.T) {
	a := testApp(t, "UI_Global.pkg")
	make := func(m any, data []byte) []byte {
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		w, _ := z.Create("mod.json")
		json.NewEncoder(w).Encode(m)
		w, _ = z.Create("d")
		w.Write(data)
		z.Close()
		return b.Bytes()
	}
	for _, n := range []string{"../evil.pkg", `..\evil.pkg`, "/etc/x.pkg", "Default.xex", "C:x.pkg", ""} {
		if a.KeepMod("x", make(Mod{Format: 1, Name: "x", Files: []ModFile{{File: n}}}, nil)) == nil {
			t.Error("accepted", n)
		}
	}
	if a.KeepMod("x", []byte("no zip")) == nil || a.KeepMod("x", make(Mod{Format: 9, Name: "x"}, nil)) == nil {
		t.Error("accepted")
	}
	p := a.pkg("UI_Global.pkg")
	o := p.Objects[50]
	b, _ := p.Read(o)
	bad := []byte{0xff, 0xff, 0xff, 0xf0, 0, 0, 0, 4, 1, 2, 3, 4}
	m := Mod{Format: 1, Name: "x", Files: []ModFile{{File: p.Name, Objects: []ModObject{{Index: 50, Name: o.Name, Type: o.Type, Orig: sum(b), Diff: true, Data: "d"}}}}}
	if err := a.KeepMod("../../x", make(m, bad)); err != nil {
		t.Fatal(err)
	}
	if l, _ := filepath.Glob(filepath.Join(a.modsDir(), "*")); len(l) != 1 {
		t.Error(l)
	}
	before, _ := os.ReadFile(filepath.Join(a.game, p.Name))
	if _, err := a.Apply(quiet); err == nil {
		t.Error("a damaged patch was installed")
	}
	if now, _ := os.ReadFile(filepath.Join(a.game, p.Name)); !bytes.Equal(before, now) {
		t.Error("the game was changed")
	}
}

// Damaged files give an error and never end the program.
func TestDamaged(t *testing.T) {
	src, err := os.ReadFile(filepath.Join(gameDir, "UI_Global.pkg"))
	if err != nil {
		t.Skip()
	}
	f := filepath.Join(t.TempDir(), "x.pkg")
	for i := 0; i < 400; i++ {
		b := append([]byte(nil), src...)
		at := 0x20 + i*4%0x100
		if i > 64 {
			at = 0x8000 + i*37
		}
		be.PutUint32(b[at&^3:], uint32(i)*0x9E3779B1)
		if i%50 == 0 {
			b = b[:len(b)/(i/50+2)]
		}
		os.WriteFile(f, b, 0o644)
		p, err := OpenPackage(f)
		if err != nil {
			continue
		}
		for _, o := range p.Objects {
			if d, err := p.Read(o); err == nil {
				entityProps(d, nil)
				registryProps(d)
				classProps(d)
				materialProps(d, nil)
				parseTexture(d)
				if o.Kind() == kModel {
					p.LoadModel(o, p.Read)
				}
			}
			p.Links(o)
		}
	}
}
