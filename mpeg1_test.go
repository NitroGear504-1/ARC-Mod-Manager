// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"bytes"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// needFFmpeg skips a test that compares with another decoder.
func needFFmpeg(t *testing.T) string {
	p, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("there is no ffmpeg to compare with")
	}
	return p
}

func planePSNR(a, b []byte) float64 {
	e := 0.0
	for i := range a {
		d := float64(a[i]) - float64(b[i])
		e += d * d
	}
	if e == 0 {
		return 99
	}
	return 10 * math.Log10(255*255*float64(len(a))/e)
}

// TestVideoCodes checks that no code starts like another one, and that all fit.
func TestVideoCodes(t *testing.T) {
	ac := []vlc{{2, 2}, {1, 6}}
	for _, l := range mpAC {
		for _, c := range l {
			ac = append(ac, vlc{c.code << 1, c.n + 1}, vlc{c.code<<1 | 1, c.n + 1})
		}
	}
	all := [][]vlc{mpDCY[:], mpDCC[:], mpCBP[:], mpMotion[:], mpStep[:], ac}
	for _, l := range mpKinds[1:] {
		var c []vlc
		for _, x := range l {
			c = append(c, x.vlc)
		}
		all = append(all, c)
	}
	for k, l := range all {
		for i, a := range l {
			for j, b := range l {
				if i != j && a.n <= b.n && b.code>>(b.n-a.n) == a.code {
					t.Fatalf("table %d: codes %d and %d start the same", k, i, j)
				}
			}
		}
	}
}

func filmES(t testing.TB, path string) []byte {
	f, err := OpenFilm(path)
	if err != nil {
		t.Fatal(err)
	}
	return f.Video.es[:len(f.Video.es)-16]
}

func TestVideoDecoder(t *testing.T) {
	ff := needFFmpeg(t)
	files, _ := filepath.Glob(filepath.Join(gameDir, "*.sfd"))
	if len(files) == 0 {
		t.Skip("no films")
	}
	for _, f := range files {
		es := filmES(t, f)
		v, err := NewVideo(es)
		if err != nil {
			t.Fatal(f, err)
		}
		cmd := exec.Command(ff, "-v", "error", "-f", "mpegvideo", "-i", "-", "-fps_mode", "passthrough", "-pix_fmt", "yuv420p", "-f", "rawvideo", "-")
		cmd.Stdin = bytes.NewReader(es)
		out, _ := cmd.StdoutPipe()
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		n, worst := 0, 99.0
		buf := make([]byte, v.W*v.H*3/2)
		for ; ; n++ {
			if _, err := io.ReadFull(out, buf); err != nil {
				break
			}
			p, err := v.Frame(n)
			if err != nil {
				t.Fatal(f, n, err)
			}
			worst = min(worst, planePSNR(p.flat(v.W, v.H), buf))
		}
		cmd.Wait()
		t.Logf("%s: %d x %d, %d pictures, worst %.1f dB", filepath.Base(f), v.W, v.H, n, worst)
		if n != v.Len() || worst < 45 {
			t.Errorf("%s: %d pictures here, %d there, worst %.1f dB", f, v.Len(), n, worst)
		}
		// Any order gives the same pictures.
		w, _ := NewVideo(es)
		for _, i := range []int{n - 1, 0, n / 2, n/2 + 1, n/2 - 1, 16, 14, 13, 3, n / 3} {
			a, _ := v.Frame(i)
			x := a.flat(v.W, v.H)
			w.Frame((i * 7) % n)
			b, err := w.Frame(i)
			if err != nil || !bytes.Equal(x, b.flat(v.W, v.H)) {
				t.Errorf("%s: picture %d depends on the one before", f, i)
			}
		}
	}
}

func (f *yuv) flat(w, h int) []byte {
	var o []byte
	for y := range h {
		o = append(o, f.y[y*f.w:][:w]...)
	}
	for _, p := range [][]byte{f.u, f.v} {
		for y := range h / 2 {
			o = append(o, p[y*f.w/2:][:w/2]...)
		}
	}
	return o
}

func BenchmarkVideo(b *testing.B) {
	v, _ := NewVideo(filmES(b, filepath.Join(gameDir, "MissionSetup_background.sfd")))
	for i := range b.N {
		v.Frame(i % v.Len())
	}
}
