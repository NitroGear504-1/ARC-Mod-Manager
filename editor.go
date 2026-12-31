// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"math"
	"strings"
	"unicode/utf8"
)

// Editor changes a Lua script.
type Editor struct {
	lines       []string
	in          []int // For each line, how deep it starts inside of [[ ]]: 0, 1 text, 2 comment.
	caret, mark place
	sx, sy      float64
	undo, redo  []change
	saved       int // Length of undo when it was saved, or -1.
	want        float64
	widest      float64
	typing      bool
}

type place struct{ line, col int }

func (a place) before(b place) bool { return a.line < b.line || a.line == b.line && a.col < b.col }

// change is something that was replaced, and where.
type change struct {
	at       place
	old, new string
	caret    place
}

func NewEditor(text string) *Editor {
	e := &Editor{lines: strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n"), want: -1}
	e.scan(0)
	return e
}

func (e *Editor) Text() string { return strings.Join(e.lines, "\n") }

func (e *Editor) Changed() bool { return len(e.undo) != e.saved }

func (e *Editor) span() (place, place) {
	if e.mark.before(e.caret) {
		return e.mark, e.caret
	}
	return e.caret, e.mark
}

func (e *Editor) text(a, b place) string {
	if a.line == b.line {
		return e.lines[a.line][a.col:b.col]
	}
	l := append([]string{e.lines[a.line][a.col:]}, e.lines[a.line+1:b.line]...)
	return strings.Join(append(l, e.lines[b.line][:b.col]), "\n")
}

func endOf(at place, s string) place {
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return place{at.line + strings.Count(s, "\n"), len(s) - i - 1}
	}
	return place{at.line, at.col + len(s)}
}

// swap replaces a part and gives the end of the new text.
func (e *Editor) swap(a, b place, s string) place {
	l := strings.Split(e.lines[a.line][:a.col]+s+e.lines[b.line][b.col:], "\n")
	if len(l) == 1 && a.line == b.line {
		e.lines[a.line] = l[0]
	} else {
		e.lines = append(append(append([]string(nil), e.lines[:a.line]...), l...), e.lines[b.line+1:]...)
	}
	e.scan(a.line)
	e.widest = 0
	return endOf(a, s)
}

func (e *Editor) put(s string, typed bool) {
	a, b := e.span()
	old := e.text(a, b)
	if old == "" && s == "" {
		return
	}
	n := len(e.undo)
	if typed && e.typing && n > 0 && n != e.saved && old == "" && s != "\n" && endOf(e.undo[n-1].at, e.undo[n-1].new) == a {
		e.undo[n-1].new += s
	} else {
		if e.saved > n {
			e.saved = -1
		}
		e.undo = append(e.undo, change{at: a, old: old, new: s, caret: e.caret})
	}
	e.typing = typed && s != "\n"
	e.redo = nil
	e.caret = e.swap(a, b, s)
	e.mark = e.caret
	e.want = -1
}

func (e *Editor) step(from, to *[]change, back bool) {
	n := len(*from)
	if n == 0 {
		return
	}
	c := (*from)[n-1]
	*from = (*from)[:n-1]
	*to = append(*to, c)
	if back {
		e.caret = e.swap(c.at, endOf(c.at, c.new), c.old)
	} else {
		e.caret = e.swap(c.at, endOf(c.at, c.old), c.new)
	}
	e.mark, e.typing, e.want = e.caret, false, -1
}

// ---- Colors -------------------------------------------------------------------------------

var luaWords = map[string]bool{}

func init() {
	for _, w := range strings.Fields("and break do else elseif end false for function if in local nil not or repeat return then true until while self") {
		luaWords[w] = true
	}
}

type token struct {
	from, to int
	kind     byte // k word, s text, c comment, d number, or 0.
}

// tokens takes a line apart. state is what the line starts in, and what it ends in.
func tokens(s string, state int) ([]token, int) {
	var out []token
	i := 0
	long := func(from int) {
		kind := byte('s')
		if state == 2 {
			kind = 'c'
		}
		if k := strings.Index(s[i:], "]]"); k >= 0 {
			i += k + 2
			state = 0
		} else {
			i = len(s)
		}
		out = append(out, token{from, i, kind})
	}
	if state != 0 {
		long(0)
	}
	for i < len(s) {
		c := s[i]
		from := i
		switch {
		case strings.HasPrefix(s[i:], "--[["):
			i += 4
			state = 2
			long(from)
		case strings.HasPrefix(s[i:], "--"):
			i = len(s)
			out = append(out, token{from, i, 'c'})
		case strings.HasPrefix(s[i:], "[["):
			i += 2
			state = 1
			long(from)
		case c == '"' || c == '\'':
			for i++; i < len(s) && s[i] != c; i++ {
				if s[i] == '\\' {
					i++
				}
			}
			i = min(i+1, len(s))
			out = append(out, token{from, i, 's'})
		case c >= '0' && c <= '9':
			for i < len(s) && (wordPart(rune(s[i])) || s[i] == '.') {
				i++
			}
			out = append(out, token{from, i, 'd'})
		case wordPart(rune(c)) || c >= 0x80:
			for i < len(s) && (wordPart(rune(s[i])) || s[i] >= 0x80) {
				i++
			}
			if luaWords[s[from:i]] {
				out = append(out, token{from, i, 'k'})
			} else {
				out = append(out, token{from, i, 0})
			}
		default:
			i++
			out = append(out, token{from, i, 0})
		}
	}
	return out, state
}

func (e *Editor) scan(from int) {
	if len(e.in) != len(e.lines)+1 {
		e.in = append(e.in[:min(from, len(e.in))], make([]int, len(e.lines)+1-min(from, len(e.in)))...)
		from = min(from, len(e.in)-1)
	}
	for i := from; i < len(e.lines); i++ {
		s := e.in[i]
		// Most lines have nothing that could change it.
		if s != 0 || strings.Contains(e.lines[i], "[[") {
			_, s = tokens(e.lines[i], s)
		}
		e.in[i+1] = s
	}
}

// Find selects the next place with a text, and tells whether there is one.
func (e *Editor) Find(q string) bool {
	if q == "" {
		return false
	}
	q = strings.ToLower(q)
	_, from := e.span()
	for k := 0; k <= len(e.lines); k++ {
		i := (from.line + k) % len(e.lines)
		s, skip := strings.ToLower(e.lines[i]), 0
		if k == 0 {
			skip = min(from.col, len(s))
		}
		if len(s) != len(e.lines[i]) {
			continue
		}
		if at := strings.Index(s[skip:], q); at >= 0 {
			e.mark = place{i, skip + at}
			e.caret = place{i, skip + at + len(q)}
			return true
		}
	}
	return false
}

// ---- Drawing and typing -------------------------------------------------------------------------

func (u *UI) editor(r Rect, id string, e *Editor) (save bool) {
	th := &u.th
	size := u.size(12.5)
	h := u.n(18)
	cw := u.mono.step('0', size)
	u.Fill(r, th.Field)
	in := r.Inset(1)
	bar := in.Right(u.n(12), 0)
	low := in.Bottom(u.n(12), 0)
	bar.H -= low.H
	digits := max(3, len(itoa(len(e.lines))))
	num := in.Left(int(float64(digits)*cw)+u.n(20), 0)
	hover, held, _ := u.press(id, in)
	if hover {
		u.cursor = CursorText
	}
	if hover && u.in.Down {
		u.setFocus(id)
	}
	focus := u.canFocus(id)
	pad := float64(u.n(8))
	if e.widest == 0 {
		n := 0
		for _, l := range e.lines {
			n = max(n, utf8.RuneCountInString(l)+3*strings.Count(l, "\t"))
		}
		e.widest = float64(n+4)*cw + 2*pad
	}
	xOf := func(p place) float64 { return u.mono.Width(e.lines[p.line][:p.col], size) }
	colAt := func(line int, x float64) int {
		p := 0.0
		for i, c := range e.lines[line] {
			w := u.mono.step(c, size)
			if x < p+w/2 {
				return i
			}
			p += w
		}
		return len(e.lines[line])
	}
	was := e.caret
	if held && u.in.Held || hover && u.in.Down {
		y := int(math.Floor((float64(u.in.Y-in.Y) + e.sy) / float64(h)))
		y = max(0, min(len(e.lines)-1, y))
		p := place{y, colAt(y, float64(u.in.X-in.X)-pad+e.sx)}
		if u.in.Double {
			s := e.lines[y]
			a, b := p.col, p.col
			for a > 0 && wordPart(rune(s[a-1])) {
				a--
			}
			for b < len(s) && wordPart(rune(s[b])) {
				b++
			}
			e.mark, e.caret = place{y, a}, place{y, b}
		} else if u.in.Down {
			e.caret = p
			if !u.in.Shift {
				e.mark = p
			}
			e.typing = false
		} else if u.drag[1] == 0 {
			e.caret = p
		}
		if u.in.Down {
			u.drag[1] = 0
			if u.in.Double {
				u.drag[1] = 1
			}
		}
		e.want = -1
	}
	force := false
	if focus {
		k := u.in.Key
		page := max(1, in.H/h-1)
		move := func(p place) {
			e.caret = p
			if !u.in.Shift {
				e.mark = p
			}
			e.typing = false
			force = true
		}
		rows := func(d int) {
			if e.want < 0 {
				e.want = xOf(e.caret)
			}
			y := max(0, min(len(e.lines)-1, e.caret.line+d))
			w := e.want
			move(place{y, colAt(y, w)})
			e.want = w
		}
		line := e.lines[e.caret.line]
		back := func(word bool) place {
			if e.caret.col > 0 {
				if word {
					return place{e.caret.line, prevWord(line, e.caret.col)}
				}
				return place{e.caret.line, prevRune(line, e.caret.col)}
			}
			if e.caret.line > 0 {
				return place{e.caret.line - 1, len(e.lines[e.caret.line-1])}
			}
			return e.caret
		}
		ahead := func(word bool) place {
			if e.caret.col < len(line) {
				if word {
					return place{e.caret.line, nextWord(line, e.caret.col)}
				}
				return place{e.caret.line, nextRune(line, e.caret.col)}
			}
			if e.caret.line+1 < len(e.lines) {
				return place{e.caret.line + 1, 0}
			}
			return e.caret
		}
		used := true
		switch k {
		case KeyUp:
			rows(-1)
		case KeyDown:
			rows(1)
		case KeyPageUp:
			rows(-page)
		case KeyPageDown:
			rows(page)
		case KeyLeft:
			move(back(u.in.Ctrl))
			e.want = -1
		case KeyRight:
			move(ahead(u.in.Ctrl))
			e.want = -1
		case KeyHome:
			p := place{e.caret.line, len(line) - len(strings.TrimLeft(line, " \t"))}
			if p == e.caret {
				p.col = 0
			}
			if u.in.Ctrl {
				p = place{}
			}
			move(p)
			e.want = -1
		case KeyEnd:
			p := place{e.caret.line, len(line)}
			if u.in.Ctrl {
				p = place{len(e.lines) - 1, len(e.lines[len(e.lines)-1])}
			}
			move(p)
			e.want = -1
		case KeyBack, KeyDelete:
			if e.caret == e.mark {
				if k == KeyBack {
					e.mark = back(u.in.Ctrl)
				} else {
					e.mark = ahead(u.in.Ctrl)
				}
			}
			e.put("", false)
			force = true
		case KeyEnter:
			// The new line starts where this one does.
			ind := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
			e.put("\n"+ind[:min(len(ind), e.caret.col)], false)
			force = true
		case KeyTab:
			a, b := e.span()
			if a.line != b.line || u.in.Shift {
				last := b.line
				if b.col == 0 && last > a.line {
					last--
				}
				l := append([]string(nil), e.lines[a.line:last+1]...)
				for i := range l {
					if !u.in.Shift {
						l[i] = "\t" + l[i]
					} else if strings.HasPrefix(l[i], "\t") {
						l[i] = l[i][1:]
					} else {
						l[i] = strings.TrimPrefix(l[i], "    ")
					}
				}
				s := strings.Join(l, "\n")
				e.mark, e.caret = place{a.line, 0}, place{last, len(e.lines[last])}
				if s != e.text(e.mark, e.caret) {
					e.put(s, false)
					e.mark = place{a.line, 0}
				}
			} else {
				e.put("\t", true)
			}
			force = true
		case KeyLetter:
			a, b := e.span()
			switch u.in.Text {
			case "a":
				e.mark, e.caret = place{}, place{len(e.lines) - 1, len(e.lines[len(e.lines)-1])}
			case "c":
				if a != b {
					u.pf.SetClipboard(e.text(a, b))
				}
			case "x":
				if a != b {
					u.pf.SetClipboard(e.text(a, b))
					e.put("", false)
				}
			case "v":
				if s := strings.ReplaceAll(u.pf.Clipboard(), "\r\n", "\n"); s != "" {
					e.put(s, false)
				}
			case "z":
				if u.in.Shift {
					e.step(&e.redo, &e.undo, false)
				} else {
					e.step(&e.undo, &e.redo, true)
				}
			case "y":
				e.step(&e.redo, &e.undo, false)
			case "s":
				save = true
			default:
				used = false
			}
			force = u.in.Text != "a" && u.in.Text != "c"
		case KeyNone:
			if u.in.Text != "" {
				e.put(u.in.Text, true)
				force = true
			}
		default:
			used = false
		}
		if used {
			u.in.Key, u.in.Text = KeyNone, ""
		}
	}
	if u.over(in) || u.over(num) {
		if u.in.Shift {
			e.sx -= u.in.Wheel * 60 * u.k
		} else {
			e.sy -= u.in.Wheel * float64(3*h)
		}
		u.in.Wheel = 0
	}
	if force || was != e.caret {
		e.sy = u.reach(e.sy, e.caret.line, h, in.H)
		x := xOf(e.caret)
		e.sx = max(min(e.sx, x-pad), x+2*pad+cw-float64(in.W))
	}
	e.sy = u.scrollbar(bar, id+"/bar", len(e.lines)*h+in.H/3, in.H, max(0, min(e.sy, float64(max(0, len(e.lines)*h+in.H/3-in.H)))))
	e.sx = max(0, min(e.sx, max(0, e.widest-float64(in.W))))
	if e.widest > float64(in.W) {
		// The bar at the bottom.
		w := max(u.n(24), int(float64(low.W)*float64(in.W)/e.widest))
		limit := e.widest - float64(in.W)
		x := low.X + int(e.sx/limit*float64(low.W-w))
		_, held, _ := u.press(id+"/low/bar", low)
		if held && u.in.Down {
			u.drag[0] = float64(u.in.X - x)
			if u.in.X < x || u.in.X > x+w {
				u.drag[0] = float64(w) / 2
			}
		}
		if held {
			e.sx = max(0, min(limit, (float64(u.in.X-low.X)-u.drag[0])/float64(max(1, low.W-w))*limit))
			x = low.X + int(e.sx/limit*float64(low.W-w))
		}
		u.Fill(Rect{x, low.Y + u.n(2), w, low.H - u.n(4)}, th.Line2)
	}
	if u.mute {
		return
	}
	u.Fill(Rect{num.X, num.Y, num.W, num.H + low.H}, th.Panel)
	colors := map[byte]Color{'k': 0xc792ea, 's': 0xa5d6a7, 'c': 0x7a8a99, 'd': 0xffb86c, 0: th.Text}
	if th.Light {
		colors = map[byte]Color{'k': 0x7b2fbf, 's': 0x1b7a34, 'c': 0x5f6f7f, 'd': 0xa85400, 0: th.Text}
	}
	a, b := e.span()
	for i := int(e.sy) / h; i < len(e.lines) && i*h-int(e.sy) < in.H; i++ {
		row := Rect{in.X, in.Y + i*h - int(e.sy), in.W, h}
		s := e.lines[i]
		un := u.Clip(num)
		u.labelIn(u.mono, Rect{num.X, row.Y, num.W - u.n(10), h}, itoa(i+1), th.Dim, right, 12)
		un()
		un = u.Clip(in)
		x := float64(in.X) + pad - e.sx
		if a != b && i >= a.line && i <= b.line {
			from, to := 0.0, u.mono.Width(s, size)+cw/2
			if i == a.line {
				from = xOf(a)
			}
			if i == b.line {
				to = xOf(b)
			}
			u.Fill(Rect{int(x + from), row.Y, int(to - from), h}, mixColor(th.Field, th.Accent, .3))
		}
		base := u.baseline(u.mono, row, size)
		l, _ := tokens(s, e.in[i])
		p := x
		for _, t := range l {
			p = u.Text(u.mono, s[t.from:t.to], p, base, size, colors[t.kind])
		}
		if focus && i == e.caret.line {
			u.Fill(Rect{int(x + xOf(e.caret)), row.Y + u.n(1), max(1, u.n(1)), h - u.n(2)}, th.Text)
		}
		un()
	}
	edge := th.Line2
	if focus {
		edge = mixColor(th.Line2, th.Accent, .6)
	}
	u.rounded(r, u.n(6), th.Panel, 1, false, true)
	u.rim(r, 6, edge)
	return
}
