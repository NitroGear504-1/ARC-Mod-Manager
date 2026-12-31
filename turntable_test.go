// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"image"
	"math"
	"path/filepath"
	"testing"
)

// Every suit stands with its arms down, fits in the picture and shows its lights.
func TestTurntable(t *testing.T) {
	l, _ := filepath.Glob(filepath.Join(gameDir, "IronMan*.pkg"))
	if len(l) == 0 {
		t.Skip("no suits")
	}
	for _, n := range l {
		a := NewApp(t.TempDir())
		a.cfg.Working = t.TempDir()
		if _, err := a.OpenSingle(n); err != nil {
			t.Fatal(err)
		}
		for _, colors := range []bool{false, true} {
			tt, err := a.newTurntable(a.packages[0], colors)
			if err != nil {
				t.Fatal(n, err)
			}
			for _, angle := range []float64{0, 1.2, 3, 5} {
				im := tt.Frame(angle)
				lo, hi, on := image.Pt(turnW, turnH), image.Point{}, 0
				for i, x := range tt.id {
					if x >= 0 {
						p := image.Pt(i%turnW, i/turnW)
						lo, hi = image.Pt(min(lo.X, p.X), min(lo.Y, p.Y)), image.Pt(max(hi.X, p.X), max(hi.Y, p.Y))
						on++
					}
				}
				if lo.X < 6 || lo.Y < 6 || hi.X > turnW-7 || hi.Y > turnH-7 || on < turnW*turnH/10 || hi.Y-lo.Y < turnH*7/10 {
					t.Errorf("%s: it goes from %v to %v and has %d points", filepath.Base(n), lo, hi, on)
				}
				if c := meanOf(im, image.Rect(0, 0, 8, 8)); c[2] < 55 || c[0] > 10 {
					t.Error("the corner is", c)
				}
			}
		}
	}
	a := testApp(t, "CoreGameCode.pkg")
	if _, err := a.newTurntable(a.packages[0], false); err == nil {
		t.Error("a package without a suit made a film")
	}
}

// The suit moves like in the films of the game: at every picture theirs is closest
// to ours at the same time, and not to a suit that is turned further or less.
func TestTurnLikeGame(t *testing.T) {
	a := testApp(t, "IronMan_TinCan.pkg", "Evolution_Suit_TinCans.sfd")
	f, err := OpenFilm(filepath.Join(a.game, "Evolution_Suit_TinCans.sfd"))
	if err != nil {
		t.Fatal(err)
	}
	tt, err := a.newTurntable(a.pkg("IronMan_TinCan.pkg"), false)
	if err != nil {
		t.Fatal(err)
	}
	like := func(x, y *image.NRGBA) (sum float64) { // The colors differ, so only the shape of the light counts.
		var p, q []float64
		for y0 := 16; y0 < 432; y0 += 8 {
			for x0 := 56; x0 < 216; x0 += 5 {
				r := image.Rect(x0, y0, x0+5, y0+8)
				p, q = append(p, meanOf(x, r)[1]), append(q, meanOf(y, r)[1])
			}
		}
		var mp, mq, pp, qq float64
		for i := range p {
			mp, mq = mp+p[i]/float64(len(p)), mq+q[i]/float64(len(q))
		}
		for i := range p {
			sum += (p[i] - mp) * (q[i] - mq)
			pp += (p[i] - mp) * (p[i] - mp)
			qq += (q[i] - mq) * (q[i] - mq)
		}
		return sum / math.Sqrt(pp*qq)
	}
	good, all := 0, 0
	for i := 2; i < 180; i += 4 {
		x := filmPicture(t, f, i)
		at := turnAngle(i)
		mine := like(x, tt.Frame(at*math.Pi/180))
		all++
		if mine > like(x, tt.Frame((at+45)*math.Pi/180)) && mine > like(x, tt.Frame((at-45)*math.Pi/180)) {
			good++
		} else {
			t.Logf("picture %d at %.0f degrees", i, at)
		}
	}
	t.Logf("%d of %d pictures", good, all)
	if good < all*85/100 {
		t.Error("the suit turns in another way")
	}
}

// The labels tell about the suit, come and go, and can be left out.
func TestSuitLabels(t *testing.T) {
	a := testApp(t, "IronMan_TinCan.pkg")
	a.font = testFont(t, "segoeuib.ttf", "LiberationSans-Bold.ttf")
	p := a.pkg("IronMan_TinCan.pkg")
	for _, name := range []string{"", "Gold Mark I", "A name that is far too long to fit into any of these lines", "\u0416\u0435\u043b\u0435\u0437\u043d\u044b\u0439 \u4eba"} {
		tt, err := a.newTurntable(p, false)
		if err != nil {
			t.Fatal(err)
		}
		s := SuitInfo{Name: name}
		s.Parts[0] = "Hulkbuster"
		l := a.newLabels(tt, p, s)
		if l.armor[0] != "Armor 5/5" || l.thrusters[0] != "Thrusters 1/5" || l.ability[1] != "Shield" || len(l.name) == 0 || len(l.name) > 2 {
			t.Errorf("%q: %v %v %v %v", name, l.armor, l.thrusters, l.ability, l.name)
		}
		for _, x := range l.name {
			if l.face.Width(x, labelSize) > 90 {
				t.Errorf("%q is too wide", x)
			}
		}
		base := tt.Frame(0)
		var changed [180]int
		for i := range changed {
			im := l.draw(base, i)
			for k := range im.Pix {
				changed[i] += max(int(im.Pix[k])-int(base.Pix[k]), int(base.Pix[k])-int(im.Pix[k]))
			}
		}
		if changed[0] != 0 || changed[60] < 100000 || changed[130] < 100000 || changed[179] >= changed[170] || changed[179] == 0 {
			t.Error("the labels change", changed[0], changed[60], changed[130], changed[170], changed[179])
		}
	}
	// Without a font there are still lines and boxes.
	a.font = nil
	tt, _ := a.newTurntable(p, false)
	a.newLabels(tt, p, SuitInfo{Name: "x"}).draw(tt.Frame(0), 100)
}
