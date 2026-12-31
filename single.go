// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// One package can be opened without its game. The file itself is never changed:
// changes wait in the working folder, and SaveCopy writes a new package with them.

func isPackage(path string) bool { return strings.EqualFold(filepath.Ext(path), ".pkg") }

func (a *App) singleDir() string {
	key := sum([]byte(strings.ToLower(a.single)))[:10]
	return filepath.Join(a.cfg.Working, "Edits", "Single", safeName(filepath.Base(a.single))+" "+key)
}

// OpenSingle opens one package. It tells how many old changes no longer fit, as
// the file is another one now.
func (a *App) OpenSingle(path string) (lost int, err error) {
	path = filepath.Clean(strings.Trim(strings.TrimSpace(path), `"`))
	p, err := OpenPackage(path)
	if err != nil {
		return 0, fmt.Errorf("%s cannot be opened: %w", filepath.Base(path), err)
	}
	p.Name = filepath.Base(path)
	for _, s := range p.Names {
		learn(s)
	}
	helpers := a.helpers(path)
	a.game, a.single, a.packages = filepath.Dir(path), path, []*Package{p}
	a.broken, a.bankNames, a.banks = map[string]string{}, nil, map[string]*Bank{}
	a.installed = &Installed{Files: map[string]PatchedFile{}}
	a.loadNames(append(helpers, p))
	a.loadEdits()
	var l []*Edit
	for _, e := range a.edits {
		ok := false
		if e.Index >= 0 && e.Index < len(p.Objects) {
			o := p.Objects[e.Index]
			b, err := p.Read(o)
			ok = err == nil && o.Name == e.Name && o.Type == e.Type && sum(b) == e.Orig
		}
		if ok {
			l = append(l, e)
		} else {
			lost++
		}
	}
	p.forget()
	a.edits = l
	a.remember(path)
	return lost, nil
}

// helpers finds the packages that know what the values of entities are called,
// beside the package or in a game that was open before.
func (a *App) helpers(path string) []*Package {
	dirs := []string{filepath.Dir(path)}
	for _, r := range a.recents() {
		if !isPackage(r.Path) {
			dirs = append(dirs, r.Path)
		}
	}
	for _, d := range dirs {
		var l []*Package
		for _, n := range []string{"CoreGameCode.pkg", "SharedRidersCode.pkg", "SidecarCommon.pkg", "CISST_English.pkg"} {
			f := filepath.Join(d, n)
			if strings.EqualFold(f, path) {
				continue
			}
			if p, err := OpenPackage(f); err == nil {
				p.Name = n
				l = append(l, p)
			}
		}
		if len(l) > 0 {
			return l
		}
	}
	return nil
}

func sameFile(a, b string) bool {
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && os.SameFile(x, y)
}

// SaveCopy writes a whole package with the changes made here to a new file.
func (a *App) SaveCopy(p *Package, to string) (string, error) {
	if !isPackage(to) {
		to += ".pkg"
	}
	from := a.pristine(p.Name)
	if sameFile(from, to) || sameFile(filepath.Join(a.game, p.Name), to) {
		return "", errors.New("this is the package that is open. Save the copy in another folder or under another name")
	}
	if a.single == "" {
		// The program could not put back what it did not install.
		for _, q := range a.packages {
			if sameFile(filepath.Join(a.game, q.Name), to) {
				return "", errors.New("this would replace a package of the open game. Save the copy in another folder, or use a patch")
			}
		}
	}
	if now, err := fileState(from); err != nil || now != p.stamp {
		return "", errors.New("the package was changed or moved by something else. Open it again first")
	}
	objs := map[int]*merged{}
	for _, e := range a.edits {
		if e.File != p.Name {
			continue
		}
		b, err := os.ReadFile(a.editPath(e))
		if err != nil {
			return "", err
		}
		objs[e.Index] = &merged{data: b, full: e.Full}
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return "", err
	}
	tmp := to + ".arcnew"
	_, err := buildPatched(from, tmp, objs)
	if err == nil {
		err = os.Rename(tmp, to)
	}
	if err != nil {
		os.Remove(tmp)
		return "", fmt.Errorf("the copy cannot be saved: %w", err)
	}
	return to, nil
}
