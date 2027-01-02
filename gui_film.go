// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"errors"
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// filmView plays one film. The pictures are made in another thread.
type filmView struct {
	f     *Film
	loop  bool
	on    bool
	at    float64   // Where it is in seconds, when it stands or at since.
	since time.Time // When it was started.
	track int

	mu    sync.Mutex
	want  int
	has   int
	busy  bool
	im    *image.NRGBA
	spare *image.NRGBA
}

func (v *filmView) length() float64 { return float64(v.f.Video.Len()) / v.f.Video.FPS() }

func (v *filmView) now() float64 {
	if v.on {
		return v.at + time.Since(v.since).Seconds()
	}
	return v.at
}

func (v *filmView) picture() int {
	return max(0, min(v.f.Video.Len()-1, int(v.now()*v.f.Video.FPS()+1e-6)))
}

// ask has a picture made. The last one that was asked for counts.
func (v *filmView) ask(g *Gui, n int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.want = n
	if v.busy || v.has == n {
		return
	}
	v.busy = true
	go func() {
		for {
			v.mu.Lock()
			n, to := v.want, v.spare
			if n == v.has {
				v.busy = false
				v.mu.Unlock()
				return
			}
			v.spare = nil
			v.mu.Unlock()
			if to == nil {
				to = image.NewNRGBA(image.Rect(0, 0, v.f.Video.W, v.f.Video.H))
			}
			p, err := v.f.Video.Frame(n)
			if err == nil {
				p.Paint(to)
			}
			v.mu.Lock()
			v.im, v.spare, v.has = to, v.im, n
			v.mu.Unlock()
			g.pf.Wake()
		}
	}()
}

func (g *Gui) stopFilm() {
	if v := g.film; v != nil && v.on {
		v.at, v.on = min(v.now(), v.length()), false
	}
	g.player.Pause()
}

// seekFilm goes to a time, and plays on if it played.
func (g *Gui) seekFilm(t float64) {
	v := g.film
	v.at, v.since = max(0, min(t, v.length()-.5/v.f.Video.FPS())), time.Now()
	if _, all := g.player.Place(); all > 0 {
		g.player.Seek(v.at / all)
		if v.on && !g.player.Playing() {
			g.fail(g.player.Play())
		}
	}
}

func (g *Gui) playFilm() {
	v := g.film
	t := v.at
	if t >= v.length()-1/v.f.Video.FPS() {
		t = 0
	}
	v.on = true
	g.player.loop = false
	g.seekFilm(t)
}

// filmTrack loads the sound for a language.
func (g *Gui) filmTrack(i int) error {
	v := g.film
	v.track = i
	g.snd.cur = nil
	g.player.Load([2][]float32{}, filmSound)
	if i >= len(v.f.Sounds) {
		return nil
	}
	ch, rate, err := DecodeADX(v.f.Sounds[i])
	if err != nil {
		return err
	}
	g.player.Load(stereo(ch), rate)
	return nil
}

func (g *Gui) loadFilm(path string, done func()) {
	g.stopFilm()
	var f *Film
	g.run("Reading "+filepath.Base(path), func(func(string)) (err error) { f, err = OpenFilm(path); return }, func() {
		if f == nil {
			return
		}
		g.film = &filmView{f: f, has: -1, loop: f.Video.Len() < 400}
		g.fail(g.filmTrack(0))
		if done != nil {
			done()
		}
	})
}

// filmDialog shows a film wherever it is asked for.
func (g *Gui) filmDialog(path string) {
	old := g.film
	g.loadFilm(path, func() {
		end := func() {
			g.stopFilm()
			g.film = old
			if old != nil {
				g.fail(g.filmTrack(old.track))
			}
		}
		g.show(&dialog{title: filepath.Base(path), w: g.n(1000), h: g.n(720), done: end, draw: func(r Rect) {
			g.buttons(&r, "*Close", func() { g.closeDialog(); end() })
			g.drawFilm(r)
		}})
		g.playFilm()
	})
}

func (g *Gui) drawFilm(r Rect) {
	v, th := g.film, &g.th
	d := v.f.Video
	if v.on {
		// The sound sets the pace.
		if at, _ := g.player.Place(); g.player.Playing() && math.Abs(at-v.now()) > .06 {
			v.at, v.since = at, time.Now()
		}
		if v.now() >= v.length() {
			if v.loop {
				g.seekFilm(0)
			} else {
				g.stopFilm()
			}
		}
		g.again(12 * time.Millisecond)
	}
	low := r.Bottom(g.n(98), g.n(8))
	g.Fill(r, 0)
	n := v.picture()
	v.ask(g, n)
	in := r.Inset(1)
	v.mu.Lock()
	if im := v.im; im != nil {
		z := min(float64(in.W)/float64(d.W), float64(in.H)/float64(d.H))
		if z > 1 {
			z = min(z, 2)
		}
		un := g.Clip(in)
		g.Image(im, float64(in.X)+(float64(in.W)-float64(d.W)*z)/2, float64(in.Y)+(float64(in.H)-float64(d.H)*z)/2, z)
		un()
	}
	v.mu.Unlock()
	g.rounded(r, g.n(9), th.Panel, 1, false, true)
	g.rim(r, 9, th.Line)
	if _, _, hit := g.press("film", r); hit {
		g.after = append(g.after, g.toggleFilm)
	}

	bar := low.Top(g.n(18), g.n(10))
	g.Fill(bar, th.Field)
	g.Border(bar, 1, th.Line)
	if _, held, _ := g.press("film place", bar); held && (g.in.Down || g.in.Held) {
		t := float64(g.in.X-bar.X) / float64(max(1, bar.W)) * v.length()
		g.after = append(g.after, func() { g.seekFilm(t) })
	}
	x := int(float64(bar.W-2) * min(1, v.now()/v.length()))
	g.Fill(Rect{bar.X + 1, bar.Y + 1, x, bar.H - 2}, th.Accent)

	row := low.Top(g.n(30), g.n(10))
	t := "Play"
	if v.on {
		t = "Pause"
	}
	if g.button(row.Left(g.n(80), g.n(8)), "film play", t, look{main: true}) {
		g.after = append(g.after, g.toggleFilm)
	}
	for _, x := range []struct {
		t, tip string
		by     int
	}{{"<", "One picture back", -1}, {">", "One picture on", 1}} {
		if g.button(row.Left(g.n(30), g.n(6)), "film "+x.t, x.t, look{tip: x.tip}) {
			g.after = append(g.after, func() {
				g.stopFilm()
				g.seekFilm((float64(v.picture()+x.by) + .5) / d.FPS())
			})
		}
	}
	row.Left(g.n(4), 0)
	v.loop, _ = g.check(row.Left(g.n(60), g.n(8)), "film loop", "Loop", v.loop)
	if len(v.f.Sounds) > 0 {
		g.label(row.Left(g.width("Volume"), g.n(10)), "Volume", th.Text, left)
		g.player.volume = g.slider(row.Left(g.n(100), g.n(12)), "film volume", g.player.volume)
	}
	if len(v.f.Sounds) > 1 {
		var l []string
		for i := range v.f.Sounds {
			l = append(l, "Sound "+itoa(i+1))
		}
		if i := g.choose(row.Left(g.n(100), g.n(12)), "film track", l[v.track], l); i >= 0 && i != v.track {
			g.after = append(g.after, func() {
				on := v.on
				t := v.now()
				g.stopFilm()
				g.fail(g.filmTrack(i))
				v.on = on
				g.seekFilm(t)
			})
		}
	}
	g.labelIn(g.mono, row, clock(min(v.now(), v.length()))+" / "+clock(v.length())+"   picture "+itoa(n+1)+" of "+itoa(d.Len()), th.Text, left, 12)

	row = low.Top(g.n(30), 0)
	base := safeName(strings.TrimSuffix(filepath.Base(v.f.Path), filepath.Ext(v.f.Path)))
	dir := filepath.Join(g.app.extractedDir(), "Films", base)
	if g.button(row.Left(g.n(110), g.n(6)), "film png", "Save picture", look{tip: "The picture that is shown, as a PNG file"}) {
		g.after = append(g.after, func() {
			g.stopFilm()
			n := v.picture()
			to := ""
			g.run("Saving the picture", func(func(string)) error {
				to = filepath.Join(dir, fmt.Sprintf("%s %05d.png", base, n+1))
				return v.f.savePictures(n, n+1, func(int) string { return to }, nil)
			}, func() { g.say("Saved "+to, to) })
		})
	}
	if g.button(row.Left(g.n(126), g.n(6)), "film pngs", "Save all pictures", look{tip: "Every picture as a PNG file, to change them and make a new film"}) {
		g.after = append(g.after, func() {
			save := func() {
				g.stopFilm()
				name := func(i int) string { return filepath.Join(dir, "Pictures", fmt.Sprintf("%s %05d.png", base, i+1)) }
				ok := false
				g.run("Saving the pictures", func(say func(string)) error {
					err := v.f.savePictures(0, d.Len(), name, say)
					ok = err == nil
					return err
				}, func() {
					if ok {
						g.say("Saved "+itoa(d.Len())+" pictures", name(0))
					}
				})
			}
			if d.Len() > 600 {
				g.ask("Save "+itoa(d.Len())+" pictures?", "They go to "+dir+" and can take a lot of space.", "Save", save)
			} else {
				save()
			}
		})
	}
	if row.W >= g.n(230) && g.button(row.Left(g.n(120), g.n(6)), "film scene", "Use as scene", look{tip: "Use the displayed frame as the mesh backdrop for this session"}) {
		v.mu.Lock()
		if v.im != nil {
			g.backdrop = snapshotScene(v.im, base)
			g.say("Mesh backdrop set to "+base, "")
		}
		v.mu.Unlock()
	}
	if len(v.f.Sounds) > 0 && g.button(row.Left(g.n(100), g.n(6)), "film wav", "Save sound", look{tip: "The sound that is chosen, as a WAV file"}) {
		g.after = append(g.after, func() {
			to := filepath.Join(dir, fmt.Sprintf("%s sound %d.wav", base, v.track+1))
			ok := false
			g.run("Saving the sound", func(func(string)) error {
				ch, rate, err := DecodeADX(v.f.Sounds[v.track])
				if err == nil {
					err = writeFile(to, wavBytes(ch, rate))
				}
				ok = err == nil
				return err
			}, func() {
				if ok {
					g.say("Saved "+to, to)
				}
			})
		})
	}
	s := fmt.Sprintf("%d x %d, %s pictures a second, %s", d.W, d.H, shortFloat(d.FPS(), 4), sizeText(v.f.Size))
	if k := len(v.f.Sounds); k == 0 {
		s += ", no sound"
	} else if k > 1 {
		s += fmt.Sprintf(", %d languages", k)
	}
	g.label(row, s, th.Dim, right)
}

func (g *Gui) toggleFilm() {
	if g.film.on {
		g.stopFilm()
	} else {
		g.playFilm()
	}
}

// savePictures has a decoder of its own, as the film may still be shown.
func (f *Film) savePictures(from, to int, name func(int) string, say func(string)) error {
	es := f.Video.es
	v, err := NewVideo(es[:len(es)-16])
	if err != nil {
		return err
	}
	im := image.NewNRGBA(image.Rect(0, 0, v.W, v.H))
	for i := from; i < to; i++ {
		p, err := v.Frame(i)
		if err != nil {
			return err
		}
		p.Paint(im)
		if err := writeFile(name(i), pngBytes(im)); err != nil {
			return err
		}
		if say != nil && i%8 == 0 {
			say(fmt.Sprintf("Picture %d of %d", i+1, to))
		}
	}
	return nil
}

// ---- The page ------------------------------------------------------------------------

type filmsPage struct {
	ready bool
	q     string
	all   []os.FileInfo
	rows  []os.FileInfo
}

func (s *filmsPage) load(dir string) {
	s.ready, s.all = true, nil
	l, _ := os.ReadDir(dir)
	for _, e := range l {
		if i, err := e.Info(); err == nil && !e.IsDir() && hasExt(e.Name(), ".sfd") {
			s.all = append(s.all, i)
		}
	}
	sort.Slice(s.all, func(i, j int) bool { return naturalLess(s.all[i].Name(), s.all[j].Name()) })
	s.filter()
}

func (s *filmsPage) filter() {
	s.rows = nil
	for _, x := range s.all {
		if strings.Contains(strings.ToLower(x.Name()), strings.ToLower(strings.TrimSpace(s.q))) {
			s.rows = append(s.rows, x)
		}
	}
}

func (g *Gui) drawFilms(r Rect) {
	s, th := &g.films, &g.th
	if !s.ready {
		s.load(g.app.game)
	}
	l := g.splitPane(&r, "film list", 26, 290, 540)
	row := l.Top(g.n(30), g.n(8))
	if g.button(row.Left((row.W-g.n(8))/2, g.n(8)), "make film", "Make a film", look{main: true, tip: "A new .sfd film from pictures, a GIF or a video"}) {
		g.after = append(g.after, func() { g.makeFilm(nil, false, nil) })
	}
	if g.button(row, "open film", "Open a film", look{tip: "A .sfd film from another folder"}) {
		g.after = append(g.after, g.pickFilm)
	}
	if c, _ := g.input(l.Top(g.n(28), g.n(8)), "search films", &s.q, field{hint: "Search films"}); c {
		s.filter()
	}
	sel := -1
	for i, x := range s.rows {
		if g.film != nil && strings.EqualFold(g.film.f.Path, filepath.Join(g.app.game, x.Name())) {
			sel = i
		}
	}
	if i, _ := g.list(l, "films", len(s.rows), g.n(21), sel, func(i int, r Rect) {
		in := r.Pad(g.n(6), 0)
		g.label(in.Right(g.n(70), g.n(6)), sizeText(s.rows[i].Size()), th.Dim, right)
		g.label(in, s.rows[i].Name(), th.Text, left)
		g.tooltip(in, s.rows[i].Name())
	}); i >= 0 && i != sel {
		path := filepath.Join(g.app.game, s.rows[i].Name())
		g.after = append(g.after, func() { g.loadFilm(path, g.playFilm) })
	}
	b := g.box(r)
	if g.film == nil {
		if len(s.all) == 0 {
			g.empty(b, "There are no .sfd films in this folder")
		} else {
			g.empty(b, "Select a film to play it")
		}
		return
	}
	t := b.Top(g.n(26), g.n(6))
	g.labelIn(g.bold, t, filepath.Base(g.film.f.Path), th.Text, left, 14)
	if len(g.dialogs) > 0 {
		return // A dialog may show the film.
	}
	g.drawFilm(b)
}

func (g *Gui) pickFilm() {
	if l := g.pf.PickFiles("Film to open", "*.sfd", false); len(l) > 0 {
		g.filmDialog(l[0])
	}
}

// ---- Making a film -------------------------------------------------------------------

const madeFrom = "*.png;*.jpg;*.jpeg;*.dds;*.gif;*.sfd;*.mpg;*.mpeg;*.m1v;*.mp4;*.mov;*.mkv;*.avi;*.webm;*.wmv"

// makeFilm asks how to make a film. A film for the suit menu has the size of the
// others there. done gets the path of the new film.
func (g *Gui) makeFilm(files []string, suit bool, done func(string)) {
	th := &g.th
	p := filmPlan{Fit: fitWhole, Blue: suit, Seconds: suitFilmTime, W: suitFilmW, H: suitFilmH, All: true}
	size, w, h := 0, itoa(1280), itoa(720)
	seconds := shortFloat(p.Seconds, 3)
	var src *filmSource
	var first, view *image.NRGBA
	key := ""
	load := func(l []string) {
		if len(l) == 0 {
			return
		}
		var s *filmSource
		var im *image.NRGBA
		g.run("Reading "+filepath.Base(l[0]), func(func(string)) (err error) {
			if s, err = g.app.openSource(l); err != nil {
				return err
			}
			im, err = s.next()
			if s.close != nil {
				s.close()
			}
			if err != nil {
				return errors.New("there are no pictures in it")
			}
			return nil
		}, func() {
			if im == nil {
				return
			}
			src, first, view, p.Files, key = s, im, nil, l, ""
			p.Sound = soundNone
			if s.Heard && !suit {
				p.Sound = soundSource
			}
		})
	}
	g.show(&dialog{title: "Make a film", w: g.n(900), h: g.n(560), draw: func(r Rect) {
		g.dropTo = load
		// What it will look like.
		look1 := r.Right(g.n(270), g.n(20))
		low := r.Bottom(g.n(30), g.n(12))
		read := func() error {
			p.W, p.H = suitFilmW, suitFilmH
			switch size {
			case 1:
				if src != nil { // As close as films can be.
					p.W, p.H = max(32, min(1920, (src.W+8)/16*16)), max(32, min(1088, (src.H+4)/8*8))
				}
			case 2:
				p.W, p.H = atoiOr(strings.TrimSpace(w), 0), atoiOr(strings.TrimSpace(h), 0)
			}
			if src != nil && src.Rate == stillRate {
				x, err := number(seconds)
				if err != nil || x < .1 || x > 600 {
					return errors.New("the film can last from 0.1 to 600 seconds")
				}
				p.Seconds = x
			}
			if p.W < 32 || p.H < 32 || p.W > 1920 || p.H > 1088 || p.W%16 != 0 || p.H%8 != 0 {
				return errors.New("the width has to be a multiple of 16 and the height one of 8, up to 1920 x 1088")
			}
			return nil
		}
		g.buttons(&low, "Cancel", g.closeDialog, "*Make film", func() {
			if err := read(); err != nil {
				g.fail(err)
				return
			}
			if src == nil {
				g.fail(errors.New("choose pictures or a video first"))
				return
			}
			name := strings.TrimSuffix(filepath.Base(p.Files[0]), filepath.Ext(p.Files[0])) + ".sfd"
			dir := filepath.Join(g.app.cfg.Working, "Films")
			os.MkdirAll(dir, 0o755)
			to := g.pf.SaveFile("Save the film", dir, name)
			if to == "" {
				return
			}
			if !hasExt(to, ".sfd") {
				to += ".sfd"
			}
			ok := false
			g.run("Making the film", func(say func(string)) error {
				err := g.app.MakeFilm(p, to, say)
				ok = err == nil
				return err
			}, func() {
				if !ok {
					return
				}
				g.closeDialog()
				g.films.ready = false
				if done != nil {
					done(to)
				}
				g.say("Saved "+to, to)
			})
		})
		row := func(name string) Rect {
			row := r.Top(g.n(28), g.n(10))
			g.label(row.Left(g.n(100), g.n(8)), name, th.Text, left)
			return row
		}
		in := row("Made from")
		if g.button(in.Right(g.n(90), g.n(8)), "source browse", "Browse", look{}) {
			g.after = append(g.after, func() { load(g.pf.PickFiles("Pictures or a video", madeFrom, true)) })
		}
		switch {
		case src == nil:
			g.label(in, "Choose or drop pictures, a GIF or a video", th.Dim, left)
		case len(p.Files) > 1:
			g.label(in, itoa(len(p.Files))+" pictures from "+filepath.Base(p.Files[0]), th.Text, left)
		default:
			g.label(in, filepath.Base(p.Files[0]), th.Text, left)
		}
		s := "Several pictures at once make a film with one after the other."
		if src != nil {
			s = fmt.Sprintf("%s, %d x %d", src.Text, src.W, src.H)
			if src.N > 1 {
				s += ", " + clock(float64(src.N)/src.Rate)
			}
		}
		g.label(r.Top(g.n(20), g.n(12)), s, th.Dim, left)
		size, _ = g.seg(row("Size"), "film size", []string{"Suit menu, 272 x 448", "As it is", "Other"}, size)
		if size == 2 {
			in = row("")
			g.input(in.Left(g.n(80), g.n(8)), "film w", &w, field{})
			g.label(in.Left(g.n(12), g.n(8)), "x", th.Dim, center)
			g.input(in.Left(g.n(80), g.n(12)), "film h", &h, field{})
			g.label(in, "Most films are 720 x 408 or 1280 x 720", th.Dim, left)
		}
		p.Fit, _ = g.seg(row("Pictures"), "film fit", []string{"Show all of it", "Fill the film", "Stretch"}, p.Fit)
		k := 1
		if p.Blue {
			k = 0
		}
		k, _ = g.seg(row("Behind them"), "film behind", []string{"Blue, like the suit films", "Black"}, k)
		p.Blue = k == 0
		if src != nil && src.Rate == stillRate {
			in = row("Seconds")
			g.input(in.Left(g.n(80), g.n(12)), "film seconds", &seconds, field{})
			g.label(in, "The films in the suit menu take 6 and start over", th.Dim, left)
		}
		sounds := []string{"No sound", "A sound file"}
		now := min(1, p.Sound)
		if src != nil && src.Heard {
			sounds = []string{"No sound", "Its own sound", "A sound file"}
			now = p.Sound
		} else if p.Sound == soundSource {
			p.Sound, now = soundNone, 0
		}
		now, _ = g.seg(row("Sound"), "film sound", sounds, now)
		p.Sound = now
		if len(sounds) == 2 && now == 1 {
			p.Sound = soundFile
		}
		if p.Sound == soundFile {
			in = row("Sound file")
			if g.button(in.Right(g.n(90), g.n(8)), "sound browse", "Browse", look{}) {
				g.after = append(g.after, func() {
					if l := g.pf.PickFiles("Sound for the film", "*.wav;*.mp3;*.ogg;*.flac;*.m4a", false); len(l) > 0 {
						p.SoundFile = l[0]
					}
				})
			}
			g.input(in, "film sound file", &p.SoundFile, field{})
		}
		if p.Sound == soundFile || p.Sound == soundSource && src.tracks == nil {
			in = row("")
			p.All, _ = g.check(in.Left(g.n(330), 0), "film languages", "For all five languages, as in the cutscenes", p.All)
		}
		if p.Sound == soundNone && suit {
			g.para(r, "The films in the suit menu have no sound.", th.Dim)
		}

		if read() != nil {
			g.empty(look1, "This size does not work")
			return
		}
		if first == nil {
			g.rim(look1, 6, th.Line)
			g.empty(look1.Inset(g.n(20)), "The film shows up here")
			return
		}
		if k := fmt.Sprint(p.W, p.H, p.Fit, p.Blue); k != key || view == nil {
			key, view = k, p.place(first)
		}
		z := min(float64(look1.W)/float64(p.W), float64(look1.H-g.n(26))/float64(p.H))
		x, y := look1.X+int(float64(look1.W)-float64(p.W)*z)/2, look1.Y
		un := g.Clip(Rect{x, y, int(float64(p.W) * z), int(float64(p.H) * z)})
		g.Image(view, float64(x), float64(y), z)
		un()
		g.label(Rect{look1.X, y + int(float64(p.H)*z) + g.n(6), look1.W, g.n(20)}, fmt.Sprintf("%d x %d", p.W, p.H), th.Dim, center)
	}})
	load(files)
}
