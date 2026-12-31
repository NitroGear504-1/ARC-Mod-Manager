// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// ---- Sounds ---------------------------------------------------------------------------------

type bankRow struct {
	name string
	b    *Bank
	hits int
}

type soundPage struct {
	q      string
	langs  bool // Hide the other languages.
	ready  bool
	all    []bankRow
	rows   []bankRow
	bank   string
	sounds []*Sound
	cur    *Sound
	mono   []float32 // For the wave.
	wave   [][2]float32
}

var otherLanguage = regexp.MustCompile(`(?i)_(French|German|Italian|Spanish)\.fsb$`)

func (s *soundPage) load(g *Gui) {
	s.ready = true
	names := append([]string(nil), g.app.bankNames...)
	sort.Slice(names, func(i, k int) bool { return strings.ToLower(names[i]) < strings.ToLower(names[k]) })
	for _, n := range names {
		b, _ := g.app.bank(n)
		s.all = append(s.all, bankRow{name: n, b: b})
	}
	s.filter(g)
}

func (s *soundPage) filter(g *Gui) {
	s.rows = s.rows[:0:0]
	q := strings.ToLower(s.q)
	for _, x := range s.all {
		if s.langs && otherLanguage.MatchString(x.name) {
			continue
		}
		if x.b != nil {
			x.hits = 0
			for _, y := range x.b.Sounds {
				if strings.Contains(strings.ToLower(y.Name), q) {
					x.hits++
				}
			}
			if strings.Contains(strings.ToLower(x.name), q) {
				x.hits = len(x.b.Sounds)
			}
			if x.hits == 0 {
				continue
			}
		}
		s.rows = append(s.rows, x)
	}
	s.fill(g)
}

func (s *soundPage) fill(g *Gui) {
	s.sounds = nil
	if s.bank == "" {
		return
	}
	b, err := g.app.bank(s.bank)
	if err != nil {
		return
	}
	q := strings.ToLower(s.q)
	for _, x := range b.Sounds {
		if strings.Contains(strings.ToLower(x.Name), q) {
			s.sounds = append(s.sounds, x)
		}
	}
	if len(s.sounds) == 0 {
		s.sounds = b.Sounds
	}
}

func clock(t float64) string {
	if t < 60 {
		return fmt.Sprintf("0:%05.2f", t)
	}
	return fmt.Sprintf("%d:%02d", int(t)/60, int(t)%60)
}

func (g *Gui) playSound(x *Sound) {
	s := &g.snd
	s.cur, s.wave, s.mono = x, nil, nil
	g.player.Pause()
	var out [2][]float32
	bank := s.bank
	g.run("Reading "+x.Name, func(func(string)) error {
		y, d, err := g.app.SoundData(bank, x.Index)
		if err != nil {
			return err
		}
		ch, err := y.decode(d)
		if err != nil {
			return err
		}
		out = stereo(ch)
		return nil
	}, func() {
		if out[0] == nil {
			return
		}
		g.player.Load(out, x.Rate)
		s.mono = out[0]
		g.fail(g.player.Play())
	})
}

func (g *Gui) replaceSound(file string) {
	s := &g.snd
	b, err := readSmall(file)
	if err == nil {
		err = g.app.ImportSound(s.bank, s.cur.Index, b)
	}
	if err != nil {
		g.fail(err)
		return
	}
	g.say("Sound replaced", "")
	g.playSound(s.cur)
}

func (g *Gui) drawSounds(r Rect) {
	s, th, a := &g.snd, &g.th, g.app
	if !s.ready {
		s.load(g)
	}
	l := g.splitPane(&r, "sound list", &g.panes.sounds, 26, 270, 570)
	if c, _ := g.input(l.Top(g.n(28), g.n(8)), "search sounds", &s.q, field{hint: "Search banks and sounds"}); c {
		s.filter(g)
	}
	if on, hit := g.check(l.Top(g.n(22), g.n(6)), "languages", "Hide other languages", s.langs); hit {
		s.langs = on
		s.filter(g)
	}
	sel := -1
	for i, x := range s.rows {
		if x.name == s.bank {
			sel = i
		}
	}
	if i, _ := g.list(l, "banks", len(s.rows), g.n(21), sel, func(i int, r Rect) {
		x := s.rows[i]
		in := r.Pad(g.n(6), 0)
		if x.b == nil {
			g.label(in.Right(g.width("cannot be read"), g.n(6)), "cannot be read", th.Dim, right)
			g.label(in, x.name, th.Bad, left)
			return
		}
		g.label(in.Right(g.n(40), g.n(6)), itoa(x.hits), th.Dim, right)
		f := g.sans
		if a.editsIn(x.name) > 0 {
			f = g.bold
		}
		g.labelIn(f, in, x.name, th.Text, left, fontSize)
		g.tooltip(in, x.name)
	}); i >= 0 && s.rows[i].b != nil && s.rows[i].name != s.bank {
		s.bank, s.cur = s.rows[i].name, nil
		g.player.Pause()
		g.scroll["sounds"] = 0
		s.fill(g)
	}

	b := g.box(r)
	if s.bank == "" {
		if len(s.all) == 0 {
			g.empty(b, "There are no sound banks in this folder")
		} else {
			g.empty(b, "Select a sound bank")
		}
		return
	}
	t := b.Top(g.n(32), g.n(8))
	g.rim(t, 6, th.Line2)
	t = t.Pad(g.n(8), 0)
	n := itoa(len(s.sounds)) + " sounds"
	g.label(t.Right(g.width(n), g.n(8)), n, th.Dim, right)
	g.labelIn(g.sans, t, s.bank, th.Text, left, 14)

	deck := b.Bottom(g.n(166), g.n(8))
	sel = -1
	for i, x := range s.sounds {
		if s.cur != nil && x.Index == s.cur.Index {
			sel = i
		}
	}
	if i, _ := g.list(b, "sounds", len(s.sounds), g.n(23), sel, func(i int, r Rect) {
		x := s.sounds[i]
		in := r.Pad(g.n(6), 0)
		samples, size, f := x.Samples, x.Size, g.sans
		if e := a.edit(s.bank, x.Index); e != nil {
			samples, size, f = e.Samples, int64(e.Size), g.bold
		}
		ch := itoa(x.Channels) + " channels"
		if x.Channels == 1 {
			ch = "mono"
		} else if x.Channels == 2 {
			ch = "stereo"
		}
		for _, c := range []struct {
			s string
			w int
		}{{sizeText(size), 70}, {ch, 80}, {shortFloat(float64(x.Rate)/1000, 4) + " kHz", 72}, {x.Codec, 44}, {clock(float64(samples) / float64(max(1, x.Rate))), 60}} {
			g.labelIn(g.sans, in.Right(g.n(c.w), 0), c.s, th.Dim, right, 12)
		}
		g.labelIn(f, in, x.Name, th.Text, left, fontSize)
	}); i >= 0 {
		x := s.sounds[i]
		g.after = append(g.after, func() { g.playSound(x) })
	}
	if s.cur == nil {
		g.empty(deck, "Select a sound to play it")
		return
	}
	g.drawDeck(deck)
}

func (g *Gui) drawDeck(r Rect) {
	s, th, p := &g.snd, &g.th, g.player
	g.lift = g.H - r.Y
	w := r.Top(g.n(120), g.n(8))
	g.surface(w, 6, th.Field)
	g.rim(w, 6, th.Line)
	at, all := p.Place()
	if len(s.mono) > 0 {
		if len(s.wave) != w.W {
			s.wave = make([][2]float32, w.W)
			for x := range s.wave {
				a, b := x*len(s.mono)/w.W, max((x+1)*len(s.mono)/w.W, x*len(s.mono)/w.W+1)
				st := max(1, (b-a)/200)
				for i := a; i < min(b, len(s.mono)); i += st {
					s.wave[x][0] = min(s.wave[x][0], s.mono[i])
					s.wave[x][1] = max(s.wave[x][1], s.mono[i])
				}
			}
		}
		_, held, _ := g.press("wave", w)
		if held && (g.in.Down || g.in.Held) {
			p.Seek(float64(g.in.X-w.X) / float64(w.W))
			at, all = p.Place()
		}
		now := 0
		if all > 0 {
			now = int(at / all * float64(w.W))
		}
		h := float32(w.H-4) / 2
		for x, v := range s.wave {
			c := th.Line2
			if x < now {
				c = th.Accent
			}
			g.Fill(Rect{w.X + x, w.Y + w.H/2 - int(min(1, v[1])*h), 1, max(1, int((min(1, v[1])-max(-1, v[0]))*h))}, c)
		}
		g.Fill(Rect{w.X + now, w.Y, 1, w.H}, th.Text)
	}
	row := r.Top(g.n(30), 0)
	t := "Play"
	if p.Playing() {
		t = "Pause"
	}
	if g.button(row.Left(g.n(80), g.n(12)), "play", t, look{main: true}) {
		if p.Playing() {
			p.Pause()
		} else {
			g.fail(p.Play())
		}
	}
	p.loop, _ = g.check(row.Left(g.n(60), g.n(8)), "loop", "Loop", p.loop)
	g.label(row.Left(g.width("Volume"), g.n(12)), "Volume", th.Text, left)
	p.volume = g.slider(row.Left(g.n(110), g.n(16)), "volume", p.volume)
	g.labelIn(g.mono, row.Left(g.n(150), g.n(8)), clock(at)+" / "+clock(all), th.Text, left, 12)
	x := s.cur
	if g.button(row.Right(g.n(80), g.n(6)), "export sound", "Export", look{tip: "A WAV file with all channels, or the MP3 itself when it is stereo"}) {
		g.after = append(g.after, func() {
			path, err := g.app.ExportSound(s.bank, x.Index)
			if err != nil {
				g.fail(err)
				return
			}
			g.say("Saved "+path, path)
		})
	}
	if g.app.edit(s.bank, x.Index) != nil && g.button(row.Right(g.n(70), g.n(6)), "revert sound", "Revert", look{}) {
		g.after = append(g.after, func() { g.fail(g.app.RevertSound(s.bank, x.Index)); g.playSound(x) })
	}
	if x.Codec == "MP3" && x.Channels == 2 && g.button(row.Right(g.n(100), g.n(6)), "import mp3", "Import MP3", look{tip: "The MP3 has to be stereo with the same sample rate"}) {
		g.after = append(g.after, func() {
			if l := g.pf.PickFiles("MP3 for "+x.Name, "*.mp3", false); len(l) > 0 {
				g.replaceSound(l[0])
			}
		})
	}
}

// ---- Patches ------------------------------------------------------------------------------------------

func (g *Gui) patchDialog() {
	a, th := g.app, &g.th
	skip := map[*Edit]bool{}
	var m Mod
	m.Version = "1.0"
	add := true
	create := func() {
		var l []*Edit
		for _, e := range a.edits {
			if !skip[e] {
				l = append(l, e)
			}
		}
		path := ""
		g.run("Making the patch", func(func(string)) error {
			p, err := a.CreateMod(m, l)
			if err != nil {
				return err
			}
			if add {
				b, err := os.ReadFile(p)
				if err != nil {
					return err
				}
				if err := a.KeepMod(p, b); err != nil {
					return err
				}
			}
			path = p
			return nil
		}, func() {
			if path == "" {
				return
			}
			g.closeDialog()
			g.say(fmt.Sprintf("Saved %d object(s) to %s", len(l), path), path)
			if add {
				g.turn(pageMods)
			}
		})
	}
	g.scroll["edits"] = 0
	g.show(&dialog{title: "Create game patch", w: g.n(780), h: g.n(620), draw: func(r Rect) {
		low := r.Bottom(g.n(30), g.n(12))
		if g.button(low.Left(g.n(160), 0), "discard", "Discard all changes", look{}) {
			g.after = append(g.after, func() {
				g.closeDialog()
				g.ask("Discard all changes?", fmt.Sprintf("This removes all %d changes that are not in a patch yet. It cannot be undone.", len(a.edits)), "Discard", func() {
					g.fail(a.RevertAll())
					g.turn(g.page)
				})
			})
		}
		g.buttons(&low, "Cancel", g.closeDialog, "*Create patch", create)
		for _, f := range []struct {
			n, id string
			v     *string
		}{{"Name", "mod name", &m.Name}, {"Version", "mod version", &m.Version}, {"Author", "mod author", &m.Author}, {"Description", "mod description", &m.Description}} {
			row := r.Top(g.n(28), g.n(8))
			g.label(row.Left(g.n(100), g.n(8)), f.n, th.Text, left)
			g.input(row, f.id, f.v, field{})
		}
		add, _ = g.check(r.Bottom(g.n(22), g.n(10)), "add patch", "Add it to Install patches", add)
		g.list(r, "edits", len(a.edits), g.n(24), -1, func(i int, r Rect) {
			e := a.edits[i]
			in := r.Pad(g.n(8), 0)
			if on, hit := g.check(in.Left(g.n(16), g.n(8)), "edit/"+itoa(i), "", !skip[e]); hit {
				if on {
					delete(skip, e)
				} else {
					skip[e] = true
				}
			}
			g.label(in.Right(g.n(70), g.n(8)), sizeText(int64(e.Size)), th.Dim, right)
			g.label(in.Right(g.n(150), g.n(8)), e.File, th.Dim, left)
			g.label(in.Right(g.n(130), g.n(8)), editKind(e), th.Dim, left)
			g.label(in, e.Name, th.Text, left)
		})
	}})
	g.focus = "mod name"
}

type modItem struct {
	mod     *Mod
	err     string
	objects int
	files   string
	open    bool
}

func (g *Gui) loadMods() {
	g.mods = nil
	for _, m := range g.app.installed.Mods {
		x := modItem{}
		mod, err := readMod(filepath.Join(g.app.modsDir(), m.File))
		if err != nil {
			x.err = sentence(err.Error())
		} else {
			x.mod = mod
			var l []string
			for _, f := range mod.Files {
				x.objects += len(f.Objects)
				l = append(l, f.File)
			}
			x.files = strings.Join(l, ", ")
		}
		g.mods = append(g.mods, x)
	}
}

func (g *Gui) addMods(files []string) {
	for _, f := range files {
		b, err := readSmall(f)
		if err == nil {
			err = g.app.KeepMod(f, b)
		}
		if err != nil {
			g.fail(fmt.Errorf("%s: %w", filepath.Base(f), err))
		}
	}
	if g.page != pageMods {
		g.turn(pageMods)
	} else {
		g.loadMods()
	}
}

func (g *Gui) install() {
	var rep *Report
	g.run("Installing", func(say func(string)) (err error) { rep, err = g.app.Apply(say); return }, func() {
		// Packages may have been opened again.
		page := g.page
		g.reset()
		g.page = page
		g.loadMods()
		g.report("Install patches", rep)
	})
}

func (g *Gui) drawMods(r Rect) {
	a, th := g.app, &g.th
	b := g.splitPane(&r, "patch list", &g.panes.patches, 70, 580, 300)
	side := g.box(r)
	n := len(a.installed.Files)
	s := "The game is not patched now"
	if n > 0 {
		s = fmt.Sprintf("%d file(s) of the game are patched now", n)
	}
	g.label(side.Top(g.n(24), g.n(8)), s, th.Text, left)
	note := "Close the game before you install. The originals of patched files are kept in " + a.originals()
	h := g.n(19) * len(g.wrap(note, side.W))
	g.para(side.Bottom(h, g.n(12)), note, th.Dim)
	if n > 0 {
		if g.button(side.Bottom(g.n(32), g.n(10)), "restore", "Restore original game", look{}) {
			g.after = append(g.after, func() {
				g.ask("Put the original files back?", "All patches are switched off and every patched file is the original again.", "Restore", func() {
					for i := range a.installed.Mods {
						a.installed.Mods[i].Enabled = false
					}
					if err := a.saveMods(); err != nil {
						g.fail(err)
						return
					}
					g.install()
				})
			})
		}
		var l []string
		for f := range a.installed.Files {
			l = append(l, f)
		}
		sort.Strings(l)
		g.list(side, "patched", len(l), g.n(22), -1, func(i int, r Rect) { g.label(r.Pad(g.n(6), 0), l[i], th.Text, left) })
	}

	top := b.Top(g.n(30), g.n(8))
	if g.button(top.Left(g.n(100), g.n(10)), "add mod", "Add patch", look{}) {
		g.after = append(g.after, func() {
			if l := g.pf.PickFiles("Arc patches", "*"+modExt, true); len(l) > 0 {
				g.addMods(l)
			}
		})
	}
	if g.button(top.Right(g.n(90), g.n(10)), "install", "Install", look{main: true}) {
		g.after = append(g.after, g.install)
	}
	g.label(top, "When two patches change the same value, the later one wins", th.Dim, left)
	if len(a.installed.Mods) == 0 {
		g.empty(b, "No patches yet. Add an .arcmod file, drop one here, or create one from your changes")
		return
	}
	if len(g.mods) != len(a.installed.Mods) {
		g.loadMods()
	}
	swap := func(i, k int) {
		g.after = append(g.after, func() {
			m := a.installed.Mods
			m[i], m[k] = m[k], m[i]
			g.mods[i], g.mods[k] = g.mods[k], g.mods[i]
			g.fail(a.saveMods())
		})
	}
	g.area(b, "mods", func(r Rect) int {
		from := r.Y
		r.H = 1 << 20
		for i := range a.installed.Mods {
			m, x := &a.installed.Mods[i], &g.mods[i]
			id := "mod/" + itoa(i)
			title, by, text := m.File, "", ""
			if x.mod != nil {
				title, by, text = x.mod.Name, x.mod.Version, x.mod.Description
				if x.mod.Author != "" {
					by = strings.TrimSpace(by + " by " + x.mod.Author)
				}
			}
			w := r.W - g.n(24) - g.n(28) - g.n(170)
			h := g.n(24) + g.n(22) + g.n(16)
			var lines []string
			if text != "" {
				lines = g.wrap(text, w)
				h += g.n(19) * len(lines)
			}
			var objs []string
			if x.open && x.mod != nil {
				for _, f := range x.mod.Files {
					var l []string
					for _, o := range f.Objects {
						l = append(l, o.Name)
					}
					objs = append(objs, g.wrap(f.File+": "+strings.Join(l, ", "), w)...)
				}
				h += g.n(19) * len(objs)
			}
			card := r.Top(h, g.n(8))
			g.rim(card, 8, th.Line)
			in := card.Pad(g.n(12), g.n(8))
			if on, hit := g.check(firstLine(in.Left(g.n(16), g.n(12)), g.n(24)), id, "", m.Enabled); hit {
				m.Enabled = on
				g.after = append(g.after, func() { g.fail(a.saveMods()) })
			}
			btn := firstLine(in.Right(g.n(158), g.n(12)), g.n(28))
			if g.button(btn.Right(g.n(78), g.n(8)), id+"/remove", "Remove", look{}) {
				g.after = append(g.after, func() {
					g.ask("Remove this patch?", title+" leaves the list. The game changes back with the next Install.", "Remove", func() {
						g.fail(a.RemoveMod(i))
						g.loadMods()
					})
				})
			}
			if g.button(btn.Right(g.n(32), g.n(4)), id+"/down", "", look{off: i+1 == len(a.installed.Mods), tip: "Later"}) {
				swap(i, i+1)
			}
			d := Rect{btn.X + btn.W + g.n(4), btn.Y, g.n(32), btn.H}
			g.arrow(d, true, th.Text)
			u := btn.Right(g.n(32), 0)
			if g.button(u, id+"/up", "", look{off: i == 0, tip: "Earlier"}) {
				swap(i, i-1)
			}
			g.arrow(u, false, th.Text)
			col := th.Text
			if !m.Enabled {
				col = th.Dim
			}
			head := in.Top(g.n(24), 0)
			e := g.labelIn(g.bold, head, title, col, left, 14)
			head.Left(e-head.X, g.n(10))
			g.label(head, by, th.Dim, left)
			for _, l := range lines {
				g.label(in.Top(g.n(19), 0), l, col, left)
			}
			if x.err != "" {
				g.label(in.Top(g.n(22), 0), x.err, th.Bad, left)
				continue
			}
			sign := "+  "
			if x.open {
				sign = "\u2212  "
			}
			row := in.Top(g.n(22), 0)
			g.label(row, sign+fmt.Sprintf("%d object(s) in %s", x.objects, x.files), th.Dim, left)
			if _, _, ok := g.press(id+"/open", row); ok {
				x.open = !x.open
			}
			for _, l := range objs {
				g.label(in.Top(g.n(19), 0), l, th.Dim, left)
			}
		}
		return r.Y - from
	})
}

func firstLine(r Rect, h int) Rect { return r.Top(h, 0) }

var errNoSound = errors.New("Windows has no device to play sound")
