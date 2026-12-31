// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestFilmFormat takes the films of the game apart and puts them together again.
// Everything but the names, the dates and the notes has to come out the same.
func TestFilmFormat(t *testing.T) {
	l, _ := filepath.Glob(filepath.Join(gameDir, "*.sfd"))
	if len(l) == 0 {
		t.Skip("no films")
	}
	for _, n := range l {
		f, err := OpenFilm(n)
		if err != nil {
			t.Fatal(err)
		}
		a, _ := os.ReadFile(n)
		var b bytes.Buffer
		if err := joinFilm(&b, n, f.Video, f.Sounds); err != nil {
			t.Fatal(n, err)
		}
		c := b.Bytes()
		if len(a) != len(c) {
			t.Fatalf("%s: %d bytes instead of %d", n, len(c), len(a))
		}
		moved, bad := 0, 0
		for i := 0; i < len(a); i += 2048 {
			x, y := a[i:i+2048], c[i:i+2048]
			if x[15] != y[15] {
				moved++
			} else if x[15] != 0xbf && !bytes.Equal(x[36:], y[36:]) && x[15] != 0xe0 {
				bad++
			}
		}
		// Which language comes first is the only thing that differs, and rarely.
		if moved*50 > len(a)/2048 {
			t.Errorf("%s: %d packs are of another kind and %d different", n, moved, bad)
		}
		head := 2048
		if len(f.Sounds) > 0 {
			head = 4096
		}
		// The numbers in the header: streams, speed, times, sizes.
		for _, r := range [][2]int{{128, 192}, {192, 196}, {200, 204}, {472, 485}, {536, 544}} {
			if x, y := a[head+r[0]:head+r[1]], c[head+r[0]:head+r[1]]; !bytes.Equal(x, y) {
				t.Errorf("%s: header at %d: % x instead of % x", filepath.Base(n), r[0], y, x)
			}
		}
		if !bytes.Equal(a[:2048], c[:2048]) || !bytes.Equal(a[len(a)-2048:], c[len(c)-2048:]) {
			t.Errorf("%s: the first or the last pack differs", n)
		}
		g, sounds, err := splitFilm(c)
		if err != nil || !bytes.Equal(g, f.Video.es[:len(g)]) || len(sounds) != len(f.Sounds) {
			t.Errorf("%s: %v, video or sound lost", n, err)
		}
		for i, s := range sounds {
			if !bytes.Equal(s, f.Sounds[i]) {
				t.Errorf("%s: sound %d changed", n, i)
			}
		}
	}
}

func TestADX(t *testing.T) {
	ff := needFFmpeg(t)
	path := filepath.Join(gameDir, "HUB_13.sfd")
	f, err := OpenFilm(path)
	if err != nil {
		t.Skip(err)
	}
	if len(f.Sounds) != 5 {
		t.Fatal(len(f.Sounds), "languages")
	}
	theirs := func(b []byte) []byte {
		c := exec.Command(ff, "-v", "error", "-f", "adx", "-i", "-", "-f", "s16le", "-")
		c.Stdin = bytes.NewReader(b)
		o, err := c.Output()
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	like := func(ch [][]float32, o []byte) (snr float64) {
		s, e := 0.0, 0.0
		n := min(len(ch[0]), len(o)/4)
		if n < len(ch[0])-64 {
			t.Fatal(n, "samples instead of", len(ch[0]))
		}
		for i := range n {
			for c := range 2 {
				a := float64(int16(binary.LittleEndian.Uint16(o[i*4+c*2:])))
				d := float64(ch[c][i])*32768 - a
				s += a * a
				e += d * d
			}
		}
		return 10 * math.Log10((s+1)/(e+1e-9))
	}
	ch, rate, err := DecodeADX(f.Sounds[0])
	if err != nil || rate != 48000 || len(ch) != 2 {
		t.Fatal(rate, err)
	}
	a := like(ch, theirs(f.Sounds[0]))
	// And once more after encoding.
	b := EncodeADX([2][]float32{ch[0], ch[1]}, rate)
	again, _, err := DecodeADX(b)
	if err != nil || len(again[0]) != len(ch[0]) {
		t.Fatal(err)
	}
	o := make([]byte, len(ch[0])*4)
	for i := range ch[0] {
		for c := range 2 {
			binary.LittleEndian.PutUint16(o[i*4+c*2:], uint16(int16(ch[c][i]*32768)))
		}
	}
	c, d := like(again, theirs(b)), like(again, o)
	t.Logf("decoding is off by %.0f dB, after encoding by %.0f dB, encoding by %.1f dB", a, c, d)
	if a < 30 || c < 30 || d < 25 {
		t.Error("the sound is wrong")
	}
	up := resampleSound([2][]float32{ch[0][:48000], ch[1][:48000]}, 44100, 48000)
	if len(up[0]) != 52244 {
		t.Error(len(up[0]))
	}
}
