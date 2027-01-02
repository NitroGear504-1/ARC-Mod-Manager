// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	pagePackages = iota
	pageTextures
	pageMaterials
	pageMeshes
	pageSounds
	pageFilms
	pageScripts
	pageSettings
	pageText
	pageMods
)

var pageNames = []string{"Create game patch", "Textures", "Materials", "Meshes", "Sounds", "Films", "Scripts", "Settings", "Text", "Install patches"}

type busy struct {
	mu    sync.Mutex
	text  string
	since time.Time
	snap  []uint32
}

// Gui is the window: a game, or the page to choose one.
type Gui struct {
	*UI
	app    *App
	home   bool
	page   int
	panel  *panel
	player *Player
	busy   *busy
	start  func() // The work of busy, once the window is drawn.

	mu     sync.Mutex
	posted []func()

	pk      packagePage
	assets  map[int]*assetPage
	snd     soundPage
	films   filmsPage
	film    *filmView      // The one that is shown.
	dropTo  func([]string) // Where dropped files go while a dialog wants them.
	mods    []modItem
	saveDir string

	recentQuery string
	levels      []*Package
	levelNames  []string
	renderer    meshRenderer
	gpuFailed   bool // Suppress automatic retries until the user retries or restarts.
	scenery     *MeshView
	sceneScale  float64
	sceneAxis   int
	gameValues  bool
	matchLight  bool
	sceneOpen   bool
	backdrop    *sceneImage
	viewport    previewOptions
	prefsDirty  bool
}

func NewGui(app *App, u *UI, pl *Player) *Gui {
	g := &Gui{UI: u, app: app, home: true, player: pl, assets: map[int]*assetPage{}}
	pl.volume = .8
	app.font = u.bold.f
	g.setTheme(app.cfg.Theme)
	v := app.cfg.Viewport
	g.viewport = previewOptions{light: v.Light, background: v.Background, grid: v.Grid, scale: v.Scale, metal: v.Metal, orbit: v.Orbit}
	return g
}

func (g *Gui) setTheme(n string) {
	t, ok := themes[n]
	if !ok {
		n, t = "black", themes["black"]
	}
	g.th = t
	g.app.cfg.Theme = n
}

// post runs something in the thread of the window.
func (g *Gui) post(f func()) {
	g.mu.Lock()
	g.posted = append(g.posted, f)
	g.mu.Unlock()
	g.pf.Wake()
}

// run does something that takes a while. Nobody else may use the game until then,
// so the window only shows what is going on.
func (g *Gui) run(text string, work func(say func(string)) error, done func()) {
	if g.busy != nil {
		return
	}
	b := &busy{text: text, since: time.Now()}
	g.busy = b
	say := func(s string) { b.mu.Lock(); b.text = s; b.mu.Unlock() }
	g.start = func() {
		var err error
		func() {
			defer func() {
				if x := recover(); x != nil {
					err = fmt.Errorf("something went wrong: %v", x)
				}
			}()
			err = work(say)
		}()
		g.post(func() {
			g.busy = nil
			if err != nil {
				g.fail(err)
			}
			if done != nil {
				done()
			}
		})
	}
	g.pf.Wake()
}

// launch starts what run was asked for. It must not happen while something is drawn.
func (g *Gui) launch() {
	if f := g.start; f != nil {
		g.start = nil
		go f()
	}
}

// Step handles input and draws. It tells whether the picture is new.
func (g *Gui) Step(in Input) bool {
	g.mu.Lock()
	l := g.posted
	g.posted = nil
	g.mu.Unlock()
	for _, f := range l {
		f()
	}
	if g.busy != nil {
		g.launch()
		return g.drawBusy()
	}
	if len(in.Drop) > 0 {
		g.drop(in.Drop)
	}
	if g.busy == nil {
		g.Frame(in, g.draw)
		if v := g.viewport.saved(); v != g.app.cfg.Viewport {
			g.app.cfg.Viewport = v
			g.prefsDirty = true
		}
		// A drag can produce hundreds of frames. Save once on release.
		if g.prefsDirty && !in.Held && !in.Down && g.busy == nil {
			g.prefsDirty = false
			if err := g.app.save(); err != nil {
				g.fail(fmt.Errorf("could not save workspace preferences: %w", err))
				g.again(time.Millisecond)
			}
		}
	}
	g.launch()
	if g.player.Playing() {
		g.again(33 * time.Millisecond)
	}
	return true
}

func (g *Gui) drawBusy() bool {
	b := g.busy
	t := time.Since(b.since)
	g.next = time.Now().Add(50 * time.Millisecond)
	if t < 150*time.Millisecond {
		return false
	}
	if len(b.snap) != len(g.Pix) {
		b.snap = append([]uint32(nil), g.Pix...)
	}
	copy(g.Pix, b.snap)
	g.mute, g.clip = false, Rect{0, 0, g.W, g.H}
	g.FillA(g.clip, 0, .6)
	w := min(g.n(460), g.W-g.n(20))
	r := Rect{(g.W - w) / 2, (g.H - g.n(84)) / 2, w, g.n(84)}
	g.surface(r, 10, g.th.Panel)
	g.rim(r, 10, g.th.Line2)
	b.mu.Lock()
	s := b.text
	b.mu.Unlock()
	in := r.Inset(g.n(16))
	g.label(in.Top(g.n(24), g.n(12)), s, g.th.Text, left)
	bar := in.Top(g.n(3), 0)
	g.Fill(bar, g.th.Line)
	k := t.Seconds() / 1.2
	x := int((k-float64(int(k)))*float64(bar.W+bar.W/3)) - bar.W/3
	un := g.Clip(bar)
	g.Fill(Rect{bar.X + x, bar.Y, bar.W / 3, bar.H}, g.th.Accent)
	un()
	return true
}

// leave asks what to do with a script that was not saved, before something else opens.
func (g *Gui) leave(then func()) {
	p := g.panel
	if p == nil || p.ed == nil || !p.ed.Changed() {
		then()
		return
	}
	g.show(&dialog{title: "Save the script?", w: g.n(460), h: g.n(140), draw: func(r Rect) {
		g.buttons(&r, "Cancel", g.closeDialog, "Discard", func() { g.closeDialog(); p.ed = nil; then() }, "*Save", func() {
			g.closeDialog()
			if p.saveScript() {
				p.ed = nil
				then()
			}
		})
		g.para(r, p.o.Name+" has changes that are not saved.", g.th.Text)
	}})
}

// Close is called when somebody closes the window.
func (g *Gui) Close(end func()) {
	if g.busy != nil {
		return // Never in the middle of an installation.
	}
	g.finishEdit(true)
	g.leave(end)
}

func (g *Gui) draw() {
	g.dropTo = nil
	g.Fill(Rect{0, 0, g.W, g.H}, g.th.Bg)
	if g.home {
		g.drawHome()
		return
	}
	r := Rect{0, 0, g.W, g.H}
	head := r.Top(g.n(44), 0)
	g.Fill(head, g.th.Panel2)
	in := head.Pad(g.n(14), g.n(8))
	if g.iconButton(in.Right(in.H, g.n(8)), "close game", "Close this game", g.cross) {
		g.after = append(g.after, func() {
			g.leave(func() { g.stopRenderer(); g.stopFilm(); g.panel, g.film, g.home = nil, nil, true })
		})
	}
	if in.W >= g.n(820) {
		g.logo(in.Left(in.H, g.n(10)))
	}
	t := in.Left(int(g.bold.Width("Iron Man ", g.size(16)))+1, 0)
	g.labelIn(g.bold, t, "Iron Man ", g.th.Text, left, 16)
	s := in.Left(int(g.sans.Width("(Xbox 360)", g.size(16)))+g.n(14), 0)
	g.labelIn(g.sans, s, "(Xbox 360)", g.th.Dim, left, 16)
	pages := pageNames
	if g.app.single != "" {
		pages = nil
		for i, n := range pageNames {
			if i == pagePackages {
				n = "Package"
			}
			if i != pageSounds && i != pageFilms && i != pageMods {
				pages = append(pages, n)
			}
		}
		if g.button(in.Right(g.n(116), g.n(8)), "save copy", "Save a copy", look{main: true, tip: "A new .pkg file with your changes"}) ||
			g.in.Ctrl && g.in.Key == KeyLetter && g.in.Text == "s" && len(g.dialogs) == 0 && (g.panel == nil || g.panel.ed == nil) {
			g.in.Key = KeyNone
			g.after = append(g.after, func() { g.saveCopy(g.app.packages[0]) })
		}
		if p := g.app.packages[0]; suitOf(p) >= 0 && g.button(in.Right(g.n(116), g.n(8)), "save suit", "Save as suit", look{main: true, tip: "A new suit for Iron Man Recomp"}) {
			g.after = append(g.after, func() { g.suitDialog(p) })
		}
		if n := len(g.app.edits); g.button(in.Right(g.n(150), g.n(8)), "discard", fmt.Sprintf("Discard changes (%d)", n), look{off: n == 0}) {
			g.after = append(g.after, func() {
				g.ask("Discard all changes?", fmt.Sprintf("This removes all %d changes to this package. Copies that you saved stay as they are. It cannot be undone.", n), "Discard", func() {
					g.fail(g.app.RevertAll())
					if g.panel != nil {
						g.openPanel(g.panel.p, g.panel.o, g.panel.tab)
					}
				})
			})
		}
		g.label(in, g.app.single, g.th.Dim, left)
	} else {
		g.label(in, g.app.game, g.th.Dim, left)
	}
	r.Top(g.n(7), 0)
	now := 0
	index := func(i int) int { // Of a tab among all pages.
		for k, n := range pageNames {
			if n == pages[i] {
				return k
			}
		}
		return pagePackages
	}
	for i := range pages {
		if index(i) == g.page {
			now = i
		}
	}
	if to := g.tabs(r.Top(g.n(30), 0).Pad(g.n(8), 0), "page", pages, now); to != now {
		to = index(to)
		g.after = append(g.after, func() { g.turn(to) })
	}
	r = r.Inset(g.n(10))
	switch g.page {
	case pagePackages:
		g.drawPackages(r)
	case pageSounds:
		g.drawSounds(r)
	case pageFilms:
		g.drawFilms(r)
	case pageMods:
		g.drawMods(r)
	default:
		g.drawAssets(r)
	}
}

func (g *Gui) turn(to int) {
	g.leave(func() {
		g.stopFilm()
		if g.page == pageFilms || to == pageFilms {
			g.film = nil
			g.player.Load([2][]float32{}, 1)
			g.snd.cur = nil
		}
		g.page, g.panel = to, nil
		g.focus = ""
		switch to {
		case pageMods:
			g.loadMods()
		case pagePackages:
			g.pk.filter(g)
			if g.pk.p != nil && g.pk.at != nil {
				g.openPanel(g.pk.p, g.pk.at, "")
			}
		}
	})
}

// box is a part with its own background.
func (g *Gui) box(r Rect) Rect {
	g.surface(r, 10, g.th.Panel)
	return r.Inset(g.n(8))
}

func (g *Gui) empty(r Rect, s string) {
	l := g.wrap(s, min(r.W, g.n(520)))
	y := r.Y + (r.H-g.n(20)*len(l))/2
	for i, t := range l {
		g.labelIn(g.sans, Rect{r.X, y + i*g.n(20), r.W, g.n(20)}, t, g.th.Dim, center, 14)
	}
	if g.labels != nil {
		g.labels[s] = r
	}
}

func (g *Gui) iconButton(r Rect, id, tip string, icon func(Rect, Color)) bool {
	ok := g.button(r, id, "", look{tip: tip})
	icon(r, g.th.Text)
	return ok
}

// logo draws a glowing ring.
func (g *Gui) logo(r Rect) {
	if im := arcIcon(); im != nil {
		g.Image(im, float64(r.X), float64(r.Y), float64(r.W)/float64(im.Rect.Dx()))
		return
	}
	x, y, k := float64(r.X)+float64(r.W)/2, float64(r.Y)+float64(r.H)/2, float64(r.W)/64
	g.Ring(x, y, 31*k, 31*k, 0x0b0f14)
	g.Ring(x, y, 23.5*k, 3*k, 0x6fe3ff)
	g.Ring(x, y, 17.5*k, 4.5*k, 0x4fb4cc)
	g.Ring(x, y, 7*k, 7*k, 0xe9fbff)
}

// ---- Home --------------------------------------------------------------------------------

func (g *Gui) openGame(dir string) {
	g.run("Reading the packages", func(func(string)) error { return g.app.OpenGame(dir) }, func() {
		if g.app.game != "" && strings.EqualFold(filepath.Clean(dir), g.app.game) {
			g.reset()
			g.home, g.page = false, pagePackages
			g.pk.filter(g)
		}
	})
}

// openSingle opens one package without its game.
func (g *Gui) openSingle(path string) {
	lost, ok := 0, false
	g.run("Reading "+filepath.Base(path), func(func(string)) (err error) {
		lost, err = g.app.OpenSingle(path)
		ok = err == nil
		return
	}, func() {
		if !ok {
			return
		}
		g.stopFilm()
		g.film, g.dialogs = nil, nil
		g.pk = packagePage{}
		g.reset()
		g.home, g.page = false, pagePackages
		g.pk.filter(g)
		g.pk.choosePackage(g, g.app.packages[0])
		if lost > 0 {
			g.fail(fmt.Errorf("this file is not the same as last time, so %d old change(s) were left out", lost))
		}
	})
}

func (g *Gui) openRecent(path string) {
	if isPackage(path) {
		g.openSingle(path)
	} else {
		g.openGame(path)
	}
}

// saveCopy asks where a package with its changes should go. A script that is not
// saved yet comes first, or it would be missing in the copy.
func (g *Gui) saveCopy(p *Package) {
	g.finishEdit(true)
	g.leave(func() {
		if q := g.panel; q != nil && q.ed == nil && q.o.Kind() == kScript {
			g.panel.load()
		}
		dir := g.saveDir
		if dir == "" {
			dir = filepath.Join(g.app.cfg.Working, "Packages")
			os.MkdirAll(dir, 0o755)
		}
		to := g.pf.SaveFile("Save a copy of "+p.Name, dir, p.Name)
		if to == "" {
			return
		}
		done := ""
		g.run("Saving "+filepath.Base(to), func(func(string)) (err error) { done, err = g.app.SaveCopy(p, to); return }, func() {
			if done != "" {
				g.saveDir = filepath.Dir(done)
				g.say("Saved "+done, done)
			}
		})
	})
}

// reset forgets what was made from the packages.
func (g *Gui) reset() {
	g.stopRenderer()
	g.pk = packagePage{file: g.pk.file, name: g.pk.name, typ: g.pk.typ, exact: g.pk.exact}
	g.assets = map[int]*assetPage{}
	g.snd = soundPage{langs: true}
	g.films, g.film = filmsPage{}, nil
	g.panel = nil
}

func (g *Gui) drawHome() {
	r := Rect{0, 0, g.W, g.H}
	// Keep the actions available even when the window is short or DPI is high.
	rail := r.Left(min(g.n(286), max(g.n(202), r.W/4)), 0)
	g.Fill(rail, g.th.Panel)
	g.Fill(rail.Right(1, 0), g.th.Line)
	side := rail.Inset(g.n(16))
	b := side.Top(g.n(44), g.n(18))
	g.logo(b.Left(g.n(42), g.n(10)))
	title := "ARC Mod Manager"
	if b.W < g.n(148) {
		title = "ARC"
	}
	g.labelIn(g.bold, b.Top(g.n(24), 0), title, g.th.Text, left, 16)
	g.label(b, "v"+version, g.th.Accent, left)
	theme := side.Bottom(g.n(30), g.n(12))
	compact := side.H < g.n(338)
	h := min(g.n(38), max(0, side.H/4-g.n(8)))
	if !compact {
		g.labelIn(g.bold, side.Top(g.n(22), g.n(8)), "WORKSPACE", g.th.Dim, left, 12)
	}
	if g.button(side.Top(h, g.n(8)), "set working", "Set working folder", look{left: true}) {
		g.after = append(g.after, func() {
			if p := g.pf.PickFolder("Working folder", g.app.cfg.Working); p != "" {
				if err := g.app.SetWorking(p); err != nil {
					g.fail(err)
				} else {
					g.say("The working folder is "+g.app.cfg.Working, "")
				}
			}
		})
	}
	if !compact {
		side.Top(g.n(16), 0)
		g.labelIn(g.bold, side.Top(g.n(22), g.n(8)), "OPEN", g.th.Dim, left, 12)
	}
	if g.button(side.Top(h, g.n(8)), "open game", "Open game folder", look{left: true, main: true, tip: "Choose the folder with Default.xex and IronMan.pkg"}) {
		g.after = append(g.after, func() {
			start := ""
			for _, x := range g.app.recents() {
				if !isPackage(x.Path) {
					start = x.Path
					break
				}
			}
			if p := g.pf.PickFolder("Folder with Default.xex and IronMan.pkg", start); p != "" {
				g.openGame(p)
			}
		})
	}
	if g.button(side.Top(h, g.n(8)), "open package", "Open single package", look{left: true}) {
		g.after = append(g.after, func() {
			if l := g.pf.PickFiles("Package to open", "*.pkg", false); len(l) > 0 {
				g.openSingle(l[0])
			}
		})
	}
	if g.button(side.Top(h, g.n(8)), "open film", "Open film", look{left: true, tip: "Plays a .sfd film of the game"}) {
		g.after = append(g.after, g.pickFilm)
	}
	if !compact {
		g.labelIn(g.bold, side.Bottom(g.n(26), 0), "APPEARANCE", g.th.Dim, left, 12)
	}
	names := []string{"Black theme", "Dark theme", "Light theme", "ARC theme"}
	keys := []string{"black", "dark", "light", "arc"}
	now := 0
	for i, k := range keys {
		if k == g.app.cfg.Theme {
			now = i
		}
	}
	if i := g.choose(theme, "theme", names[now], names); i >= 0 {
		g.setTheme(keys[i])
		g.app.save()
	}

	pad := min(g.n(28), r.W/24)
	r = r.Inset(pad)
	if r.H >= g.n(305) {
		folder := r.Top(g.n(84), g.n(22))
		g.surface(folder, 10, g.th.Panel)
		g.surface(folder.Left(g.n(3), 0).Pad(0, g.n(9)), 2, g.th.Accent)
		folder = folder.Pad(g.n(14), g.n(10))
		g.labelIn(g.bold, folder.Top(g.n(18), 0), "WORKING FOLDER", g.th.Accent, left, 12)
		path := folder.Top(g.n(25), 0)
		g.labelIn(g.bold, path, g.app.cfg.Working, g.th.Text, left, 14)
		g.tooltip(path, g.app.cfg.Working)
		g.label(folder, "Edits, exports, patches and original package backups", g.th.Dim, left)
	}
	head := r.Top(g.n(34), g.n(14))
	search := head.Right(min(g.n(338), head.W/2), g.n(10))
	if changed, _ := g.input(search, "find recent", &g.recentQuery, field{hint: "Search recent names or paths"}); changed {
		g.scroll["recent files"] = 0
	}
	items := g.app.recents()
	query := strings.ToLower(strings.TrimSpace(g.recentQuery))
	matches := items[:0]
	for _, x := range items {
		if strings.Contains(strings.ToLower(x.Path), query) {
			matches = append(matches, x)
		}
	}
	g.labelIn(g.bold, head, "Recent ("+itoa(len(matches))+")", g.th.Text, left, 18)
	g.surface(r, 10, g.th.Panel)
	if len(matches) == 0 {
		if query != "" {
			g.empty(r, "No matching paths. Try a shorter search.")
		} else if r.W >= g.n(520) && r.H >= g.n(250) {
			guide := r.Inset(g.n(22))
			g.labelIn(g.bold, guide.Top(g.n(28), g.n(12)), "Getting started", g.th.Text, left, 17)
			for _, action := range [][2]string{
				{"Game folder", "Choose the folder with Default.xex and IronMan.pkg to create or install patches."},
				{"Single package", "Open one .pkg file to inspect objects and save a separate copy."},
				{"Film", "Open an .sfd file to preview video and audio."},
			} {
				line := guide.Top(g.n(52), 0)
				g.labelIn(g.bold, line.Left(g.n(110), g.n(10)), action[0], g.th.Accent, left, 13)
				line.Top(g.n(7), 0)
				g.para(line, action[1], g.th.Dim)
			}
		} else {
			g.empty(r, "Open a game folder containing Default.xex and IronMan.pkg, or open a single .pkg to edit a copy.")
		}
		return
	}
	g.area(r, "recent files", func(view Rect) int {
		step := g.n(60)
		for i, x := range matches {
			row := Rect{view.X, view.Y + i*step, view.W, step}
			if row.And(r).H == 0 {
				continue
			}
			g.recentRow(row, i, x)
		}
		return len(matches) * step
	})
}

func (g *Gui) recentRow(row Rect, i int, x Recent) {
	id := "recent/" + itoa(i)
	in := row.Pad(g.n(8), g.n(4))
	del := in.Right(g.n(26), g.n(4))
	pin := in.Right(g.n(26), g.n(8))
	if g.iconButton(del.Pad(0, g.n(12)), id+"/remove", "Remove from this list", g.cross) {
		g.after = append(g.after, func() { g.setRecent(x.Path, false, true) })
		return
	}
	tip := "Pin"
	if x.Pinned {
		tip = "Unpin"
	}
	if g.iconButton(pin.Pad(0, g.n(12)), id+"/pin", tip, func(r Rect, c Color) {
		if x.Pinned {
			c = g.th.Accent
		}
		cx, cy := float64(r.X)+float64(r.W)/2, float64(r.Y)+float64(r.H)/2
		g.Ring(cx, cy-2*g.k, 3.6*g.k, map[bool]float64{true: 3.6, false: 1.4}[x.Pinned]*g.k, c)
		g.Canvas.Line(cx, cy+1.6*g.k, cx, cy+6*g.k, 1.4*g.k, c)
	}) {
		g.after = append(g.after, func() { g.setRecent(x.Path, !x.Pinned, false) })
		return
	}
	hover, _, ok := g.press(id, Rect{row.X, row.Y, pin.X - row.X, row.H})
	if hover {
		g.surface(Rect{row.X, row.Y, pin.X - row.X - g.n(4), row.H}, 8, g.th.Hover)
	}
	focus := g.canFocus(id)
	if focus {
		g.rim(row, 7, g.th.Accent)
		ok = ok || g.in.Key == KeyEnter
	}
	if ok {
		g.after = append(g.after, func() { g.openRecent(x.Path) })
	}
	g.tooltip(in, x.Path)
	in.Left(g.n(6), 0)
	if in.W > g.n(330) {
		kind := "GAME"
		if isPackage(x.Path) {
			kind = "PKG"
		}
		tag := in.Left(g.n(54), g.n(12)).Pad(0, g.n(14))
		g.surface(tag, 5, g.th.Panel2)
		g.labelIn(g.bold, tag, kind, g.th.Accent, center, 11)
	}
	if in.W > g.n(300) {
		d := time.UnixMilli(x.Time).Format("02 Jan 2006  15:04")
		g.label(in.Right(g.width(d), g.n(12)), d, g.th.Dim, left)
	}
	g.labelIn(g.bold, in.Top(in.H/2, 0), filepath.Base(x.Path), g.th.Text, left, 14)
	g.label(in, filepath.Dir(x.Path), g.th.Dim, left)
	g.Fill(row.Bottom(1, 0), g.th.Line)
}

func (g *Gui) setRecent(path string, pin, remove bool) {
	l := g.app.cfg.Recent[:0:0]
	for _, r := range g.app.cfg.Recent {
		if r.Path == path {
			if remove {
				continue
			}
			r.Pinned = pin
		}
		l = append(l, r)
	}
	g.app.cfg.Recent = l
	if pin {
		g.scroll["recent files"] = 0
	}
	g.fail(g.app.save())
}

// ---- Packages ----------------------------------------------------------------------------------

type chip struct {
	short, kind string
	color, dark Color // For dark and light themes.
}

var chips = []chip{{"Mdl", "Model", 0xff7676, 0xb02a2a}, {"Msh", "Mesh", 0xff7676, 0xb02a2a}, {"Mat", "Material", 0x8f9dff, 0x3c4bc0},
	{"Tex", "Texture", 0x7bd88f, 0x1c7c3a}, {"Lua", "Script", 0xffd479, 0x8a5a00}, {"Reg", "Registry", 0xffd479, 0x8a5a00},
	{"Ent", "Entities", 0xffd479, 0x8a5a00}, {"Txt", "StringTable", 0x6fe3ff, 0x0077a8}, {"Anm", "Animation", 0xe28bff, 0x8b2fae},
	{"Fx", "ParticleEffect", 0xe28bff, 0x8b2fae}}

type packageRow struct {
	name string
	p    *Package // Or nil, when it cannot be read.
	hits int
}

type objectRow struct {
	o     *Object
	depth int
}

type packagePage struct {
	file, name, typ string
	exact, changed  bool
	rows            []packageRow
	p               *Package
	at              *Object
	tab             int
	search          string
	kind            string
	kinds           []string
	objs            []objectRow
	open            map[int]bool
}

func (s *packagePage) filter(g *Gui) {
	s.rows = s.rows[:0:0]
	f, n, t := strings.ToLower(s.file), strings.ToLower(s.name), strings.ToLower(s.typ)
	for _, p := range g.app.packages {
		if !strings.Contains(strings.ToLower(p.Name), f) || s.changed && g.app.editsIn(p.Name) == 0 {
			continue
		}
		hits := len(p.Objects)
		if n != "" || t != "" {
			hits = 0
			for _, o := range p.Objects {
				if matches(o, n, t, s.exact) {
					hits++
				}
			}
			if hits == 0 {
				continue
			}
		}
		s.rows = append(s.rows, packageRow{p.Name, p, hits})
	}
	if n == "" && t == "" && !s.changed {
		var bad []string
		for b := range g.app.broken {
			if strings.Contains(strings.ToLower(b), f) {
				bad = append(bad, b)
			}
		}
		sort.Strings(bad)
		for _, b := range bad {
			s.rows = append(s.rows, packageRow{name: b})
		}
	}
}

func (s *packagePage) choosePackage(g *Gui, p *Package) {
	s.p, s.at, s.open, s.tab = p, nil, map[int]bool{}, 0
	s.search = s.name
	set := map[string]bool{}
	for _, o := range p.Objects {
		set[o.KindName()] = true
	}
	s.kinds = nil
	for k := range set {
		s.kinds = append(s.kinds, k)
	}
	sort.Strings(s.kinds)
	s.kind = ""
	for _, k := range s.kinds {
		if s.exact && strings.EqualFold(k, s.typ) {
			s.kind = k
		}
	}
	g.scroll["objects"] = 0
	s.fill()
}

func (s *packagePage) fill() {
	s.objs = s.objs[:0:0]
	q, flat := strings.ToLower(s.search), s.search != "" || s.kind != ""
	for _, o := range s.p.Objects {
		if flat {
			if strings.Contains(strings.ToLower(o.Name), q) && (s.kind == "" || o.KindName() == s.kind) {
				s.objs = append(s.objs, objectRow{o, 0})
			}
		} else if o.Parent < 0 {
			s.objs = append(s.objs, objectRow{o, 0})
			if s.open[o.Index] {
				for _, c := range s.p.kidsOf(o) {
					s.objs = append(s.objs, objectRow{c, 1})
				}
			}
		}
	}
}

func (s *packagePage) row() int {
	for i, x := range s.objs {
		if x.o == s.at {
			return i
		}
	}
	return -1
}

// jump shows an object in the list of its package.
func (g *Gui) jump(p *Package, o *Object) {
	g.leave(func() {
		s := &g.pk
		g.page = pagePackages
		if s.p != p {
			s.name, s.typ, s.file, s.exact, s.changed = "", "", "", false, false
			s.filter(g)
			s.choosePackage(g, p)
		}
		s.at, s.tab = o, 0
		if s.row() < 0 {
			s.search, s.kind = "", ""
			if o.Parent >= 0 {
				s.open[o.Parent] = true
			}
			s.fill()
		}
		g.scroll["objects"] = float64(max(0, s.row()-8) * g.n(21))
		g.openPanel(p, o, "")
	})
}

func (g *Gui) drawPackageList(all *Rect) {
	s, a, th := &g.pk, g.app, &g.th
	gap := g.n(8)
	one := g.splitPane(all, "files", 22, 250, 710)
	row := g.n(28)
	again := false
	c, _ := g.input(one.Top(row, gap), "find package", &s.file, field{hint: "Search package name"})
	again = again || c
	c, _ = g.input(one.Top(row, gap), "find object", &s.name, field{hint: "Search object name"})
	again = again || c
	c, _ = g.input(one.Top(row, 0), "find type", &s.typ, field{hint: "Search object type"})
	again = again || c
	line := one.Top(g.n(22), gap)
	w := line.W + 1
	for i, x := range chips {
		on := s.exact && strings.EqualFold(s.typ, x.kind)
		col := x.color
		if th.Light {
			col = x.dark
		}
		at := line.X + (w-1)*i/len(chips)
		if g.button(Rect{at, line.Y - 1, line.X + (w-1)*(i+1)/len(chips) - at + 1, line.H}, "chip/"+x.kind, x.short, look{on: on, tip: x.kind, color: col, size: 11.5}) {
			s.typ, s.exact, again = x.kind, true, true
			if on {
				s.typ, s.exact = "", false
			}
			if g.ed.id == "find type" {
				g.finishEdit(false)
				g.focus = ""
			}
		}
	}
	on, hit := g.check(one.Top(g.n(22), g.n(4)), "exact", "Exact type match", s.exact)
	s.exact, again = on, again || hit
	n := 0
	for _, p := range a.packages {
		if a.editsIn(p.Name) > 0 {
			n++
		}
	}
	on, hit = g.check(one.Top(g.n(22), gap), "changed", fmt.Sprintf("%d/%d modified packages", n, len(a.packages)), s.changed)
	s.changed, again = on, again || hit
	if again {
		s.filter(g)
		if s.p != nil && s.at == nil {
			s.choosePackage(g, s.p)
		} else if s.p != nil {
			at := s.at
			s.choosePackage(g, s.p)
			s.at = at
		}
	}
	if g.button(one.Bottom(g.n(32), gap), "create patch", fmt.Sprintf("Create game patch (%d)", len(a.edits)), look{main: true, off: len(a.edits) == 0}) {
		g.after = append(g.after, g.patchDialog)
	}
	sel := -1
	for i, x := range s.rows {
		if x.p != nil && x.p == s.p {
			sel = i
		}
	}
	if i, _ := g.list(one, "packages", len(s.rows), g.n(21), sel, func(i int, r Rect) {
		x := s.rows[i]
		in := r.Pad(g.n(6), 0)
		if x.p == nil {
			g.label(in.Right(g.width("cannot be read"), g.n(6)), "cannot be read", th.Dim, right)
			g.label(in, x.name, th.Bad, left)
			g.tooltip(r, a.broken[x.name])
			return
		}
		t := ""
		if s.name != "" || s.typ != "" {
			t = itoa(x.hits)
		}
		if _, ok := a.installed.Files[x.name]; ok {
			t = strings.TrimSpace("patched " + t)
		}
		if t != "" {
			g.label(in.Right(g.width(t), g.n(6)), t, th.Dim, right)
		}
		f := g.sans
		if a.editsIn(x.name) > 0 {
			f = g.bold
		}
		g.labelIn(f, in, x.name, th.Text, left, fontSize)
		g.tooltip(in, x.name)
	}); i >= 0 && s.rows[i].p != nil && s.rows[i].p != s.p {
		p := s.rows[i].p
		g.after = append(g.after, func() { g.leave(func() { g.panel = nil; s.choosePackage(g, p) }) })
	}

}

func (g *Gui) drawPackages(r Rect) {
	s, a, th := &g.pk, g.app, &g.th
	gap := g.n(8)
	var two Rect
	if a.single == "" {
		g.drawPackageList(&r)
		two = g.splitPane(&r, "object list", 33, 250, 450)
	} else {
		two = g.splitPane(&r, "single list", 29, 250, 450)
	}
	if s.p == nil {
		g.empty(two, "Select a package")
	} else {
		if p := s.p; a.single == "" && suitOf(p) >= 0 && g.button(two.Bottom(g.n(32), gap), "save suit", "Save as suit", look{tip: "A new suit for Iron Man Recomp, with your changes"}) {
			g.after = append(g.after, func() { g.suitDialog(p) })
		}
		if a.single == "" && g.button(two.Bottom(g.n(32), gap), "save copy", "Save a copy of this package", look{tip: "A new .pkg file with your changes to it"}) {
			p := s.p
			g.after = append(g.after, func() { g.saveCopy(p) })
		}
		t := two.Top(g.n(32), gap)
		g.rim(t, 6, th.Line2)
		t = t.Pad(g.n(8), 0)
		z := sizeText(s.p.FileSize)
		g.labelIn(g.sans, t.Right(g.width(z), g.n(8)), z, th.Dim, right, 12)
		g.labelIn(g.sans, t, s.p.Name, th.Text, left, 14)
		g.tooltip(t, s.p.Name)
		names := []string{fmt.Sprintf("Objects (%d)", len(s.p.Objects)), fmt.Sprintf("Imports (%d)", len(s.p.Imports)),
			fmt.Sprintf("Sections (%d)", len(s.p.Sections))}
		if g.width(strings.Join(names, ""))+g.n(20) > two.W {
			names = []string{"Objects", "Imports", "Sections"}
		}
		s.tab = g.tabs(two.Top(g.n(30), gap), "package", names, s.tab)
		switch s.tab {
		case 0:
			g.drawObjects(two)
		case 1:
			g.list(two, "imports", len(s.p.Imports), g.n(21), -1, func(i int, r Rect) {
				g.label(r.Pad(g.n(6), 0), s.p.Imports[i], th.Text, left)
			})
		case 2:
			g.drawSections(two)
		}
	}
	three := g.box(r)
	if g.panel == nil {
		g.empty(three, "Select an object")
	} else {
		g.panel.draw(three)
	}
}

func (g *Gui) drawObjects(r Rect) {
	s, th := &g.pk, &g.th
	if c, _ := g.input(r.Top(g.n(28), g.n(8)), "search objects", &s.search, field{hint: "Search object name"}); c {
		s.fill()
	}
	name := s.kind
	if name == "" {
		name = "All types"
	}
	if i := g.choose(r.Top(g.n(28), g.n(8)), "kind", name, append([]string{"All types"}, s.kinds...)); i >= 0 {
		s.kind = ""
		if i > 0 {
			s.kind = s.kinds[i-1]
		}
		s.fill()
	}
	flat := s.search != "" || s.kind != ""
	if i, _ := g.list(r, "objects", len(s.objs), g.n(21), s.row(), func(i int, r Rect) {
		x := s.objs[i]
		in := r.Pad(g.n(4), 0)
		in.Left(x.depth*g.n(16), 0)
		box := in.Left(g.n(16), g.n(4))
		if !flat && x.depth == 0 && len(s.p.kidsOf(x.o)) > 0 {
			sign := "+"
			if s.open[x.o.Index] {
				sign = "\u2212"
			}
			g.label(box, sign, th.Dim, center)
			if _, _, ok := g.press("open/"+itoa(x.o.Index), box); ok {
				s.open[x.o.Index] = !s.open[x.o.Index]
				g.after = append(g.after, s.fill)
			}
		}
		g.nameKind(in, x.o, g.app.edited(s.p, x.o))
		g.tooltip(r, fmt.Sprintf("%s\n%s, %s", x.o.Name, x.o.KindName(), sizeText(x.o.Size)))
	}); i >= 0 && s.objs[i].o != s.at {
		o := s.objs[i].o
		g.after = append(g.after, func() { g.leave(func() { s.at = o; g.openPanel(s.p, o, "") }) })
	}
}

// nameKind writes the name of an object and then its kind.
func (g *Gui) nameKind(r Rect, o *Object, edited bool) {
	f := g.sans
	if edited {
		f = g.bold
	}
	k := o.KindName()
	n := o.Name
	if n == "" {
		n = "(no name)"
	}
	size := g.size(fontSize)
	w := int(f.Width(n, size)) + 1
	if w+g.width(k)+g.n(8) > r.W {
		g.labelIn(f, r, n, g.th.Text, left, fontSize)
		return
	}
	g.labelIn(f, r.Left(max(w, r.W/3), g.n(8)), n, g.th.Text, left, fontSize)
	g.labelIn(g.sans, r, k, mixColor(g.th.Panel, g.th.Dim, .8), left, 12)
}

func (g *Gui) drawSections(r Rect) {
	p, th := g.pk.p, &g.th
	cols := []int{36, 58, 78, 100}
	row := func(r Rect, col Color, t ...string) {
		at := 0
		for i, s := range t {
			g.label(Rect{r.X + r.W*at/100 + g.n(6), r.Y, r.W*(cols[i]-at)/100 - g.n(8), r.H}, s, col, left)
			at = cols[i]
		}
	}
	row(r.Top(g.n(24), 0), th.Dim, "Content", "Place", "Size", "In the file")
	g.list(r, "sections", len(p.Sections), g.n(24), -1, func(i int, r Rect) {
		x := p.Sections[i]
		n := 0
		for _, o := range p.Objects {
			if o.Sec == i {
				n++
			}
		}
		what := "Build information"
		switch {
		case n > 0:
			what = fmt.Sprintf("Objects (%d)", n)
		case i == 0:
			what = "Names"
		case i == 1:
			what = "Imports"
		case x.Words[3] == 1:
			what = "Table"
		}
		z := "as it is"
		if x.Zip() != 0 {
			z = sizeText(x.Zip()) + ", zlib"
		}
		row(r, th.Text, what, fmt.Sprintf("0x%X", x.Off()), sizeText(x.Size()), z)
	})
}

// ---- All objects of a kind ------------------------------------------------------------------------

type assetKind struct {
	kinds   []int
	word    string
	formats []string
}

var assetKinds = map[int]assetKind{
	pageTextures: {[]int{kTexture}, "textures", []string{"png", "dds"}}, pageMaterials: {[]int{kMaterial}, "materials", nil},
	pageMeshes: {[]int{kModel}, "models", []string{"glb", "obj"}}, pageScripts: {[]int{kScript}, "scripts", []string{"lua"}},
	pageSettings: {[]int{kRegistry, kEntities, kClasses}, "settings", []string{"bin"}}, pageText: {[]int{kStrings}, "text tables", []string{"bin"}},
}

type assetPage struct {
	all, rows []Asset
	sel       map[Asset]bool
	q         string
	pkg       *Package
	pkgs      []*Package
	hide      bool
	at        Asset
}

func (g *Gui) assetPage(n int) *assetPage {
	s := g.assets[n]
	if s != nil {
		return s
	}
	s = &assetPage{sel: map[Asset]bool{}, hide: true}
	g.assets[n] = s
	want := map[int]bool{}
	for _, k := range assetKinds[n].kinds {
		want[k] = true
	}
	for _, p := range g.app.packages {
		had := len(s.all)
		for _, o := range p.Objects {
			if want[o.Kind()] {
				s.all = append(s.all, Asset{p, o})
			}
		}
		if len(s.all) > had {
			s.pkgs = append(s.pkgs, p)
		}
	}
	s.fill(n)
	return s
}

func (s *assetPage) fill(n int) {
	s.rows = s.rows[:0:0]
	q := strings.ToLower(s.q)
	for _, x := range s.all {
		if s.pkg != nil && x.P != s.pkg || !strings.Contains(strings.ToLower(x.O.Name), q) ||
			n == pageTextures && s.hide && strings.HasSuffix(x.O.Name, "-DirectLight") {
			continue
		}
		s.rows = append(s.rows, x)
	}
}

func (g *Gui) assetBrowser(r *Rect, id string) Rect {
	auto := 36
	switch g.page {
	case pageMeshes:
		auto = 30
	case pageMaterials:
		auto = 40
	}
	return g.splitPane(r, id, auto, 322, 480)
}

// splitPane takes the left panel from r. Save only deliberate changes, so a
// temporary resize or DPI clamp does not overwrite the user's preferred width.
func (g *Gui) splitPane(r *Rect, id string, auto, leftMin, rightMin int) Rect {
	key := id
	if k, ok := assetKinds[g.page]; ok {
		key = k.word
	}
	fraction := g.app.cfg.Widths[key]
	gap := g.n(10)
	room := max(1, r.W-gap)
	lo := min(g.n(leftMin), room/2)
	hi := max(lo, room-g.n(rightMin))
	width := func() int {
		w := room * auto / 100
		if fraction > 0 {
			w = int(float64(room) * fraction + .5)
		}
		return max(lo, min(hi, w))
	}
	w := width()
	grip := Rect{r.X + w, r.Y, gap, r.H}
	hover, held, _ := g.press(id+"/split", grip)
	if hover || held {
		g.cursor = CursorResizeX
		g.tooltip(grip, "Drag to resize. Double-click to reset this divider.")
	}
	if held && g.in.Down {
		g.drag[0] = float64(g.in.X - grip.X)
		if g.in.Double {
			fraction = 0
			g.drag[0] = -1
		}
	} else if held && g.drag[0] >= 0 && (g.in.Held || g.in.Up) && g.in.X != -10000 {
		at := g.in.X - r.X - int(g.drag[0])
		if at != w {
			fraction = float64(max(lo, min(hi, at))) / float64(room)
		}
	}
	if fraction != g.app.cfg.Widths[key] {
		if fraction == 0 {
			delete(g.app.cfg.Widths, key)
		} else {
			if g.app.cfg.Widths == nil {
				g.app.cfg.Widths = make(map[string]float64)
			}
			g.app.cfg.Widths[key] = fraction
		}
		g.prefsDirty = true
	}
	w = width()
	grip.X = r.X + w
	line := grip.Pad((gap-g.n(2))/2, 0)
	if hover || held {
		g.Fill(line, g.th.Accent)
	} else {
		g.surface(line.Pad(0, max(0, (line.H-g.n(42))/2)), 2, g.th.Dim)
	}
	return g.box(r.Left(w, gap))
}

func (g *Gui) drawAssets(r Rect) {
	s, k, th := g.assetPage(g.page), assetKinds[g.page], &g.th
	id := "assets" + itoa(g.page)
	l := g.assetBrowser(&r, id)
	top := l.Top(g.n(28), g.n(8))
	names := []string{"All packages"}
	now := names[0]
	for _, p := range s.pkgs {
		names = append(names, p.Name)
		if p == s.pkg {
			now = p.Name
		}
	}
	if i := g.choose(top.Right(min(g.n(180), top.W*44/100), g.n(8)), id+"/package", now, names); i >= 0 {
		s.pkg = nil
		if i > 0 {
			s.pkg = s.pkgs[i-1]
		}
		g.scroll[id] = 0
		s.fill(g.page)
	}
	if c, _ := g.input(top, id+"/search", &s.q, field{hint: "Search " + k.word}); c {
		g.scroll[id] = 0
		s.fill(g.page)
	}
	if g.page == pageTextures {
		on, hit := g.check(l.Top(g.n(22), g.n(6)), "light maps", "Hide baked light maps", s.hide)
		if s.hide = on; hit {
			g.scroll[id] = 0
			s.fill(g.page)
		}
	}
	var low Rect
	if len(k.formats) > 0 {
		low = l.Bottom(g.n(30), g.n(8))
	}
	for i := len(k.formats) - 1; i >= 0; i-- {
		f := k.formats[i]
		t := "Export " + strings.ToUpper(f)
		if f == "bin" {
			t = "Export raw"
		}
		if g.button(low.Right(g.width(t)+g.n(20), g.n(6)), id+"/"+f, t, look{off: len(s.sel) == 0}) {
			g.after = append(g.after, func() { g.exportMany(s, f) })
		}
	}
	if len(k.formats) > 0 && g.button(low.Right(g.width("Select all")+g.n(20), g.n(8)), id+"/all", "Select all", look{}) {
		all := true
		for _, x := range s.rows {
			all = all && s.sel[x]
		}
		for _, x := range s.rows {
			if all {
				delete(s.sel, x)
			} else {
				s.sel[x] = true
			}
		}
	}
	// Keep the count visible even when the export buttons use the full width.
	head := l.Top(g.n(26), 0)
	if len(s.sel) > 0 {
		total := fmt.Sprintf("%d selected", len(s.sel))
		g.label(head.Right(g.width(total)+g.n(4), g.n(6)), total, th.Accent, right)
	}
	word := k.word
	if len(s.rows) == 1 && g.page != pageSettings {
		word = strings.TrimSuffix(word, "s")
	}
	g.labelIn(g.bold, head, fmt.Sprintf("%d %s", len(s.rows), word), th.Text, left, 13)
	sel := -1
	for i, x := range s.rows {
		if x == s.at {
			sel = i
			break
		}
	}
	showPackage := s.pkg == nil && len(s.pkgs) > 1
	stack := showPackage && g.page == pageMaterials
	height := g.n(23)
	if stack {
		height = g.n(42)
	}
	if len(s.rows) == 0 {
		g.empty(l, "No matches. Check the search and package filter.")
	}
	if i, _ := g.list(l, id, len(s.rows), height, sel, func(i int, r Rect) {
		x := s.rows[i]
		if i == sel {
			marker := r
			g.Fill(marker.Left(g.n(3), 0), th.Accent)
		}
		in := r.Pad(g.n(6), 0)
		if len(k.formats) > 0 {
			box := in.Left(g.n(15), g.n(8))
			if on, hit := g.check(box, id+"/check/"+itoa(i), "", s.sel[x]); hit {
				if on {
					s.sel[x] = true
				} else {
					delete(s.sel, x)
				}
			}
		}
		if showPackage {
			n := strings.TrimSuffix(x.P.Name, filepath.Ext(x.P.Name))
			if stack {
				sub := in.Bottom(g.n(19), 0)
				g.labelIn(g.sans, sub, n, th.Dim, left, 12)
			} else {
				source := in.Right(min(g.n(132), in.W/3), g.n(8))
				g.labelIn(g.sans, source, n, th.Dim, right, 12)
			}
		}
		if g.page == pageSettings {
			g.nameKind(in, x.O, g.app.edited(x.P, x.O))
		} else {
			f := g.sans
			if g.app.edited(x.P, x.O) {
				f = g.bold
			}
			g.labelIn(f, in, x.O.Name, th.Text, left, fontSize)
		}
		g.tooltip(r, x.O.Name+"\n"+x.O.KindName()+" · "+x.P.Name)
	}); i >= 0 && s.rows[i] != s.at {
		x := s.rows[i]
		g.after = append(g.after, func() { g.leave(func() { s.at = x; g.openPanel(x.P, x.O, "") }) })
	}
	b := g.box(r)
	if g.panel == nil {
		if s.at.O != nil {
			g.after = append(g.after, func() {
				if g.panel == nil {
					g.openPanel(s.at.P, s.at.O, "")
				}
			})
		}
		g.empty(b, "Select an item in "+pageNames[g.page]+" to inspect it.")
	} else {
		g.panel.draw(b)
	}
}

func (g *Gui) exportMany(s *assetPage, f string) {
	var l []Asset
	for _, x := range s.all {
		if s.sel[x] {
			l = append(l, x)
		}
	}
	var rep *Report
	g.run("Exporting", func(say func(string)) error { rep = g.app.ExportMany(l, f, say); return nil }, func() { g.report("Export", rep) })
}

// report shows what came out of something.
func (g *Gui) report(title string, rep *Report) {
	if rep == nil {
		return
	}
	g.scroll["report"] = 0
	g.show(&dialog{title: title, w: g.n(720), h: g.n(420), draw: func(r Rect) {
		g.buttons(&r, "*Close", g.closeDialog)
		g.area(r, "report", func(r Rect) int {
			y := r.Y
			for _, s := range rep.Warn {
				r.Y += g.para(r, s, g.th.Warn) + g.n(6)
			}
			for _, s := range rep.Lines {
				r.Y += g.para(r, s, g.th.Text) + g.n(6)
			}
			return r.Y - y
		})
	}})
}

// drop takes files that were dropped on the window.
func (g *Gui) drop(files []string) {
	if len(g.dialogs) > 0 && g.dropTo != nil {
		g.dropTo(files)
		return
	}
	if len(g.dialogs) == 0 && hasExt(files[0], ".sfd") {
		g.filmDialog(files[0])
		return
	}
	if len(g.dialogs) == 0 && isPackage(files[0]) {
		g.leave(func() { g.openSingle(files[0]) })
		return
	}
	if g.home || len(g.dialogs) > 0 {
		return
	}
	var mods []string
	for _, f := range files {
		if strings.EqualFold(filepath.Ext(f), modExt) {
			mods = append(mods, f)
		}
	}
	switch {
	case len(mods) > 0:
		g.addMods(mods)
	case g.page == pageSounds:
		if g.snd.cur != nil {
			g.replaceSound(files[0])
		}
	case g.panel != nil:
		g.panel.bring(files[0])
	}
}

func readSmall(path string) ([]byte, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if st.Size() > 512<<20 {
		return nil, fmt.Errorf("%s is too large", filepath.Base(path))
	}
	return os.ReadFile(path)
}
