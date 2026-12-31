// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"image"
	"math"
	"strings"
)

// The films of the game have lines with text, a ruler, a table and two picture
// boxes around the suit, which come up one after the other. Here they tell about
// the suit, and the boxes show its own head and the light in its chest.

type suitLabels struct {
	face                             *Face
	name, armor, thrusters, power    []string
	ability                          []string
	table                            [12][3]string
	marks                            [10]string // Next to the ruler.
	head, core                       *image.NRGBA
	atHead, atArmor, atPower, atKnee int // How far down the lines are.
	lines, text                      *Canvas
}

const labelSize = 6.5

func (a *App) newLabels(t *turntable, p *Package, s SuitInfo) *suitLabels {
	l := &suitLabels{lines: NewCanvas(suitFilmW, suitFilmH), text: NewCanvas(suitFilmW, suitFilmH)}
	if a.font != nil {
		// The window goes on drawing with the other one.
		if f, err := parseFont(a.font.b); err == nil {
			l.face = newFace(f)
		}
	}
	kind := suitOf(p)
	name := strings.TrimSpace(s.Name)
	if name == "" {
		name = suits[kind].label
	}
	stat := func(i int, title string) []string {
		x := s.part(kind, i)
		n := 0
		for _, y := range suits {
			if y.label == x {
				n = y.stats[i]
			}
		}
		out := []string{title + " " + itoa(n) + "/5"}
		if x != name {
			out = append(out, l.wrap(x, 74, 1)...)
		}
		return out
	}
	l.name = l.wrap(name, 78, 2)
	l.armor = stat(0, "Armor")[:1]
	l.thrusters, l.power = stat(4, "Thrusters"), stat(2, "Power")
	ability := s.Ability
	if ability == "" {
		ability = map[string]string{"": "By upgrades", "_Flight": "Chaff", "_Classic": "Stealth", "_TinCan": "Shield", "_Extremis": "Stealth",
			"_HulkBuster": "Shield", "_SilverCenturion": "Stealth", "_Ultimate": "Chaff"}[suits[kind].part]
	}
	if ability == "" {
		ability = "None"
	}
	l.ability = []string{"Special ability", ability}

	// The numbers are only for the looks. Every suit has its own.
	seed := uint32(2166136261)
	for _, c := range []byte(name + p.Name) {
		seed = (seed ^ uint32(c)) * 16777619
	}
	digits := func(n int) string {
		b := make([]byte, n)
		for i := range b {
			seed = seed*1664525 + 1013904223
			b[i] = '0' + byte(seed>>20%10)
		}
		return string(b)
	}
	for i := range l.table {
		l.table[i] = [3]string{digits(6), digits(3), digits(3)}
	}
	for i := range l.marks {
		l.marks[i] = itoa(90 - i*10)
	}

	// A wide suit leaves some room at the sides.
	t.scale = min(t.scale, turnW*.76/(2*t.wide))

	// Where the lines point to.
	down := func(v vec3, lo, hi int) int {
		return max(lo, min(hi, int(turnH*.505-(v[1]-t.mid[1])*t.scale)/2))
	}
	head := t.bones["GAME_C1_Head1"]
	l.atHead, l.atArmor = down(head.add(vec3{0, .05 * t.tall, 0}), 20, 70), down(t.bones["GAME_L1_Arm1"], 74, 86)
	l.atPower, l.atKnee = down(t.core, 105, 190), down(t.bones["GAME_L1_Leg2"], 296, 335)

	grid := func(x, y int) vec3 {
		c := vec3{6, 92, 112}
		if x%9 == 0 || y%9 == 0 {
			c = vec3{20, 140, 156}
		}
		return c
	}
	size, side := .2*t.tall, 65.
	if suits[kind].part == "_HulkBuster" { // Its shoulders hide the head from the side.
		size, side = .3*t.tall, 20
	}
	l.head = t.closeUp(head.add(vec3{0, .03 * t.tall, 0}), size, side*math.Pi/180, 72, 50, grid)
	l.core = t.closeUp(t.core, .13*t.tall, 0, 41, 50, func(x, y int) vec3 { return vec3{8, 60, 84} })
	return l
}

// wrap makes lines that are no wider than w. The last one is cut if it has to be.
func (l *suitLabels) wrap(s string, w float64, most int) []string {
	var out []string
	if l.face == nil {
		return []string{s}
	}
	up := strings.ToUpper
	for _, x := range strings.Fields(s) {
		if n := len(out); n > 0 && l.face.Width(up(out[n-1]+" "+x), labelSize) <= w {
			out[n-1] += " " + x
		} else {
			out = append(out, x)
		}
	}
	if len(out) > most {
		out[most-1] = strings.Join(out[most-1:], " ")
		out = out[:most]
	}
	for i, x := range out {
		r := []rune(x)
		for len(r) > 1 && l.face.Width(up(string(r)), labelSize) > w {
			r = r[:len(r)-1]
		}
		out[i] = string(r)
	}
	return out
}

// draw puts everything over a picture. i counts from 0 to 179.
func (l *suitLabels) draw(im *image.NRGBA, i int) *image.NRGBA {
	const W, H = suitFilmW, suitFilmH
	out := image.NewNRGBA(im.Rect)
	copy(out.Pix, im.Pix)
	clear(l.lines.Pix)
	clear(l.text.Pix)
	// From 0 to 1 while something comes, and back to 0 before it is gone.
	ramp := func(from, to, gone int) float64 {
		k := float64(i-from+1) / float64(to-from+1)
		return max(0, min(1, k, float64(gone-i)/7))
	}
	gray := func(k float64) Color { c := Color(max(0, min(255, 255*k))); return c<<16 | c<<8 | c }
	line := func(x0, x1, y int, k, shown float64) { // It grows from x0 to x1.
		if k <= 0 {
			return
		}
		x := x0 + int(math.Round(float64(x1-x0)*k))
		l.lines.Fill(Rect{min(x0, x), y, max(x0, x) - min(x0, x), 1}, gray(.95*shown))
		l.lines.FillA(Rect{min(x0, x), y + 1, max(x0, x) - min(x0, x), 1}, gray(1), float32(.3*shown))
	}
	// The letters come one by one.
	text := func(t []string, x float64, base, from, gone int, rightTo bool) {
		if l.face == nil {
			return
		}
		n := (i - from) * 2
		k := min(1, float64(gone-i)/7)
		if n <= 0 || k <= 0 {
			return
		}
		for j, s := range t {
			r := []rune(strings.ToUpper(s))
			at := x
			if rightTo {
				at -= l.face.Width(string(r), labelSize)
			}
			l.text.Text(l.face, string(r[:min(n, len(r))]), at, base+j*8, labelSize, gray(k))
			if n -= len(r); n <= 0 {
				return
			}
		}
	}
	const end = 181 // What stays until the end fades just before the film starts over.
	grow := func(from, to, gone int) (k, shown float64) {
		shown = min(1, float64(gone-i)/7)
		return min(1, float64(i-from)/float64(to-from)), shown
	}
	k, shown := grow(10, 16, 90)
	if shown > 0 {
		line(112, 206, l.atArmor, k, shown)
		text(l.armor, 210, l.atArmor+3, 16, 90, false)
	}
	if k, shown = grow(14, 20, 90); shown > 0 {
		line(112, 60, l.atKnee, k, shown)
		text(l.thrusters, 8, l.atKnee+2, 20, 90, false)
	}
	if k, shown = grow(62, 68, 141); shown > 0 {
		line(118, 64, l.atPower, k, shown)
		text(l.power, 8, l.atPower+2, 68, 141, false)
	}
	if k, shown = grow(118, 124, end); shown > 0 {
		line(122, 92, l.atHead, k, shown)
		text(l.name, 88, l.atHead+2, 122, end, true)
	}
	text(l.ability, 14, 284, 100, end, false)

	// The ruler, with a bar and two marks that wander along it.
	if k := ramp(12, 24, end); k > 0 {
		top, bottom := 98, 353
		c := gray(.62 * k)
		l.lines.Fill(Rect{236, top, 1, bottom - top}, c)
		l.lines.Fill(Rect{224, top, 12, 1}, c)
		l.lines.Fill(Rect{224, bottom - 1, 12, 1}, c)
		for y := top; y <= bottom; y += 3 {
			w := 3
			if (y-top)%30 == 0 {
				w = 6
				if n := (y - top) / 30; l.face != nil && n < len(l.marks) {
					l.lines.Text(l.face, l.marks[n], 250, y+2, 5, gray(.8*k))
				}
			}
			l.lines.Fill(Rect{241, y, w, 1}, gray(.5*k))
		}
		s := func(a, b float64) float64 { return math.Sin(float64(i)/180*2*math.Pi*a + b) }
		l.lines.Fill(Rect{231, 200 + int(90*s(1, 0)), 2, 44}, gray(.4*k))
		for _, y := range []int{215 + int(70*s(1, 1.6)), 250 + int(60*s(2, .4))} {
			for j := range 4 {
				l.lines.Fill(Rect{225 + j, y - 3 + j, 1, 7 - 2*j}, gray(.8*k))
			}
		}
	}
	if l.face != nil {
		for j, r := range l.table {
			for c, x := range [3]int{208, 236, 252} {
				if n := i - 62 - j*3 - c*8; n > 0 {
					l.lines.Text(l.face, r[c][:min(n, len(r[c]))], float64(x), 368+j*6, 5, gray(.75*min(1, float64(end-i)/7)))
				}
			}
		}
	}

	// The picture boxes: first the frame opens, then the picture comes.
	box := func(r Rect, p *image.NRGBA, from, gone int) {
		k := min(1, float64(i-from)/8)
		shown := min(1, float64(gone-i)/7)
		if k <= 0 || shown <= 0 {
			return
		}
		w, h := int(float64(r.W)*k), int(float64(r.H)*k)
		seen := max(0, min(1, float64(i-from-7)/6)) * shown
		for y := range p.Rect.Dy() {
			for x := range p.Rect.Dx() {
				o, q := out.Pix[out.PixOffset(r.X+1+x, r.Y+1+y):][:3], p.Pix[p.PixOffset(x, y):][:3]
				for c := range o {
					o[c] = byte(float64(o[c]) + (float64(q[c])-float64(o[c]))*seen)
				}
			}
		}
		l.lines.Border(Rect{r.X + (r.W-w)/2, r.Y + (r.H-h)/2, w, h}, 1, gray(.95*shown))
	}
	box(Rect{191, 12, 74, 52}, l.head, 18, 98)
	box(Rect{14, 222, 43, 52}, l.core, 90, end)

	for j := range W * H {
		a, b := float32(l.lines.Pix[j]&255)/255, float32(l.text.Pix[j]&255)/255
		if a == 0 && b == 0 {
			continue
		}
		o := out.Pix[j*4:][:3]
		for c, v := range [3][2]float32{{160, 252}, {222, 250}, {240, 205}} {
			x := float32(o[c])
			x += (v[0] - x) * a
			x += (v[1] - x) * b
			o[c] = byte(x + .5)
		}
	}
	return out
}
