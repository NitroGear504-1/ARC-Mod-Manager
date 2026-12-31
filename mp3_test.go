// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func compareMP3(t *testing.T, name string, d []byte) {
	t.Helper()
	start := time.Now()
	ch, _, err := DecodeMP3(d)
	if err != nil {
		t.Error(name, err)
		return
	}
	took := time.Since(start)
	f := filepath.Join(t.TempDir(), "x.mp3")
	os.WriteFile(f, d, 0o644)
	raw, err := exec.Command("ffmpeg", "-v", "quiet", "-flags2", "+skip_manual", "-f", "mp3", "-i", f, "-f", "f32le", "-").Output()
	if err != nil {
		t.Fatal(err)
	}
	n := min(len(raw)/4/len(ch), len(ch[0]))
	best, lag := -100.0, 0
	for _, l := range []int{0, 1105, 1152, -1152, -1105} {
		sig, noise := 1e-12, 1e-12
		for k := 2304; k < n; k++ {
			if k+l < 0 || k+l >= len(ch[0]) {
				continue
			}
			for c := range ch {
				x := float64(math.Float32frombits(le.Uint32(raw[4*(k*len(ch)+c):])))
				e := x - float64(ch[c][k+l])
				sig += x * x
				noise += e * e
			}
		}
		if v := 10 * math.Log10(sig/noise); v > best {
			best, lag = v, l
		}
	}
	t.Logf("%s: %.0f dB, lag %d, %d samples in %v", name, best, lag, len(ch[0]), took)
	if best < 70 {
		t.Error("differs from FFmpeg")
	}
}

func TestMP3(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip()
	}
	for _, f := range []string{"music.fsb", "streaming_FX.fsb"} {
		b, err := OpenBank(filepath.Join(gameDir, f))
		if err != nil {
			t.Skip()
		}
		for i, s := range b.Sounds {
			if i%7 != 0 {
				continue
			}
			d, _ := b.Read(s)
			d = d[:min(len(d), 1500000)]
			l := mp3Streams(d, s.Channels)
			for p := 0; p < len(l); p += 5 {
				compareMP3(t, s.Name, l[p])
			}
		}
	}
	for _, o := range [][]string{{"-b:a", "48k", "-ar", "32000"}, {"-q:a", "2"}, {"-b:a", "96k", "-ac", "1"}, {"-b:a", "64k", "-ar", "44100"}} {
		f := filepath.Join(t.TempDir(), "y.mp3")
		a := append([]string{"-v", "error", "-y", "-f", "lavfi", "-i", "aevalsrc=0.4*sin(700*t*t)+0.3*random(0)*lt(mod(t\\,0.3)\\,0.02)|0.4*sin(440*t)+0.2*random(1)*lt(mod(t\\,0.21)\\,0.01):d=6:s=44100"}, o...)
		if out, err := exec.Command("ffmpeg", append(a, "-write_xing", "0", "-id3v2_version", "0", f)...).CombinedOutput(); err != nil {
			t.Fatal(string(out))
		}
		d, _ := os.ReadFile(f)
		compareMP3(t, o[1], d)
	}
}
