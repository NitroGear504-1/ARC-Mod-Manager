// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// xmaFile wraps packets so that FFmpeg reads them.
func xmaFile(d []byte, ch, rate int) []byte {
	h := make([]byte, 60)
	copy(h, "RIFF")
	copy(h[8:], "WAVEfmt ")
	le.PutUint32(h[16:], 32)
	f := h[20:]
	le.PutUint16(f, 0x165)
	le.PutUint16(f[2:], 16)
	le.PutUint16(f[8:], 1)
	le.PutUint32(f[16:], uint32(rate))
	f[29] = byte(ch)
	copy(h[52:], "data")
	le.PutUint32(h[56:], uint32(len(d)))
	return append(h, d...)
}

func TestSounds(t *testing.T) {
	l, _ := filepath.Glob(filepath.Join(gameDir, "*.fsb"))
	ff, _ := exec.LookPath("ffmpeg")
	for _, f := range l {
		b, err := OpenBank(f)
		if err != nil {
			t.Fatal(f, err)
		}
		out := filepath.Join(t.TempDir(), "x.fsb")
		w, _ := os.Create(out)
		if err := b.Build(w, nil); err != nil {
			t.Fatal(err)
		}
		w.Close()
		if !same(t, f, out) {
			t.Error("bank differs", f)
		}
		worst, n, cut := 1e9, 0, 0
		for i, s := range b.Sounds {
			d, err := b.Read(s)
			if err != nil {
				t.Fatal(err)
			}
			if s.Codec == "?" {
				t.Error("codec", s.Name)
			}
			if s.Codec == "MP3" {
				if l := mp3Streams(d, s.Channels); len(l[0]) < len(d)/len(l)*9/10 {
					t.Error("mp3", s.Name)
				}
				continue
			}
			ch, err := DecodeXMA(d, s.Channels, s.Rate, 0)
			if err != nil {
				t.Error(filepath.Base(f), s.Name, err)
				continue
			}
			if len(ch[0]) < s.Samples-1024 {
				cut++
				t.Log("short", s.Name, len(ch[0]), s.Samples)
			}
			if ff == "" || i%4 != 0 && len(b.Sounds) > 8 {
				continue
			}
			in := filepath.Join(t.TempDir(), "x.wav")
			os.WriteFile(in, xmaFile(d, s.Channels, s.Rate), 0o644)
			raw, err := exec.Command(ff, "-v", "quiet", "-i", in, "-f", "f32le", "-").Output()
			if err != nil {
				t.Fatal("ffmpeg", err)
			}
			sig, noise := 0.0, 0.0
			m := min(len(raw)/4/s.Channels, len(ch[0]))
			if m < len(ch[0])-1024 {
				t.Log("ffmpeg has less", s.Name, m, len(ch[0]))
			}
			for k := 0; k < m; k++ {
				for c := range ch {
					x := float64(math.Float32frombits(le.Uint32(raw[4*(k*s.Channels+c):])))
					e := x - float64(ch[c][k])
					sig += x * x
					noise += e * e
				}
			}
			db := 10 * math.Log10((sig+1e-12)/(noise+1e-12))
			if db < 60 && sig > 1e-6 {
				t.Errorf("%s %s: %.1f dB", filepath.Base(f), s.Name, db)
			}
			if sig > 1e-6 {
				worst = min(worst, db)
			}
			n++
		}
		t.Logf("%s: %d sounds, %d compared, at least %.0f dB, %d short", filepath.Base(f), len(b.Sounds), n, worst, cut)
	}
}

// The fast transform is the same as the formula.
func TestIMDCT(t *testing.T) {
	const n = 128
	in, out := make([]float32, n), make([]float32, n)
	for i := range in {
		in[i] = float32(math.Sin(float64(i * i)))
	}
	newIMDCT(n, 1).run(out, in)
	for i := range out {
		sum := 0.0
		for k := range in {
			sum -= float64(in[k]) * math.Cos(math.Pi*float64((2*(i+n/2)+1+n)*(2*k+1))/(4*n))
		}
		if math.Abs(sum-float64(out[i])) > 1e-4 {
			t.Fatal(i, sum, out[i])
		}
	}
}
