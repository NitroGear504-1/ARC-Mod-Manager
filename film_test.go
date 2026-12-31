// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// waitFor draws until something is there.
func (s *screen) waitFor(what string, ok func() bool) {
	s.t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		s.step(Input{X: s.x, Y: s.y})
		if ok() {
			return
		}
	}
	s.t.Fatal("no " + what)
}

func testWAV(t *testing.T, path string, rate int, seconds float64) {
	n := int(float64(rate) * seconds)
	l := make([]float32, n)
	for i := range l {
		l[i] = .5 * float32(math.Sin(float64(i)*440*2*math.Pi/float64(rate)))
	}
	if err := os.WriteFile(path, wavBytes([][]float32{l, l}, rate), 0o644); err != nil {
		t.Fatal(err)
	}
}

func meanOf(im *image.NRGBA, r image.Rectangle) (c [3]float64) {
	n := 0.0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			for k := range c {
				c[k] += float64(im.Pix[im.PixOffset(x, y)+k])
			}
			n++
		}
	}
	for k := range c {
		c[k] /= n
	}
	return
}

func filmPicture(t *testing.T, f *Film, i int) *image.NRGBA {
	t.Helper()
	p, err := f.Video.Frame(i)
	if err != nil {
		t.Fatal(err)
	}
	im := image.NewNRGBA(image.Rect(0, 0, f.Video.W, f.Video.H))
	p.Paint(im)
	return im
}

func TestMakeFilm(t *testing.T) {
	dir := t.TempDir()
	a := NewApp(dir)
	a.cfg.Working = dir
	quiet := func(string) {}
	at := func(n string) string { return filepath.Join(dir, n) }
	// A red figure with nothing around it.
	im := image.NewNRGBA(image.Rect(0, 0, 200, 400))
	for y := 100; y < 300; y++ {
		for x := 50; x < 150; x++ {
			im.SetNRGBA(x, y, color.NRGBA{200, 30, 20, 255})
		}
	}
	os.WriteFile(at("still.png"), pngBytes(im), 0o644)
	suit := filmPlan{Files: []string{at("still.png")}, W: suitFilmW, H: suitFilmH, Blue: true, Seconds: 6}
	if err := a.MakeFilm(suit, at("still.sfd"), quiet); err != nil {
		t.Fatal(err)
	}
	f, err := OpenFilm(at("still.sfd"))
	if err != nil {
		t.Fatal(err)
	}
	if f.Video.Len() != 180 || f.Video.W != 272 || f.Video.H != 448 || f.Video.Rate != 4 || len(f.Sounds) != 0 {
		t.Error("the still film has", f.Video.Len(), f.Video.W, f.Video.H, f.Video.Rate, len(f.Sounds))
	}
	for _, i := range []int{0, 1, 90, 179} {
		p := filmPicture(t, f, i)
		c, b := meanOf(p, image.Rect(110, 180, 160, 260)), meanOf(p, image.Rect(4, 200, 20, 240))
		if math.Abs(c[0]-200) > 4 || math.Abs(c[1]-30) > 4 || math.Abs(c[2]-20) > 4 || b[2] < 60 || b[0] > 12 {
			t.Error("picture", i, "has the colors", c, b)
		}
	}
	t.Logf("a still film has %d bytes", f.Size)

	// A sequence, whose order goes by its numbers, with a sound for all languages.
	var files []string
	for i := range 12 {
		p := image.NewNRGBA(image.Rect(0, 0, 160, 96))
		for k := range p.Pix {
			p.Pix[k] = byte(20 * (i + 1))
		}
		for k := 3; k < len(p.Pix); k += 4 {
			p.Pix[k] = 255
		}
		n := at("f" + itoa(i) + ".png")
		os.WriteFile(n, pngBytes(p), 0o644)
		files = append([]string{n}, files...)
	}
	testWAV(t, at("tone.wav"), 44100, 3)
	seq := filmPlan{Files: files, W: 160, H: 96, Sound: soundFile, SoundFile: at("tone.wav"), All: true}
	if err := a.MakeFilm(seq, at("seq"), quiet); err != nil {
		t.Fatal(err)
	}
	f, err = OpenFilm(at("seq.sfd"))
	if err != nil {
		t.Fatal(err)
	}
	if f.Video.Len() != 12 || len(f.Sounds) != 5 {
		t.Fatal(f.Video.Len(), len(f.Sounds))
	}
	for i := range 12 {
		if c := meanOf(filmPicture(t, f, i), image.Rect(0, 0, 160, 96)); math.Abs(c[1]-float64(20*(i+1))) > 3 {
			t.Error("picture", i, "is", c)
		}
	}
	ch, rate, err := DecodeADX(f.Sounds[4])
	if err != nil || rate != 48000 || len(ch[0]) != 19219 {
		t.Error("the sound has", len(ch[0]), rate, err)
	}
	for i := 2000; i < 18000; i++ {
		if d := float64(ch[0][i]) - .5*math.Sin(float64(i)*440*2*math.Pi/48000); math.Abs(d) > .02 {
			t.Fatal("the sound is off at", i, "by", d)
		}
	}
	// A GIF keeps its times.
	g := &gif.GIF{Config: image.Config{Width: 64, Height: 48}}
	pal := color.Palette{color.Black, color.White, color.Transparent}
	for i := range 2 {
		p := image.NewPaletted(image.Rect(0, 0, 64, 48), pal)
		for k := range p.Pix {
			p.Pix[k] = byte(i)
		}
		g.Image, g.Delay, g.Disposal = append(g.Image, p), append(g.Delay, 50), append(g.Disposal, gif.DisposalNone)
	}
	var b bytes.Buffer
	if err := gif.EncodeAll(&b, g); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(at("a.gif"), b.Bytes(), 0o644)
	if err := a.MakeFilm(filmPlan{Files: []string{at("a.gif")}, W: 64, H: 48}, at("gif.sfd"), quiet); err != nil {
		t.Fatal(err)
	}
	f, _ = OpenFilm(at("gif.sfd"))
	if f.Video.Len() != 30 || meanOf(filmPicture(t, f, 13), image.Rect(0, 0, 64, 48))[0] > 5 || meanOf(filmPicture(t, f, 16), image.Rect(0, 0, 64, 48))[0] < 250 {
		t.Error("the GIF became", f.Video.Len(), "pictures")
	}
	for _, p := range []filmPlan{{}, {Files: files, W: 100, H: 100}, {Files: []string{at("tone.wav")}, W: 64, H: 48}, {Files: []string{at("none.png")}, W: 64, H: 48},
		{Files: []string{at("gif.sfd")}, W: 64, H: 48}, {Files: files[:1], W: 64, H: 48, Seconds: math.NaN()}} {
		if err := a.MakeFilm(p, at("gif.sfd"), quiet); err == nil {
			t.Errorf("%v made a film", p)
		} else {
			t.Log(err)
		}
	}
	os.WriteFile(at("bad.sfd"), []byte("no film"), 0o644)
	if _, err := OpenFilm(at("bad.sfd")); err == nil {
		t.Error("text is a film")
	}

	ff := needFFmpeg(t)
	for _, n := range []string{"still.sfd", "seq.sfd", "gif.sfd"} {
		if o, err := exec.Command(ff, "-v", "error", "-i", at(n), "-f", "null", "-").CombinedOutput(); err != nil || len(o) > 0 {
			t.Errorf("ffmpeg says about %s: %s %v", n, o, err)
		}
	}
	// Any video.
	if o, err := exec.Command(ff, "-v", "error", "-f", "lavfi", "-i", "testsrc=size=642x360:rate=25:duration=2", "-f", "lavfi", "-i", "sine=duration=2", "-pix_fmt", "yuv420p", at("v.mp4")).CombinedOutput(); err != nil {
		t.Skip("no mp4 here: ", string(o))
	}
	if err := a.MakeFilm(filmPlan{Files: []string{at("v.mp4")}, W: 720, H: 408, Sound: soundSource}, at("v.sfd"), quiet); err != nil {
		t.Fatal(err)
	}
	f, _ = OpenFilm(at("v.sfd"))
	if n := f.Video.Len(); n < 59 || n > 61 || len(f.Sounds) != 1 {
		t.Error("the mp4 became", n, "pictures and", len(f.Sounds), "sounds")
	}
	if a.findFFmpeg() == "" {
		t.Error("ffmpeg is not found")
	}
}

// Damaged films must not stop the program.
func TestBrokenFilms(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(gameDir, "Evolution_Suit_TinCans.sfd"))
	if err != nil {
		t.Skip("no films")
	}
	b = b[:400000]
	x := uint32(1)
	for round := range 60 {
		c := append([]byte(nil), b[:len(b)-round*1000]...)
		for range 1 + round*5 {
			x = x*1664525 + 1013904223
			c[int(x>>4)%len(c)] = byte(x >> 24)
		}
		video, sounds, err := splitFilm(c)
		if err != nil {
			continue
		}
		for _, s := range sounds {
			DecodeADX(s)
		}
		v, err := NewVideo(video)
		if err != nil {
			continue
		}
		im := image.NewNRGBA(image.Rect(0, 0, v.W, v.H))
		for i := range v.Len() {
			p, err := v.Frame(i)
			if err != nil {
				t.Fatal(err)
			}
			p.Paint(im)
		}
	}
}

func TestFilms(t *testing.T) {
	a := testApp(t, "IronMan_TinCan.pkg", "Evolution_Suit_TinCans.sfd", "logo_criware.sfd")
	s := newScreen(t, a, 1600, 940, 1)
	g, game := s.g, a.game
	before := tree(t, game)
	s.pf.folder = game
	// Without a game first.
	s.pf.files = []string{filepath.Join(game, "logo_criware.sfd")}
	s.click("open film")
	has := func() int { g.film.mu.Lock(); defer g.film.mu.Unlock(); return g.film.has }
	shown := func() bool { return g.film != nil && has() >= 0 }
	s.waitFor("picture", shown)
	s.shot("60-film-home")
	s.click("dialog/Close")
	if g.film != nil || g.player.Playing() {
		t.Error("the film goes on")
	}
	s.click("open game")
	s.click("page/Films")
	s.label("Evolution_Suit_TinCans.sfd")
	s.waitFor("picture", shown)
	s.waitFor("second picture", func() bool { return g.film.picture() > 3 && has() > 3 })
	s.click("film play")
	if g.film.on {
		t.Error("the film does not stop")
	}
	n := g.film.picture()
	s.click("film >")
	s.click("film >")
	s.click("film <")
	if g.film.picture() != n+1 {
		t.Errorf("picture %d instead of %d", g.film.picture(), n+1)
	}
	s.waitFor("next picture", func() bool { return has() == n+1 })
	s.shot("61-films")
	s.click("film png")
	s.sees("Saved ")
	l, _ := filepath.Glob(filepath.Join(a.extractedDir(), "Films", "*", "*.png"))
	if len(l) != 1 {
		t.Fatal(l)
	}
	s.click("film place")
	if p := g.film.picture(); p < 85 || p > 95 {
		t.Error("the middle is", p)
	}
	s.click("film pngs")
	s.sees("Saved 180 pictures")
	pics, _ := filepath.Glob(filepath.Join(a.extractedDir(), "Films", "*", "Pictures", "*.png"))
	if len(pics) != 180 {
		t.Fatal(len(pics), "pictures")
	}
	// The sound sets the pace.
	s.label("logo_criware.sfd")
	s.waitFor("picture", shown)
	buf := make([]int16, 48000)
	g.player.fill(buf)
	g.player.fill(buf)
	s.step(Input{})
	if p := g.film.picture(); p < 29 || p > 60 {
		t.Error("after a second it shows", p)
	}
	s.click("film wav")
	s.sees("Saved ")

	// And back to a film.
	s.pf.files = pics
	s.click("make film")
	s.shot("62-make-empty")
	s.click("source browse")
	s.waitFor("source", func() bool { _, ok := g.labels["180 pictures from Evolution_Suit_TinCans 00001.png"]; return ok })
	s.shot("63-make")
	s.pf.save = filepath.Join(t.TempDir(), "Again.sfd")
	s.click("dialog/Make film")
	s.sees("Saved ")
	f, err := OpenFilm(s.pf.save)
	if err != nil {
		t.Fatal(err)
	}
	old, _ := OpenFilm(filepath.Join(game, "Evolution_Suit_TinCans.sfd"))
	x, y := filmPicture(t, old, 77), filmPicture(t, f, 77)
	if q := psnr(x, y, 1); f.Video.Len() != 180 || q < 38 {
		t.Errorf("the new film has %d pictures and is off by %.1f dB", f.Video.Len(), q)
	}
	// From the suit window, with a picture.
	s.step(Input{Drop: []string{filepath.Join(game, "IronMan_TinCan.pkg")}})
	s.click("save suit")
	s.click("suit film made/A film file")
	s.click("film show")
	s.waitFor("picture", shown)
	s.click("dialog/Close")
	if len(g.dialogs) != 1 {
		t.Fatal(len(g.dialogs), "dialogs")
	}
	s.click("film make")
	s.step(Input{Drop: pics[:1]})
	s.waitFor("source", func() bool { _, ok := g.labels["A single picture, 272 x 448"]; return ok })
	s.fill("film seconds", "0")
	s.click("dialog/Make film")
	s.sees("The film can last from")
	s.fill("film seconds", "2")
	s.shot("64-make-suit")
	s.pf.save = filepath.Join(t.TempDir(), "Mine.sfd")
	s.click("dialog/Make film")
	if len(g.dialogs) != 1 {
		t.Fatal(len(g.dialogs), "dialogs")
	}
	s.shot("65-suit")
	port := t.TempDir()
	s.fill("suit name", "Mine")
	s.fill("suit game", port)
	s.click("dialog/Save suit")
	if b, err := os.ReadFile(filepath.Join(port, "Suits", "Mine", "Mine.sfd")); err != nil || len(b) < 10000 {
		t.Error("the film is not with the suit", err)
	}
	for f, h := range tree(t, game) {
		if before[f] != h {
			t.Errorf("%s changed", f)
		}
	}
}
