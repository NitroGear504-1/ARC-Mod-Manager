// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"math"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// parallel shares lines of work between the processors.
func parallel(n int, f func(from, to int)) {
	k := min(runtime.NumCPU(), 8)
	if n < 32 || k < 2 {
		f(0, n)
		return
	}
	var wg sync.WaitGroup
	for i := 0; i < k; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); f(n*i/k, n*(i+1)/k) }()
	}
	wg.Wait()
}

type Key int

const (
	KeyNone Key = iota
	KeyLeft
	KeyRight
	KeyUp
	KeyDown
	KeyHome
	KeyEnd
	KeyPageUp
	KeyPageDown
	KeyEnter
	KeyEscape
	KeyTab
	KeyBack
	KeyDelete
	KeyLetter // With Ctrl, the letter is in Text.
)

type Cursor int

const (
	CursorArrow Cursor = iota
	CursorText
	CursorHand
	CursorResizeX
)

// Input is what happened since the last picture.
type Input struct {
	X, Y                   int
	Down, Up, Double, Held bool
	Right                  bool // The button that is held is the right one.
	Wheel                  float64
	Key                    Key
	Text                   string
	Shift, Ctrl            bool
	Drop                   []string
}

type Theme struct {
	Bg, Panel, Panel2, Line, Line2, Text, Dim, Sel, Hover, Accent, Warn, Bad, Field Color
	Light                                                                           bool
}

var themes = map[string]Theme{
	"arc":   {0x080f18, 0x101d2b, 0x172a3d, 0x253b50, 0x39576e, 0xf0f7fc, 0xa2b9cb, 0x18415a, 0x1a3146, 0x66e4ff, 0xffc36b, 0xff8282, 0x0b1521, false},
	"black": {0x000000, 0x0c0c0c, 0x161616, 0x2b2b2b, 0x4a4a4a, 0xffffff, 0x8f8f8f, 0x3a3a3a, 0x1c1c1c, 0x6fe3ff, 0xffb454, 0xff6b6b, 0x000000, false},
	"dark":  {0x1b1d21, 0x23262b, 0x2b2f35, 0x3a3f47, 0x565d68, 0xeceff4, 0x9aa3af, 0x3d4653, 0x2f343c, 0x6fe3ff, 0xffb454, 0xff6b6b, 0x17191d, false},
	"light": {0xf3f4f6, 0xffffff, 0xe9ebef, 0xd0d4da, 0xa3aab5, 0x15181d, 0x5e6673, 0xcfe3f5, 0xe6ebf1, 0x0077a8, 0xa65b00, 0xc02626, 0xffffff, true},
}

// Platform is everything the interface needs from the system.
type Platform interface {
	Wake()
	Clipboard() string
	SetClipboard(string)
	PickFolder(title, start string) string
	SaveFile(title, folder, name string) string
	PickFiles(title, pattern string, many bool) []string
	Reveal(path string) error
}

// editState is the text field that has the focus.
type editState struct {
	id, text, was string
	caret, mark   int // In bytes.
	scroll        float64
	commit        func(string)
	undo          []string
}

type menuState struct {
	id    string
	r     Rect
	items []string
	at    int
}

type toast struct {
	text, path string
	bad        bool
	until      time.Time
}

type dialog struct {
	title string
	w, h  int
	draw  func(r Rect)
	done  func() // When it is closed without an answer.
}

// UI draws and handles the parts of the window. Everything is described anew for
// every picture, and only what has to be remembered is kept here.
type UI struct {
	*Canvas
	pf            Platform
	sans, bold    *Face
	mono          *Face
	k             float64 // Size of everything, 1 at 96 dpi.
	th            Theme
	in            Input
	layer         int
	active, focus string
	order         []string // What the tab key goes through.
	cursor        Cursor
	scroll        map[string]float64
	ed            editState
	menu          *menuState
	picked        map[string]int
	dialogs       []*dialog
	toasts        []toast
	toastAt       []Rect // Where they are.
	lift          int    // How far up they start, to keep buttons free.
	after         []func()
	next          time.Time // When to draw again without a reason.
	tip, tipAt    string
	tipSince      time.Time
	tipBy         Rect
	drag          [2]float64
	seen          map[string]Rect // Every part with a name, for tests.
	labels        map[string]Rect
}

func NewUI(pf Platform, sans, bold, mono *Font) *UI {
	return &UI{Canvas: NewCanvas(1, 1), pf: pf, sans: newFace(sans), bold: newFace(bold), mono: newFace(mono), k: 1,
		th: themes["black"], scroll: map[string]float64{}, picked: map[string]int{}}
}

func (u *UI) n(v int) int { return int(math.Round(float64(v) * u.k)) }

func (u *UI) size(v float64) float32 { return float32(math.Round(v*u.k*4) / 4) }

func (u *UI) again(d time.Duration) {
	if t := time.Now().Add(d); u.next.IsZero() || t.Before(u.next) {
		u.next = t
	}
}

// top is the layer that takes input: a menu, or the last dialog, or the window.
func (u *UI) top() int {
	n := len(u.dialogs)
	if u.menu != nil {
		n++
	}
	return n
}

func (u *UI) live() bool { return u.layer == u.top() }

func (u *UI) over(r Rect) bool { return u.live() && r.And(u.clip).Has(u.in.X, u.in.Y) }

func (u *UI) note(id string, r Rect) {
	if u.seen != nil && u.live() {
		if v := r.And(u.clip); v.W > 0 && v.H > 0 {
			u.seen[id] = v
		}
	}
}

// press handles something that can be clicked.
func (u *UI) press(id string, r Rect) (hover, held, clicked bool) {
	u.note(id, r)
	hover = u.over(r) && (u.active == "" || u.active == id)
	if hover && u.in.Down && !u.in.Right {
		u.active = id
	}
	held = u.active == id
	clicked = held && u.in.Up && u.over(r)
	return
}

func (u *UI) canFocus(id string) bool {
	if u.live() {
		u.order = append(u.order, id)
	}
	return u.focus == id && u.live()
}

func (u *UI) setFocus(id string) {
	if u.focus == id {
		return
	}
	u.finishEdit(true)
	u.focus = id
}

// finishEdit ends typing in a field, and hands over what was typed.
func (u *UI) finishEdit(keep bool) {
	e := u.ed
	u.ed = editState{}
	if e.id != "" && keep && e.commit != nil && e.text != e.was {
		e.commit(e.text)
	}
}

func (u *UI) tooltip(r Rect, text string) {
	if text != "" && u.over(r) && u.active == "" {
		u.tip, u.tipBy = text, r
	}
}

// ---- Text ---------------------------------------------------------------------------------

const (
	fontSize = 13.0
	left     = -1
	center   = 0
	right    = 1
)

func (u *UI) baseline(f *Face, r Rect, size float32) int {
	h := (f.f.ascent + f.f.descent) / f.f.units * float64(size)
	return r.Y + int(math.Round((float64(r.H)-h)/2+f.f.ascent/f.f.units*float64(size)))
}

// fit shortens a text so that it has room.
func fit(f *Face, s string, size float32, w float64) string {
	if f.Width(s, size) <= w {
		return s
	}
	w -= f.Width("\u2026", size)
	for i, r := range s {
		if w -= f.step(r, size); w < 0 {
			return s[:i] + "\u2026"
		}
	}
	return s
}

func (u *UI) label(r Rect, s string, col Color, align int) int {
	return u.labelIn(u.sans, r, s, col, align, fontSize)
}

func (u *UI) labelIn(f *Face, r Rect, s string, col Color, align int, pt float64) int {
	size := u.size(pt)
	if u.labels != nil && s != "" && u.live() {
		if v := r.And(u.clip); v.W > 0 && v.H > 0 {
			u.labels[s] = r
		}
	}
	if u.mute {
		return r.X
	}
	t := fit(f, s, size, float64(r.W))
	x := float64(r.X)
	if align != left {
		w := f.Width(t, size)
		if align == center {
			x += (float64(r.W) - w) / 2
		} else {
			x += float64(r.W) - w
		}
	}
	return int(math.Ceil(u.Text(f, t, math.Round(x), u.baseline(f, r, size), size, col)))
}

func (u *UI) width(s string) int { return int(math.Ceil(u.sans.Width(s, u.size(fontSize)))) }

// wrap breaks a text into lines.
func (u *UI) wrap(s string, w int) []string {
	size := u.size(fontSize)
	var out []string
	for _, par := range strings.Split(s, "\n") {
		line := ""
		for _, word := range strings.Split(par, " ") {
			// A long path has no spaces and breaks anywhere.
			for u.sans.Width(word, size) > float64(w) && len(word) > 1 {
				cut := fit(u.sans, word, size, float64(w))
				cut = strings.TrimSuffix(cut, "\u2026")
				if cut == "" {
					break
				}
				if line != "" {
					out = append(out, line)
					line = ""
				}
				out = append(out, cut)
				word = word[len(cut):]
			}
			try := word
			if line != "" {
				try = line + " " + word
			}
			if line != "" && u.sans.Width(try, size) > float64(w) {
				out = append(out, line)
				try = word
			}
			line = try
		}
		out = append(out, line)
	}
	return out
}

// para writes a text over several lines and tells how high it is.
func (u *UI) para(r Rect, s string, col Color) int {
	h := u.n(19)
	l := u.wrap(s, r.W)
	for i, t := range l {
		u.label(Rect{r.X, r.Y + i*h, r.W + u.n(4), h}, t, col, left)
	}
	if u.labels != nil && u.live() {
		u.labels[s] = Rect{r.X, r.Y, r.W, h * len(l)}
	}
	return h * len(l)
}

// ---- Buttons --------------------------------------------------------------------------------

type look struct {
	main, off, on, plain, left, down bool
	tip                              string
	color                            Color
	size                             float64
}

func (u *UI) button(r Rect, id, text string, l look) bool {
	th := &u.th
	if l.off {
		u.note(id, r)
		if !l.plain {
			u.surface(r, 6, th.Panel2)
			u.rim(r, 6, mixColor(th.Panel2, th.Line2, .5))
		}
		u.label(r.Pad(u.n(8), 0), text, mixColor(th.Panel2, th.Dim, .7), center)
		return false
	}
	hover, held, clicked := u.press(id, r)
	focus := u.canFocus(id)
	if focus && (u.in.Key == KeyEnter || u.in.Text == " ") {
		clicked = true
		u.in.Key, u.in.Text = KeyNone, ""
	}
	bg, edge, col := th.Panel2, th.Line2, th.Text
	if l.plain {
		bg, edge = th.Panel, th.Panel
	}
	if hover || l.on {
		bg = th.Sel
	}
	if held && hover {
		bg = mixColor(th.Sel, th.Line2, .5)
	}
	if l.main {
		edge, col = th.Accent, th.Accent
	}
	if l.on && !l.plain {
		edge = th.Accent
	}
	if focus {
		edge = th.Accent
	}
	if l.color != 0 {
		col = l.color
	}
	if !l.plain || hover || l.on || focus {
		u.surface(r, 6, bg)
		u.rim(r, 6, edge)
	}
	pad := u.n(8)
	if l.size != 0 && l.size < fontSize {
		pad = u.n(1)
	}
	t := r.Pad(pad, 0)
	if l.down {
		a := t.Right(u.n(10), u.n(4))
		u.arrow(a, true, col)
	}
	al := center
	if l.left {
		al = left
	}
	if l.size == 0 {
		l.size = fontSize
	}
	face := u.sans
	if l.left && !l.down {
		switch id {
		case "open game", "open film", "open package", "set working":
			if l.main && u.bold.Width(text, u.size(l.size)) <= float64(t.W) {
				face = u.bold
			}
			if face.Width(text, u.size(l.size)) <= float64(t.W-u.n(26)) {
				u.symbol(t.Left(u.n(16), u.n(10)), id, col)
			}
		}
	}
	u.labelIn(face, t, text, col, al, l.size)
	u.tooltip(r, l.tip)
	return clicked
}

// arrow draws a small arrow head.
func (u *UI) arrow(r Rect, down bool, col Color) {
	x, y, s := float64(r.X)+float64(r.W)/2, float64(r.Y)+float64(r.H)/2, 3.5*u.k
	if down {
		u.Canvas.Line(x-s, y-s/2, x, y+s/2, 1.4*u.k, col)
		u.Canvas.Line(x, y+s/2, x+s, y-s/2, 1.4*u.k, col)
	} else {
		u.Canvas.Line(x-s, y+s/2, x, y-s/2, 1.4*u.k, col)
		u.Canvas.Line(x, y-s/2, x+s, y+s/2, 1.4*u.k, col)
	}
}

func (u *UI) cross(r Rect, col Color) {
	x, y, s := float64(r.X)+float64(r.W)/2, float64(r.Y)+float64(r.H)/2, 4*u.k
	u.Canvas.Line(x-s, y-s, x+s, y+s, 1.4*u.k, col)
	u.Canvas.Line(x-s, y+s, x+s, y-s, 1.4*u.k, col)
}

func (u *UI) check(r Rect, id, text string, on bool) (bool, bool) {
	_, _, clicked := u.press(id, r)
	focus := u.canFocus(id)
	if focus && (u.in.Text == " " || u.in.Key == KeyEnter) {
		clicked = true
		u.in.Key, u.in.Text = KeyNone, ""
	}
	if clicked {
		on = !on
	}
	s := u.n(15)
	b := Rect{r.X, r.Y + (r.H-s)/2, s, s}
	edge := u.th.Line2
	if focus || u.over(r) {
		edge = u.th.Accent
	}
	if on {
		u.surface(b, 3, u.th.Accent)
		x, y, z := float64(b.X), float64(b.Y), float64(s)
		c := Color(0)
		if u.th.Light {
			c = 0xffffff
		}
		u.Canvas.Line(x+z*.24, y+z*.52, x+z*.43, y+z*.72, 1.8*u.k, c)
		u.Canvas.Line(x+z*.43, y+z*.72, x+z*.78, y+z*.28, 1.8*u.k, c)
	} else {
		u.surface(b, 3, u.th.Field)
		u.rim(b, 3, edge)
	}
	if text != "" {
		u.label(Rect{b.X + s + u.n(8), r.Y, r.W - s - u.n(8), r.H}, text, u.th.Text, left)
	}
	return on, clicked
}

// seg is a row of buttons of which one is on.
func (u *UI) seg(r Rect, id string, items []string, now int) (int, int) {
	x := r.X
	for i, s := range items {
		w := u.width(s) + u.n(20)
		if u.button(Rect{x, r.Y, w, r.H}, id+"/"+s, s, look{on: i == now}) {
			now = i
		}
		x += w - 1
	}
	return now, x + 1 - r.X
}

// tabs is a row of tabs.
func (u *UI) tabs(r Rect, id string, items []string, now int) int {
	u.Fill(Rect{r.X, r.Y + r.H - 1, r.W, 1}, u.th.Line)
	x := r.X
	page := id == "page"
	widths, pt, icons := u.tabLayout(items, r.W, page)
	for i, s := range items {
		w := widths[i]
		t := Rect{x, r.Y + u.n(3), w, r.H - u.n(3)}
		if page {
			t = Rect{x, r.Y, w, r.H}
		}
		if i == now {
			t.Y, t.H = r.Y, r.H
			u.surface(t, 5, u.th.Panel2)
		}
		hover, _, clicked := u.press(id+"/"+s, t)
		focus := u.canFocus(id + "/" + s)
		if clicked || focus && u.in.Key == KeyEnter {
			now = i
		}
		if hover && i != now {
			u.surface(t, 5, u.th.Hover)
		}
		col := u.th.Text
		if i == now {
			col = u.th.Accent
			bar := t
			u.Fill(bar.Bottom(u.n(2), 0), col)
		}
		if focus {
			u.rim(t, 5, u.th.Accent)
		}
		face := u.sans
		if page && i == now {
			face = u.bold
		}
		if icons {
			t = t.Pad(u.n(7), 0)
			u.symbol(t.Left(u.n(16), u.n(6)), s, col)
			u.labelIn(face, t, s, col, left, pt)
		} else {
			u.labelIn(face, t, s, col, center, pt)
		}
		x += w
		if !page {
			x--
		}
	}
	return now
}

// choose is a button that opens a list. It gives the item somebody picked, or -1.
func (u *UI) choose(r Rect, id, text string, items []string) int {
	if u.button(r, id, text, look{left: true, down: true}) {
		h := u.n(24)*len(items) + 2
		w := r.W
		for _, s := range items {
			w = max(w, u.width(s)+u.n(24))
		}
		m := Rect{r.X, r.Y + r.H, w, min(h, u.n(500))}
		if m.Y+m.H > u.H {
			m.Y = max(0, min(r.Y-m.H, u.H-m.H))
		}
		m.X = max(0, min(m.X, u.W-m.W))
		u.menu = &menuState{id: id, r: m, items: items, at: -1}
		u.scroll["menu"] = 0
	}
	if i, ok := u.picked[id]; ok {
		delete(u.picked, id)
		return i
	}
	return -1
}

func (u *UI) drawMenu() {
	m := u.menu
	if m == nil {
		return
	}
	u.layer = u.top()
	pick := -1
	switch u.in.Key {
	case KeyEscape:
		u.menu = nil
	case KeyDown:
		m.at = min(m.at+1, len(m.items)-1)
	case KeyUp:
		m.at = max(m.at-1, 0)
	case KeyEnter:
		pick = m.at
	}
	u.in.Key = KeyNone
	if u.in.Down && !m.r.Has(u.in.X, u.in.Y) {
		u.menu = nil
		u.in.Down = false
		return
	}
	u.surface(m.r, 6, u.th.Panel)
	u.rim(m.r, 6, u.th.Line2)
	if c, _ := u.list(m.r, "menu", len(m.items), u.n(24), m.at, func(i int, r Rect) {
		u.label(r.Pad(u.n(8), 0), m.items[i], u.th.Text, left)
	}); c >= 0 {
		pick = c
	}
	if pick >= 0 {
		u.picked[m.id] = pick
		u.menu = nil
	}
}

func (u *UI) slider(r Rect, id string, v float64) float64 {
	_, held, _ := u.press(id, r)
	focus := u.canFocus(id)
	if held {
		v = float64(u.in.X-r.X) / float64(max(1, r.W))
	}
	if focus && u.in.Key == KeyLeft {
		v -= .05
	}
	if focus && u.in.Key == KeyRight {
		v += .05
	}
	v = max(0, min(1, v))
	y := r.Y + r.H/2 - u.n(2)
	u.Fill(Rect{r.X, y, r.W, u.n(4)}, u.th.Line2)
	u.Fill(Rect{r.X, y, int(v * float64(r.W)), u.n(4)}, u.th.Accent)
	c := u.th.Text
	if focus {
		c = u.th.Accent
	}
	u.Ring(float64(r.X)+v*float64(r.W), float64(r.Y)+float64(r.H)/2, 6*u.k, 6*u.k, c)
	return v
}

// ---- Lists -------------------------------------------------------------------------------------

// scrollbar draws the bar at the right of r and handles it. total and view are heights.
func (u *UI) scrollbar(r Rect, id string, total, view int, at float64) float64 {
	limit := float64(max(0, total-view))
	if limit == 0 {
		return 0
	}
	u.Fill(r, u.th.Panel)
	h := max(u.n(24), r.H*view/total)
	y := r.Y + int(at/limit*float64(r.H-h))
	hover, held, _ := u.press(id, r)
	if held && u.in.Down {
		u.drag[0] = float64(u.in.Y - y)
		if u.in.Y < y || u.in.Y > y+h {
			u.drag[0] = float64(h) / 2
		}
	}
	if held {
		at = (float64(u.in.Y-r.Y) - u.drag[0]) / float64(max(1, r.H-h)) * limit
	}
	at = max(0, min(limit, at))
	c := u.th.Line2
	if hover || held {
		c = u.th.Dim
	}
	u.surface(Rect{r.X + u.n(2), r.Y + int(at/limit*float64(r.H-h)), r.W - u.n(4), h}, 4, c)
	return at
}

// area is a part that scrolls. draw gets the place for its content, moved by the
// scrolling, and tells how high the content is.
func (u *UI) area(r Rect, id string, draw func(r Rect) int) {
	at := u.scroll[id]
	un := u.Clip(r)
	bar := u.n(12)
	h := draw(Rect{r.X, r.Y - int(at), r.W - bar, r.H})
	un()
	if u.over(r) && u.in.Wheel != 0 {
		at -= u.in.Wheel * 60 * u.k
		u.in.Wheel = 0
	}
	at = max(0, min(at, float64(max(0, h-r.H))))
	u.scroll[id] = u.scrollbar(Rect{r.X + r.W - bar, r.Y, bar, r.H}, id+"/bar", h, r.H, at)
}

// list shows n lines and draws only those that can be seen. It gives the line that
// was clicked or reached with the keys, or -1, and whether it was a click.
func (u *UI) list(r Rect, id string, n, h, sel int, draw func(i int, r Rect)) (int, bool) {
	focus := id != "menu" && u.canFocus(id)
	u.note(id, r)
	in := r.Inset(1)
	at := u.scroll[id]
	total := n * h
	pick, click := -1, false
	if focus && n > 0 {
		page := max(1, in.H/h-1)
		to := sel
		switch u.in.Key {
		case KeyDown:
			to++
		case KeyUp:
			to--
		case KeyPageDown:
			to += page
		case KeyPageUp:
			to -= page
		case KeyHome:
			to = 0
		case KeyEnd:
			to = n - 1
		}
		if to != sel {
			pick = max(0, min(n-1, to))
			at = u.reach(at, pick, h, in.H)
			u.in.Key = KeyNone
		}
	}
	if u.over(r) && u.in.Wheel != 0 {
		at -= u.in.Wheel * float64(3*h)
		u.in.Wheel = 0
	}
	limit := float64(max(0, total-in.H))
	at = max(0, min(at, limit))
	rows := in
	if limit > 0 {
		bar := rows.Right(u.n(12), 0)
		at = u.scrollbar(bar, id+"/bar", total, in.H, at)
	}
	u.scroll[id] = at
	un := u.Clip(rows)
	first := int(at) / h
	for i := first; i < n && i*h-int(at) < in.H; i++ {
		l := Rect{rows.X, rows.Y + i*h - int(at), rows.W, h}
		if i == sel {
			u.surface(l, 4, u.th.Sel)
			if id == "packages" || id == "objects" {
				marker := l
				u.Fill(marker.Left(u.n(3), 0), u.th.Accent)
			}
		} else if u.over(l) && u.active == "" {
			u.surface(l, 4, u.th.Hover)
		}
		draw(i, l)
		// What the line drew comes first, so that buttons in it work.
		if u.over(l) && u.in.Down && !u.in.Right && u.active == "" {
			u.setFocus(id)
			u.active = id
			pick, click = i, true
		}
	}
	un()
	if id != "menu" {
		e := u.th.Line2
		if focus {
			e = mixColor(u.th.Line2, u.th.Accent, .6)
		}
		u.rim(r, 6, e)
	}
	return pick, click
}

func (u *UI) reach(at float64, i, h, view int) float64 {
	y := float64(i * h)
	if y < at {
		return y
	}
	if y+float64(h) > at+float64(view) {
		return y + float64(h-view)
	}
	return at
}

// ---- Text fields ----------------------------------------------------------------------------------

type field struct {
	hint     string
	readonly bool
	commit   func(string) // Called when typing ends, instead of with every change.
	mono     bool
}

func prevRune(s string, i int) int { _, n := utf8.DecodeLastRuneInString(s[:i]); return i - n }
func nextRune(s string, i int) int { _, n := utf8.DecodeRuneInString(s[i:]); return i + n }

func wordPart(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

func prevWord(s string, i int) int {
	for i > 0 && !wordPart(rune(s[prevRune(s, i)])) {
		i = prevRune(s, i)
	}
	for i > 0 && wordPart(rune(s[prevRune(s, i)])) {
		i = prevRune(s, i)
	}
	return i
}

func nextWord(s string, i int) int {
	for i < len(s) && wordPart(rune(s[i])) {
		i = nextRune(s, i)
	}
	for i < len(s) && !wordPart(rune(s[i])) {
		i = nextRune(s, i)
	}
	return i
}

func oneLine(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return ' '
		}
		if r < ' ' {
			return -1
		}
		return r
	}, s)
}

// input is a line of text. It tells whether *text changed, and whether Enter was hit.
func (u *UI) input(r Rect, id string, text *string, f field) (changed, enter bool) {
	th := &u.th
	size := u.size(fontSize)
	face := u.sans
	if f.mono {
		face = u.mono
	}
	in := r.Pad(u.n(7), 1)
	if in.W >= u.n(135) && (strings.HasPrefix(f.hint, "Search ") || f.hint == "Find, then Enter") {
		// Reserve the same inset for drawing, selection, scrolling and hit testing.
		icon := in.Left(u.n(14), u.n(6))
		defer u.symbol(icon, "search", th.Dim)
	}
	hover, held, _ := u.press(id, r)
	if hover {
		u.cursor = CursorText
	}
	started := false
	if hover && u.in.Down || u.focus == id && u.live() && u.ed.id != id {
		u.setFocus(id)
		if u.ed.id != id {
			u.ed = editState{id: id, text: *text, was: *text, caret: len(*text), mark: 0, commit: f.commit}
			started = u.in.Down
		}
	}
	focus := u.canFocus(id)
	e := &u.ed
	if !focus || e.id != id {
		u.surface(r, 6, th.Field)
		u.rim(r, 6, th.Line2)
		if *text == "" {
			u.labelIn(face, in, f.hint, th.Dim, left, fontSize)
		} else {
			u.labelIn(face, in, *text, th.Text, left, fontSize)
		}
		return
	}
	if f.commit != nil {
		e.commit = f.commit
	} else if e.text != *text && e.was == *text {
		*text = e.text
	} else if e.text != *text {
		// Somebody else changed it.
		*e = editState{id: id, text: *text, was: *text, caret: len(*text), mark: len(*text)}
	}
	at := func(x int) int {
		p := float64(in.X) - e.scroll
		for i, c := range e.text {
			w := face.step(c, size)
			if float64(x) < p+w/2 {
				return i
			}
			p += w
		}
		return len(e.text)
	}
	if held && u.in.Down && !started {
		if u.in.Double {
			e.mark, e.caret = 0, len(e.text)
		} else {
			e.caret = at(u.in.X)
			if !u.in.Shift {
				e.mark = e.caret
			}
		}
	} else if held && u.in.Held && !u.in.Down && !u.in.Double && (e.caret != len(e.text) || e.mark != 0) {
		e.caret = at(u.in.X)
	}
	was := e.text
	lo, hi := min(e.caret, e.mark), max(e.caret, e.mark)
	put := func(s string) {
		if f.readonly {
			return
		}
		e.undo = append(e.undo, e.text)
		e.text = e.text[:lo] + s + e.text[hi:]
		e.caret = lo + len(s)
		e.mark = e.caret
	}
	move := func(to int) {
		e.caret = to
		if !u.in.Shift {
			e.mark = to
		}
	}
	switch u.in.Key {
	case KeyLeft:
		if lo != hi && !u.in.Shift && !u.in.Ctrl {
			move(lo)
		} else if u.in.Ctrl {
			move(prevWord(e.text, e.caret))
		} else {
			move(prevRune(e.text, e.caret))
		}
	case KeyRight:
		if lo != hi && !u.in.Shift && !u.in.Ctrl {
			move(hi)
		} else if u.in.Ctrl {
			move(nextWord(e.text, e.caret))
		} else {
			move(nextRune(e.text, e.caret))
		}
	case KeyHome:
		move(0)
	case KeyEnd:
		move(len(e.text))
	case KeyBack, KeyDelete:
		if lo == hi && u.in.Key == KeyBack {
			lo = prevRune(e.text, lo)
			if u.in.Ctrl {
				lo = prevWord(e.text, hi)
			}
		} else if lo == hi {
			hi = nextRune(e.text, hi)
			if u.in.Ctrl {
				hi = nextWord(e.text, lo)
			}
		}
		if lo != hi {
			put("")
		}
	case KeyEnter:
		enter = true
		if e.commit != nil {
			u.after = append(u.after, func() {
				if u.ed.id == id {
					u.finishEdit(true)
					u.focus = ""
				}
			})
		}
	case KeyEscape:
		if e.commit != nil && e.text != e.was {
			u.finishEdit(false)
			u.focus = ""
			u.in.Key = KeyNone
			return
		}
		if e.commit == nil && e.text != "" && len(u.dialogs) == 0 {
			e.mark, e.caret, lo, hi = 0, len(e.text), 0, len(e.text)
			put("")
			u.in.Key = KeyNone
		}
	case KeyLetter:
		switch u.in.Text {
		case "a":
			e.mark, e.caret = 0, len(e.text)
		case "c", "x":
			if lo != hi {
				u.pf.SetClipboard(e.text[lo:hi])
				if u.in.Text == "x" {
					put("")
				}
			}
		case "v":
			if s := oneLine(u.pf.Clipboard()); s != "" {
				put(s)
			}
		case "z":
			if n := len(e.undo); n > 0 && !f.readonly {
				e.text = e.undo[n-1]
				e.undo = e.undo[:n-1]
				e.caret = len(e.text)
				e.mark = e.caret
			}
		}
	case KeyNone:
		if u.in.Text != "" {
			put(oneLine(u.in.Text))
		}
	}
	if u.in.Key != KeyTab && u.in.Key != KeyEscape {
		if u.in.Key != KeyEnter {
			u.in.Key = KeyNone
		}
		u.in.Text = ""
	}
	if e.text != was && e.commit == nil {
		*text = e.text
		e.was = e.text
		changed = true
	}
	cx := face.Width(e.text[:e.caret], size)
	e.scroll = max(min(e.scroll, cx), cx-float64(in.W)+2)
	if face.Width(e.text, size) < float64(in.W) {
		e.scroll = 0
	}
	u.surface(r, 6, th.Field)
	u.rim(r, 6, th.Accent)
	un := u.Clip(in)
	x := float64(in.X) - e.scroll
	if a, b := min(e.caret, e.mark), max(e.caret, e.mark); a != b {
		xa, xb := face.Width(e.text[:a], size), face.Width(e.text[:b], size)
		u.Fill(Rect{int(x + xa), r.Y + u.n(4), int(xb-xa) + 1, r.H - u.n(8)}, mixColor(th.Field, th.Accent, .35))
	}
	if e.text == "" {
		u.labelIn(face, in, f.hint, th.Dim, left, fontSize)
	}
	u.Text(face, e.text, x, u.baseline(face, in, size), size, th.Text)
	if !f.readonly {
		u.Fill(Rect{int(x + cx), r.Y + u.n(4), max(1, u.n(1)), r.H - u.n(8)}, th.Text)
	}
	un()
	if u.labels != nil && e.text != "" {
		u.labels[e.text] = r
	}
	return
}

// ---- Messages and dialogs -----------------------------------------------------------------------------

func sentence(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(r)) + s[n:]
}

func (u *UI) say(text, path string) {
	d := 3 * time.Second
	if path != "" {
		d *= 2
	}
	u.toasts = append(u.toasts, toast{sentence(text), path, false, time.Now().Add(d)})
	u.toasts = u.toasts[max(0, len(u.toasts)-3):]
}

func (u *UI) fail(err error) {
	if err != nil {
		u.toasts = append(u.toasts, toast{sentence(err.Error()), "", true, time.Now().Add(12 * time.Second)})
		u.toasts = u.toasts[max(0, len(u.toasts)-3):]
	}
}

func (u *UI) show(d *dialog) {
	u.setFocus("")
	u.menu = nil
	u.dialogs = append(u.dialogs, d)
	// Old notes would lie on the buttons.
	var l []toast
	for _, t := range u.toasts {
		if t.bad {
			l = append(l, t)
		}
	}
	u.toasts = l
}

func (u *UI) closeDialog() {
	if n := len(u.dialogs); n > 0 {
		u.finishEdit(true)
		u.focus = ""
		u.dialogs = u.dialogs[:n-1]
	}
}

// buttons is a row of buttons at the bottom right of a dialog, the last one first.
func (u *UI) buttons(r *Rect, items ...any) {
	row := r.Bottom(u.n(30), u.n(12))
	for i := len(items) - 2; i >= 0; i -= 2 {
		s := items[i].(string)
		main := strings.HasPrefix(s, "*")
		s = strings.TrimPrefix(s, "*")
		b := row.Right(u.width(s)+u.n(28), u.n(8))
		f := items[i+1].(func())
		if u.button(b, "dialog/"+s, s, look{main: main, off: f == nil}) {
			u.after = append(u.after, f)
		}
	}
}

// ask shows a question with an answer that does something.
func (u *UI) ask(title, text, yes string, f func()) {
	w := u.n(460)
	h := u.n(19)*len(u.wrap(text, w-u.n(32))) + u.n(110)
	u.show(&dialog{title: title, w: w, h: h, draw: func(r Rect) {
		u.buttons(&r, "Cancel", u.closeDialog, "*"+yes, func() { u.closeDialog(); f() })
		u.para(r, text, u.th.Text)
	}})
}

func (u *UI) drawDialogs() {
	for i, d := range append([]*dialog(nil), u.dialogs...) {
		u.layer = i + 1
		u.FillA(Rect{0, 0, u.W, u.H}, 0, .6)
		w, h := min(d.w, u.W-u.n(20)), min(d.h, u.H-u.n(20))
		r := Rect{(u.W - w) / 2, (u.H - h) / 2, w, h}
		u.surface(r, 10, u.th.Panel)
		u.rim(r, 10, u.th.Line2)
		in := r.Inset(u.n(16))
		u.labelIn(u.bold, in.Top(u.n(22), u.n(12)), d.title, u.th.Text, left, 15)
		d.draw(in)
		if u.live() && u.in.Key == KeyEscape {
			u.in.Key = KeyNone
			f := d.done
			u.after = append(u.after, func() {
				u.closeDialog()
				if f != nil {
					f()
				}
			})
		}
	}
	u.layer = 0
}

func (u *UI) drawToasts() {
	now := time.Now()
	u.toastAt = u.toastAt[:0]
	y := u.H - u.n(14) - u.lift
	old := u.layer
	u.layer = u.top()
	for i := len(u.toasts) - 1; i >= 0; i-- {
		t := u.toasts[i]
		if now.After(t.until) {
			u.toasts = append(u.toasts[:i:i], u.toasts[i+1:]...)
			continue
		}
		u.again(time.Until(t.until) + 10*time.Millisecond)
		w := min(u.n(460), u.W-u.n(28))
		in := w - u.n(44)
		if t.path != "" {
			in -= u.n(120)
		}
		h := max(u.n(38), u.n(19)*len(u.wrap(t.text, in))+u.n(18))
		y -= h
		r := Rect{u.W - u.n(14) - w, y, w, h}
		y -= u.n(8)
		u.toastAt = append(u.toastAt, r)
		c := u.th.Accent
		if t.bad {
			c = u.th.Bad
		}
		u.surface(r, 6, u.th.Panel2)
		u.rim(r, 6, u.th.Line2)
		u.surface(Rect{r.X, r.Y + u.n(6), u.n(3), r.H - u.n(12)}, 2, c)
		u.para(Rect{r.X + u.n(14), r.Y + u.n(9), in, h}, t.text, u.th.Text)
		x := Rect{r.X + r.W - u.n(26), r.Y + u.n(8), u.n(20), u.n(20)}
		u.cross(x, u.th.Dim)
		if _, _, ok := u.press("toast/close", x); ok {
			u.toasts = append(u.toasts[:i:i], u.toasts[i+1:]...)
			continue
		}
		if t.path != "" && u.button(Rect{x.X - u.n(118), r.Y + (h-u.n(26))/2, u.n(112), u.n(26)}, "toast/show", "Show in folder", look{}) {
			u.after = append(u.after, func() { u.fail(u.pf.Reveal(t.path)) })
		}
	}
	u.layer = old
}

func (u *UI) drawTip() {
	if u.tip != u.tipAt {
		u.tipAt, u.tipSince = u.tip, time.Now()
	}
	if u.tip == "" {
		return
	}
	if d := 600*time.Millisecond - time.Since(u.tipSince); d > 0 {
		u.again(d)
		return
	}
	l := u.wrap(u.tip, u.n(420))
	w := 0
	for _, s := range l {
		w = max(w, u.width(s))
	}
	r := Rect{u.in.X + u.n(12), u.in.Y + u.n(18), w + u.n(16), u.n(19)*len(l) + u.n(8)}
	r.X = max(0, min(r.X, u.W-r.W))
	if r.Y+r.H > u.H {
		r.Y = u.in.Y - r.H - u.n(6)
	}
	u.surface(r, 6, u.th.Panel2)
	u.rim(r, 6, u.th.Line2)
	for i, s := range l {
		u.label(Rect{r.X + u.n(8), r.Y + u.n(4) + i*u.n(19), w + u.n(4), u.n(19)}, s, u.th.Text, left)
	}
}

// Frame handles what happened and draws the window. The first round only works
// out what the input does, the second one draws the result.
func (u *UI) Frame(in Input, draw func()) {
	round := func(in Input, mute bool) {
		u.in, u.mute, u.layer, u.tip = in, mute, 0, ""
		u.cursor = CursorArrow
		u.order, u.lift = u.order[:0], 0
		u.next = time.Time{}
		if u.seen != nil {
			u.seen, u.labels = map[string]Rect{}, map[string]Rect{}
		}
		u.clip = Rect{0, 0, u.W, u.H}
		// Notes lie on top of everything, so the mouse belongs to them first.
		on := false
		if u.active == "" || strings.HasPrefix(u.active, "toast") {
			for _, r := range u.toastAt {
				on = on || r.Has(in.X, in.Y)
			}
		}
		if on {
			u.in.X, u.in.Y, u.in.Down, u.in.Double, u.in.Wheel = -10000, -10000, false, false, 0
		}
		draw()
		u.drawDialogs()
		u.drawMenu()
		if on {
			u.in.X, u.in.Y, u.in.Down = in.X, in.Y, in.Down
		}
		u.drawToasts()
		u.layer = 0
	}
	if in.Down {
		u.active = ""
	}
	wasFocus := u.focus
	round(in, true)
	if in.Down && u.active != u.focus && u.focus == wasFocus && !strings.HasSuffix(u.active, "/bar") {
		// A click somewhere else ends typing.
		u.setFocus("")
	}
	if u.in.Key == KeyTab && len(u.order) > 0 {
		at := -1
		for i, id := range u.order {
			if id == u.focus {
				at = i
			}
		}
		if in.Shift {
			at = (max(at, 0) + len(u.order) - 1) % len(u.order)
		} else {
			at = (at + 1) % len(u.order)
		}
		u.setFocus(u.order[at])
	}
	if in.Up || !in.Held && !in.Down {
		u.active = ""
	}
	for i := 0; len(u.after) > 0 && i < 10; i++ {
		l := u.after
		u.after = nil
		for _, f := range l {
			f()
		}
	}
	quiet := Input{X: in.X, Y: in.Y, Held: in.Held && !in.Up, Right: in.Right}
	round(quiet, false)
	u.drawTip()
}

func itoa(n int) string { return strconv.Itoa(n) }

func (u *UI) surface(r Rect, radius int, col Color) {
	u.rounded(r, u.n(radius), col, 1, false, false)
}

func (u *UI) rim(r Rect, radius int, col Color) {
	u.rounded(r, u.n(radius), col, 1, true, false)
}

// Reserve both font weights so changing the active page never shifts its neighbors.
func (u *UI) tabLayout(items []string, available int, page bool) ([]int, float64, bool) {
	widths := make([]int, len(items))
	measure := func(pt float64) int {
		total := 0
		for i, s := range items {
			w := u.sans.Width(s, u.size(pt))
			if page {
				w = max(w, u.bold.Width(s, u.size(pt)))
			}
			widths[i] = int(math.Ceil(w))
			total += widths[i]
		}
		return total
	}
	pt := fontSize
	count := len(items)
	if page && measure(14)+count*u.n(40) <= available {
		pt = 14
	}
	total := measure(pt)
	pad := u.n(20)
	icons := page && total+count*u.n(40) <= available
	if icons {
		pad = u.n(40)
	}
	pad = max(u.n(4), min(pad, (available-total)/max(count, 1)))
	for i, w := range widths {
		widths[i] = w + pad
		if need := total + count*pad; need > available && need > 0 {
			widths[i] = available * (w + pad) / need
		}
	}
	return widths, pt, icons
}

// UI glyphs share a 16-unit canvas and scale with the window DPI.
func (u *UI) symbol(r Rect, name string, col Color) {
	k := float64(min(r.W, r.H, u.n(16))) / 16
	if k <= 0 {
		return
	}
	x := float64(r.X) + float64(r.W)/2 - 8*k
	y := float64(r.Y) + float64(r.H)/2 - 8*k
	stroke := max(1.0, 1.35*k)
	path := func(p ...float64) {
		for i := 2; i < len(p); i += 2 {
			u.Line(x+p[i-2]*k, y+p[i-1]*k, x+p[i]*k, y+p[i+1]*k, stroke, col)
		}
	}
	ring := func(a, b, radius float64) {
		u.Ring(x+a*k, y+b*k, radius*k, stroke, col)
	}
	switch name {
	case "search":
		ring(6.5, 6.5, 5)
		path(10, 10, 14.5, 14.5)
	case "open game", "set working":
		path(1.5, 13, 1.5, 3, 6, 3, 8, 5, 14, 5, 14, 7)
		if name == "open game" {
			path(1.5, 13, 4, 7.5, 15, 7.5, 12.5, 13, 1.5, 13)
		} else {
			path(1.5, 13, 8, 13)
			path(10, 11.5, 14.5, 11.5)
			path(12.25, 9.25, 12.25, 13.75)
		}
	case "Create game patch", "Package", "open package":
		path(2, 4.5, 8, 1.5, 14, 4.5, 14, 11.5, 8, 14.5, 2, 11.5, 2, 4.5, 8, 7.5, 14, 4.5)
		path(8, 7.5, 8, 14.5)
	case "Textures":
		path(1.5, 2, 14.5, 2, 14.5, 14, 1.5, 14, 1.5, 2)
		path(2, 12, 6, 8, 9, 11, 12, 8, 14, 10)
		ring(10, 5, 1)
	case "Materials":
		ring(8, 8, 6.5)
		path(3, 11.5, 11.5, 3)
		path(5.5, 13.5, 13.5, 5.5)
		path(9, 14, 14, 9)
	case "Meshes":
		path(1.5, 5, 5, 2, 11, 2, 14.5, 5, 8, 14, 1.5, 5, 14.5, 5)
		path(5, 2, 8, 14, 11, 2)
	case "Sounds":
		for i, h := range []float64{2, 5, 7, 4, 2} {
			a := 2 + float64(i)*3
			path(a, 8-h, a, 8+h)
		}
	case "Films", "open film":
		path(1.5, 2.5, 14.5, 2.5, 14.5, 13.5, 1.5, 13.5, 1.5, 2.5)
		path(6.5, 5.5, 10.5, 8, 6.5, 10.5, 6.5, 5.5)
	case "Scripts":
		path(4.5, 4.5, 1.5, 8, 4.5, 11.5)
		path(11.5, 4.5, 14.5, 8, 11.5, 11.5)
		path(9.5, 2, 6.5, 14)
	case "Settings":
		for i, a := range []float64{5, 11, 6} {
			b := 3 + float64(i)*5
			path(1, b, a-2, b)
			ring(a, b, 2)
			path(a+2, b, 15, b)
		}
	case "Text":
		path(2.5, 5, 2.5, 2.5, 13.5, 2.5, 13.5, 5)
		path(8, 2.5, 8, 13.5)
		path(5, 13.5, 11, 13.5)
	case "Install patches":
		path(8, 1.5, 8, 10)
		path(4, 6, 8, 10, 12, 6)
		path(2, 10, 2, 14, 14, 14, 14, 10)
	}
}
