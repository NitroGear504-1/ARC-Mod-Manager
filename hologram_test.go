// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"path/filepath"
	"testing"
)

// Every suit has a hologram with the same size, clear around the figure.
func TestHologram(t *testing.T) {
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
		im, err := a.suitStill(a.packages[0], "")
		if err != nil {
			t.Fatal(err)
		}
		if im.Rect.Dx() != holoW || im.Rect.Dy() != holoH {
			t.Error(n, im.Rect)
		}
		solid := 0
		for y := range holoH {
			for x := range holoW {
				a := im.NRGBAAt(x, y).A
				if a > 128 {
					solid++
				}
				if a > 60 && (x < 3 || y < 3 || x >= holoW-3 || y >= holoH-3) {
					t.Fatal(n, "is cut off at", x, y)
				}
			}
		}
		if c := im.NRGBAAt(holoW/2, holoH/3); solid < holoW*holoH/5 || c.A < 120 || c.B < c.R {
			t.Error(n, solid, c)
		}
	}
	pic := filepath.Join(t.TempDir(), "own.png")
	writePicture(t, pic, 256)
	if im, err := (&App{}).suitStill(nil, pic); err != nil || im.Rect.Dx() != 256 {
		t.Error(err)
	}
}
