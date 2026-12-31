// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Iron Man Recomp shows every folder in its folder Suits with a suit package in it
// as one more suit. SaveSuit makes such a folder: the package, suit.txt with the
// name and the description, and suit.ini with the rest.

// suits are those of the game: what their packages and the objects in them are
// called after "IronMan", what suit.ini calls them, their film in the menu, and
// their stats there, which go from 1 to 5.
var suits = []struct {
	part, label, film string
	stats             [5]int
}{
	{"", "Mark III", "Evolution_Suit_Default.sfd", [5]int{3, 3, 3, 3, 3}},
	{"_Flight", "Mark II", "Evolution_Suit_Flight.sfd", [5]int{2, 2, 4, 2, 5}},
	{"_Classic", "Classic", "Evolution_Suit_Classic.sfd", [5]int{4, 5, 2, 2, 2}},
	{"_TinCan", "Classic Mark I", "Evolution_Suit_TinCans.sfd", [5]int{4, 4, 2, 4, 1}},
	{"_Extremis", "Extremis", "Evolution_Suit_Extremis.sfd", [5]int{3, 3, 2, 3, 4}},
	{"_HulkBuster", "Hulkbuster", "Evolution_Suit_Hulkbuster.sfd", [5]int{5, 4, 2, 3, 1}},
	{"_SilverCenturion", "Silver Centurion", "Evolution_Suit_SilverCenturion.sfd", [5]int{2, 4, 3, 4, 2}},
	{"_Ultimate", "Ultimate", "", [5]int{3, 3, 2, 3, 4}},
	{"_Escape", "Mark I", "Evolution_Suit_TinCans.sfd", [5]int{2, 2, 4, 2, 5}},
}

// The stats of a suit, as in suit.ini and in the window.
var suitStats = [5][2]string{{"Armor", "Armor"}, {"Repulsors", "Repulsors"}, {"PowerSystem", "Power system"},
	{"AuxiliaryWeapon", "Auxiliary weapon"}, {"Thrusters", "Thrusters"}}

var suitAbilities = []string{"That of the armor", "Stealth", "Chaff", "Shield", "None"}

// suitOf tells which suit a package has, as an index in suits, or -1.
func suitOf(p *Package) int {
	for i, s := range suits {
		n := "IronMan" + s.part
		if p.ByName[n+"Model"] != nil && p.ByName[n+"Character"] != nil && p.ByName[n+"Behavior"] != nil && p.ByName[n+"Ragdoll"] != nil {
			return i
		}
	}
	return -1
}

type SuitInfo struct {
	Name, Description string
	File              string    // The name of the package, or nothing for one made from Name.
	Parts             [5]string // The suits that the stats are from, or nothing for its own.
	Ability           string    // One of suitAbilities, or nothing.
	Film              string    // The path of a file, or the name of one of the game.
	Made              string    // One of suitFilms, or nothing if nobody chose.
	Plain             bool      // Without labels and picture boxes in a film from the model.
	Shine             bool      // The suit mirrors the lights in such a film.
	Still             string    // A picture instead of the hologram made from the model.
}

// How a suit gets its film: one made from its model, or a file.
const (
	filmBlue   = "blue"
	filmColors = "colors"
	filmFile   = "file"
)

var suitFilms = []string{filmBlue, filmColors, filmFile}

// made is what was chosen. Without a choice it is a film made from the model.
func (s SuitInfo) made() string {
	if s.Made != "" {
		return s.Made
	}
	if filepath.IsAbs(s.Film) {
		return filmFile
	}
	return filmBlue
}

var reserved = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com\d|lpt\d)(\..*)?$`)

// suitDir is the folder of a suit with this name. The folder of the game is as
// good as the folder Suits in it.
func suitDir(game, name string) (string, error) {
	game, name = strings.Trim(strings.TrimSpace(game), `"`), strings.TrimSpace(name)
	if strings.Trim(name, "._ ") == "" {
		return "", errors.New("the suit needs a name")
	}
	if !filepath.IsAbs(game) {
		return "", errors.New("choose the folder of Iron Man Recomp first")
	}
	game = filepath.Clean(game)
	if !strings.EqualFold(filepath.Base(game), "Suits") {
		game = filepath.Join(game, "Suits")
	}
	dir := strings.TrimLeft(safeName(name), "._ ")
	if dir == "" || reserved.MatchString(dir) {
		return "", errors.New("a folder cannot have this name")
	}
	return filepath.Join(game, dir), nil
}

var notPlain = regexp.MustCompile(`[^A-Za-z0-9_-]+`)

// suitFile is the name of the package of a suit. Every suit has one of its own, as
// the game must never have two packages with one name.
func suitFile(s SuitInfo) string {
	f := strings.TrimSpace(s.File)
	if f == "" {
		n := strings.Trim(notPlain.ReplaceAllString(s.Name, ""), "_-")
		if n == "" {
			n = "Suit"
		}
		f = "IronMan_" + n[:min(len(n), 30)]
	}
	if !isPackage(f) {
		f += ".pkg"
	}
	return f
}

// checkSuitFile tells what is wrong with the name for a suit in this folder.
func checkSuitFile(dir, file string) error {
	n := file[:len(file)-len(".pkg")]
	if n == "" || notPlain.MatchString(n) || len(file) > 42 || reserved.MatchString(n) {
		return errors.New("the file name can have up to 38 letters, digits, _ and -")
	}
	for _, x := range suits {
		if strings.EqualFold(n, "IronMan"+x.part) {
			return fmt.Errorf("the game has a package named %s already. Use another file name", file)
		}
	}
	all, _ := os.ReadDir(filepath.Dir(dir))
	for _, d := range all {
		if strings.EqualFold(d.Name(), filepath.Base(dir)) {
			continue
		}
		l, _ := os.ReadDir(filepath.Join(filepath.Dir(dir), d.Name()))
		for _, e := range l {
			if strings.EqualFold(e.Name(), file) {
				return fmt.Errorf("the suit in %s has a package named %s already. Use another file name", d.Name(), file)
			}
		}
	}
	return nil
}

// lastSuit is what was asked for when this package was saved as a suit before.
func (a *App) lastSuit(p *Package) (path string, s SuitInfo) {
	path = filepath.Join(a.editsDir(), "suit "+safeName(p.Name)+".json")
	if b, err := os.ReadFile(path); err == nil {
		json.Unmarshal(b, &s)
	}
	return
}

// part is the suit that a stat is from, its own without another one.
func (s SuitInfo) part(kind, i int) string {
	for _, x := range suits {
		if x.label == s.Parts[i] {
			return x.label
		}
	}
	return suits[kind].label
}

// ini is the text of suit.ini. It has every setting, so that it can be changed by
// hand later.
func (s SuitInfo) ini(kind int) string {
	or := func(a, b string) string {
		if a == "" {
			return b
		}
		return a
	}
	own := suits[kind].label
	var b strings.Builder
	b.WriteString("[Menu]\n; A film in this folder, or one of the game.\n")
	if f := or(filepath.Base(filepath.FromSlash(s.Film)), "."); s.Film != "" && f != "." {
		b.WriteString("Film = " + f + "\n")
	} else if suits[kind].film != "" {
		b.WriteString("Film = " + suits[kind].film + "\n")
	} else {
		b.WriteString("; Film = \n")
	}
	b.WriteString("; The suit whose picture is there while no film plays.\nPicture = " + own + "\n\n")
	b.WriteString("[Stats]\n; The suits that these are from.\n")
	for i, p := range suitStats {
		b.WriteString(p[0] + " = " + s.part(kind, i) + "\n")
	}
	b.WriteString("\n[Ability]\n; Stealth, Chaff, Shield or None. Without it, the one of the armor.\n")
	if s.Ability == "" {
		b.WriteString("; ")
	}
	b.WriteString("Special = " + or(s.Ability, "Shield") + "\n")
	return strings.ReplaceAll(b.String(), "\n", "\r\n")
}

// SaveSuit writes the package with the changes made here, and the files beside it.
func (a *App) SaveSuit(p *Package, game string, s SuitInfo, say func(string)) (string, error) {
	kind := suitOf(p)
	if kind < 0 {
		return "", errors.New("this package has no suit in it")
	}
	dir, err := suitDir(game, s.Name)
	if err != nil {
		return "", err
	}
	last, before := a.lastSuit(p)
	s.Film = strings.Trim(strings.TrimSpace(s.Film), `"`)
	keep, made := s.Film, s.made()
	if made != filmFile {
		s.Film = ""
	}
	if s.Film != "" && !strings.EqualFold(filepath.Ext(s.Film), ".sfd") {
		return "", errors.New("the film has to be a .sfd file")
	}
	own := filepath.IsAbs(s.Film)
	if own && !exists(s.Film) {
		return "", errors.New("the film is not there")
	}
	file := suitFile(s)
	if err := checkSuitFile(dir, file); err != nil {
		return "", err
	}
	to := filepath.Join(dir, file)
	// The package of the suit that was here before, if it had another name.
	var old []string
	l, _ := os.ReadDir(dir)
	for _, e := range l {
		if f := filepath.Join(dir, e.Name()); isPackage(f) && !strings.EqualFold(e.Name(), file) {
			if sameFile(f, a.pristine(p.Name)) {
				return "", errors.New("this would replace the package that is open. Use another name for the suit")
			}
			old = append(old, f)
		}
	}
	if _, err := a.SaveCopy(p, to); err != nil {
		return "", err
	}
	filmOf := func(f string) string { return strings.TrimSuffix(f, filepath.Ext(f)) + ".sfd" }
	for _, f := range old {
		if err := os.Remove(f); err != nil {
			return "", fmt.Errorf("the old package %s cannot be removed, and only one fits in a folder", filepath.Base(f))
		}
		if before.Made != "" { // Older versions made no picture.
			os.Remove(strings.TrimSuffix(f, filepath.Ext(f)) + ".png")
		}
		if before.Made == filmBlue || before.Made == filmColors {
			os.Remove(filmOf(f)) // It was made for that package.
		}
	}
	s.Made = made
	if made != filmFile {
		s.Film = filmOf(file)
		if err := a.suitFilm(p, s, filepath.Join(dir, s.Film), say); err != nil {
			return "", fmt.Errorf("the film of the suit: %w", err)
		}
	}
	say("Making the hologram")
	still, err := a.suitStill(p, strings.Trim(strings.TrimSpace(s.Still), `"`))
	if err != nil {
		return "", fmt.Errorf("the hologram of the suit: %w", err)
	}
	if err := writeFile(strings.TrimSuffix(to, filepath.Ext(to))+".png", pngBytes(still)); err != nil {
		return "", err
	}
	if f := filepath.Join(dir, filepath.Base(s.Film)); own && !sameFile(s.Film, f) {
		if err := copyFile(s.Film, f); err != nil {
			return "", err
		}
	}
	line := func(t string) string { return strings.Join(strings.Fields(t), " ") }
	if err := writeFile(filepath.Join(dir, "suit.txt"), []byte(line(s.Name)+"\r\n"+line(s.Description)+"\r\n")); err != nil {
		return "", err
	}
	if err := writeFile(filepath.Join(dir, "suit.ini"), []byte(s.ini(kind))); err != nil {
		return "", err
	}
	s.Film, s.Made = keep, made
	b, _ := json.Marshal(s)
	return to, writeFile(last, b)
}

// suitDialog asks for what the suit is in the game.
func (g *Gui) suitDialog(p *Package) {
	g.finishEdit(true)
	g.leave(func() {
		if q := g.panel; q != nil && q.ed == nil && q.o.Kind() == kScript {
			q.load()
		}
		a, th := g.app, &g.th
		kind := suitOf(p)
		if kind < 0 {
			return
		}
		_, s := a.lastSuit(p)
		s.Made = s.made()
		if s.Film == "" {
			s.Film = suits[kind].film
		}
		game := a.cfg.Suits
		save := func() {
			done := ""
			g.run("Saving the suit", func(say func(string)) (err error) { done, err = a.SaveSuit(p, game, s, say); return }, func() {
				if done == "" {
					return
				}
				a.cfg.Suits = filepath.Dir(filepath.Dir(done))
				g.fail(a.save())
				g.closeDialog()
				g.say("Saved "+done+". It is in the suit menu after the next start of the game", done)
			})
		}
		// pick shows a list whose first line means nothing chosen.
		pick := func(r Rect, id, first string, items []string, v *string) {
			now := *v
			if now == "" {
				now = first
			}
			if i := g.choose(r, id, now, append([]string{first}, items...)); i == 0 {
				*v = ""
			} else if i > 0 {
				*v = items[i-1]
			}
		}
		g.show(&dialog{title: "Save as suit", w: g.n(700), h: g.n(652), draw: func(r Rect) {
			low := r.Bottom(g.n(30), g.n(12))
			g.buttons(&low, "Cancel", g.closeDialog, "*Save suit", func() {
				dir, err := suitDir(game, s.Name)
				if err != nil {
					g.fail(err)
				} else if err := checkSuitFile(dir, suitFile(s)); err != nil {
					g.fail(err)
				} else if exists(dir) {
					g.ask("Replace this suit?", "There is a suit in "+dir+" already. Its package, suit.txt and suit.ini will be replaced.", "Replace", save)
				} else {
					save()
				}
			})
			row := func(name string) Rect {
				row := r.Top(g.n(28), g.n(8))
				g.label(row.Left(g.n(120), g.n(8)), name, th.Text, left)
				return row
			}
			browse := func(in *Rect, id string, use func()) {
				if g.button(in.Right(g.n(90), g.n(8)), id, "Browse", look{}) {
					g.after = append(g.after, use)
				}
			}
			g.input(row("Name"), "suit name", &s.Name, field{})
			g.input(row("File name"), "suit file", &s.File, field{hint: suitFile(SuitInfo{Name: s.Name})})
			g.input(row("Description"), "suit description", &s.Description, field{})
			in := row("Menu film")
			now := 0
			for i, x := range suitFilms {
				if x == s.Made {
					now = i
				}
			}
			if s.Made != filmFile && g.button(in.Right(g.n(90), g.n(8)), "film preview", "Preview", look{tip: "Makes the film and plays it"}) {
				g.after = append(g.after, func() { g.previewSuit(p, s) })
			}
			now, _ = g.seg(in, "suit film made", []string{"This suit in blue", "This suit in its colors", "A film file"}, now)
			s.Made = suitFilms[now]
			in = row("")
			if s.Made != filmFile {
				on, _ := g.check(in.Left(g.n(280), g.n(12)), "suit film labels", "Labels and picture boxes", !s.Plain)
				s.Shine, _ = g.check(in, "suit film shine", "Shine", s.Shine)
				s.Plain = !on
			} else {
				if f := a.findFilm(s.Film); g.button(in.Right(g.n(60), g.n(8)), "film show", "Play", look{off: f == ""}) {
					g.after = append(g.after, func() { g.filmDialog(f) })
				}
				if g.button(in.Right(g.n(60), g.n(8)), "film make", "Make", look{tip: "A film from pictures, a GIF or a video"}) {
					g.after = append(g.after, func() { g.makeFilm(nil, true, func(f string) { s.Film = f }) })
				}
				browse(&in, "film browse", func() {
					if l := g.pf.PickFiles("Film for the menu", "*.sfd", false); len(l) > 0 {
						s.Film = l[0]
					}
				})
				g.input(in, "suit film", &s.Film, field{})
			}
			in = row("Hologram")
			if g.button(in.Right(g.n(90), g.n(8)), "still show", "Preview", look{tip: "The still picture of the suit, while its parts are chosen"}) {
				g.after = append(g.after, func() { g.previewStill(p, s.Still) })
			}
			now = 0
			if s.Still != "" {
				now = 1
			}
			was := now
			now, w := g.seg(in, "suit still", []string{"Made from this suit", "A picture"}, now)
			if now != was {
				g.after = append(g.after, func() {
					if now == 0 {
						s.Still = ""
					} else if l := g.pf.PickFiles("Picture for the suit menu", "*.png;*.jpg;*.jpeg;*.dds", false); len(l) > 0 {
						s.Still = l[0]
					}
				})
			}
			if s.Still != "" {
				in.Left(w, g.n(8))
				g.label(in, filepath.Base(s.Still), th.Dim, left)
			}
			g.label(r.Top(g.n(22), g.n(4)), "The suits that the stats are from, with the number that the menu of the game shows.", th.Dim, left)
			for i, x := range suitStats {
				var names []string
				for _, y := range suits {
					names = append(names, fmt.Sprintf("%s (%d)", y.label, y.stats[i]))
				}
				now := ""
				for k, y := range suits {
					if y.label == s.part(kind, i) {
						now = names[k]
					}
				}
				if k := g.choose(row(x[1]), "suit stat/"+itoa(i), now, names); k >= 0 {
					s.Parts[i] = suits[k].label
				}
			}
			pick(row("Special ability"), "suit ability", suitAbilities[0], suitAbilities[1:], &s.Ability)
			in = row("Game folder")
			browse(&in, "suit browse", func() {
				if d := g.pf.PickFolder("The folder of Iron Man Recomp, with IronMan.exe", game); d != "" {
					game = d
				}
			})
			g.input(in, "suit game", &game, field{})
			t := "Iron Man Recomp shows this as a new suit, next to the ones of the game. Choose the folder with its IronMan.exe."
			if d, err := suitDir(game, s.Name); err == nil {
				t = "The suit goes to " + filepath.Join(d, suitFile(s))
			}
			g.para(r, t, th.Dim)
		}})
		g.focus = "suit name"
	})
}

// findFilm is the path of a film for a suit, which can be one of the game.
func (a *App) findFilm(name string) string {
	name = strings.Trim(strings.TrimSpace(name), `"`)
	if filepath.IsAbs(name) {
		if exists(name) {
			return name
		}
		return ""
	}
	if name == "" || name != filepath.Base(name) {
		return ""
	}
	dirs := []string{a.game}
	if a.single != "" {
		dirs = []string{filepath.Dir(a.single)}
	}
	for _, x := range a.cfg.Recent {
		if !isPackage(x.Path) {
			dirs = append(dirs, x.Path)
		}
	}
	for _, d := range dirs {
		if p := filepath.Join(d, name); d != "" && exists(p) {
			return p
		}
	}
	return ""
}

// previewSuit makes the film of a suit and plays it.
func (g *Gui) previewSuit(p *Package, s SuitInfo) {
	to := filepath.Join(g.app.cfg.Working, "Films", safeName(strings.TrimSuffix(p.Name, filepath.Ext(p.Name)))+" preview.sfd")
	ok := false
	g.run("Making the film", func(say func(string)) error {
		err := g.app.suitFilm(p, s, to, say)
		ok = err == nil
		return err
	}, func() {
		if ok {
			g.filmDialog(to)
		}
	})
}

// previewStill shows the still picture of a suit, which can be saved to change it.
func (g *Gui) previewStill(p *Package, file string) {
	var im *image.NRGBA
	g.run("Making the hologram", func(func(string)) (err error) { im, err = g.app.suitStill(p, file); return }, func() {
		if im == nil {
			return
		}
		g.show(&dialog{title: "Hologram", w: g.n(420), h: g.n(600), draw: func(r Rect) {
			g.buttons(&r, "Save picture", func() {
				to := filepath.Join(g.app.extractedDir(), "Holograms", safeName(strings.TrimSuffix(p.Name, filepath.Ext(p.Name)))+".png")
				if err := writeFile(to, pngBytes(im)); err != nil {
					g.fail(err)
					return
				}
				g.say("Saved "+to, to)
			}, "*Close", g.closeDialog)
			g.Fill(r, 0x04283c)
			g.Border(r, 1, g.th.Line)
			W, H := float64(im.Rect.Dx()), float64(im.Rect.Dy())
			z := min(2, float64(r.W-2)/W, float64(r.H-2)/H)
			un := g.Clip(r.Inset(1))
			g.Image(im, float64(r.X)+(float64(r.W)-W*z)/2, float64(r.Y)+(float64(r.H)-H*z)/2, z)
			un()
		}})
	})
}
