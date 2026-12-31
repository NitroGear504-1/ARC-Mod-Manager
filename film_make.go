// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/gif"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// New films come from pictures, from GIF files, from other .sfd or MPEG-1 files,
// and from any other video if there is an ffmpeg.exe.

// filmSource gives pictures one after the other, and io.EOF at the end.
type filmSource struct {
	W, H   int
	N      int     // How many there are, or 0 if nobody knows.
	Rate   float64 // Pictures in a second.
	Text   string
	Heard  bool // It may have a sound.
	next   func() (*image.NRGBA, error)
	sound  func() ([2][]float32, int, error)
	tracks [][]byte // The sounds of a .sfd film as they are.
	close  func()
}

const stillRate = 0 // The rate of a single picture.

func hasExt(path string, l ...string) bool {
	for _, x := range l {
		if strings.EqualFold(filepath.Ext(path), x) {
			return true
		}
	}
	return false
}

// findFFmpeg looks where it usually is, and next to this program.
func (a *App) findFFmpeg() string {
	if e, err := os.Executable(); err == nil {
		if p := filepath.Join(filepath.Dir(e), "ffmpeg.exe"); exists(p) {
			return p
		}
	}
	if p := filepath.Join(a.cfg.Working, "ffmpeg.exe"); exists(p) {
		return p
	}
	p, err := exec.LookPath("ffmpeg")
	if err != nil {
		return ""
	}
	return p
}

// naturalLess has "frame 9" before "frame 10".
func naturalLess(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	digits := func(s string) string {
		i := 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		return s[:i]
	}
	for a != "" && b != "" {
		x, y := digits(a), digits(b)
		if x != "" && y != "" {
			a, b = a[len(x):], b[len(y):]
			x, y = strings.TrimLeft(x, "0"), strings.TrimLeft(y, "0")
			if len(x) != len(y) {
				return len(x) < len(y)
			}
			if x != y {
				return x < y
			}
			continue
		}
		if a[0] != b[0] {
			return a[0] < b[0]
		}
		a, b = a[1:], b[1:]
	}
	return len(a) < len(b)
}

func (a *App) openSource(files []string) (*filmSource, error) {
	if len(files) == 0 {
		return nil, errors.New("choose pictures or a video first")
	}
	files = append([]string(nil), files...)
	first := files[0]
	if hasExt(first, ".png", ".jpg", ".jpeg", ".dds") {
		return pictureSource(files)
	}
	if len(files) > 1 {
		return nil, errors.New("only pictures can be chosen together")
	}
	if hasExt(first, ".gif") {
		return gifSource(first)
	}
	if hasExt(first, ".sfd", ".m1v", ".mpg", ".mpeg") {
		f, err := OpenFilm(first)
		if err == nil {
			// What the MPEG file has as its sound is not ADX, so ask ffmpeg about it.
			if hasExt(first, ".sfd") || a.findFFmpeg() == "" {
				return videoSource(f), nil
			}
		} else if hasExt(first, ".sfd") {
			return nil, err
		}
	}
	ff := a.findFFmpeg()
	if ff == "" {
		return nil, errors.New("this kind of video needs ffmpeg.exe. Put it next to ArcModManager.exe, or save the video as pictures or as a GIF")
	}
	return ffmpegSource(ff, first)
}

func pictureSource(files []string) (*filmSource, error) {
	sort.SliceStable(files, func(i, j int) bool { return naturalLess(files[i], files[j]) })
	read := func(i int) (*image.NRGBA, error) {
		b, err := readSmall(files[i])
		if err != nil {
			return nil, err
		}
		s, err := readPicture(b)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Base(files[i]), err)
		}
		return s.im, nil
	}
	im, err := read(0)
	if err != nil {
		return nil, err
	}
	i := 0
	s := &filmSource{W: im.Rect.Dx(), H: im.Rect.Dy(), N: len(files), Rate: 30000. / 1001, Text: itoa(len(files)) + " pictures"}
	if len(files) == 1 {
		s.Rate, s.Text = stillRate, "A single picture"
	}
	s.next = func() (*image.NRGBA, error) {
		if i >= len(files) {
			return nil, io.EOF
		}
		if i++; i == 1 {
			return im, nil
		}
		return read(i - 1)
	}
	return s, nil
}

func gifSource(path string) (*filmSource, error) {
	b, err := readSmall(path)
	if err != nil {
		return nil, err
	}
	c, err := gif.DecodeConfig(bytes.NewReader(b))
	if err != nil || c.Width*c.Height > 1<<26 {
		return nil, errors.New("this GIF cannot be read")
	}
	g, err := gif.DecodeAll(bytes.NewReader(b))
	if err != nil || len(g.Image) == 0 {
		return nil, errors.New("this GIF cannot be read")
	}
	all := image.Rect(0, 0, c.Width, c.Height)
	s := &filmSource{W: c.Width, H: c.Height, Rate: 100, Text: itoa(len(g.Image)) + " pictures in a GIF"}
	delay := func(i int) int { // In hundredths. Programs show faster ones like this.
		if i < len(g.Delay) && g.Delay[i] > 1 {
			return g.Delay[i]
		}
		return 10
	}
	for i := range g.Image {
		s.N += delay(i)
	}
	if len(g.Image) == 1 {
		s.N, s.Rate, s.Text = 1, stillRate, "A single picture"
	}
	canvas := image.NewNRGBA(all)
	var out *image.NRGBA
	i, left := 0, 0
	s.next = func() (*image.NRGBA, error) {
		if left == 0 {
			if i >= len(g.Image) {
				return nil, io.EOF
			}
			how := byte(0)
			if i < len(g.Disposal) {
				how = g.Disposal[i]
			}
			before := canvas
			if how == gif.DisposalPrevious {
				before = image.NewNRGBA(all)
				copy(before.Pix, canvas.Pix)
			}
			im := g.Image[i]
			draw.Draw(canvas, im.Rect, im, im.Rect.Min, draw.Over)
			out = image.NewNRGBA(all)
			copy(out.Pix, canvas.Pix)
			if how == gif.DisposalBackground {
				draw.Draw(canvas, im.Rect, image.Transparent, image.Point{}, draw.Src)
			}
			canvas = before
			left = delay(i)
			i++
		}
		left--
		return out, nil
	}
	return s, nil
}

func videoSource(f *Film) *filmSource {
	v := f.Video
	i := 0
	s := &filmSource{W: v.W, H: v.H, N: v.Len(), Rate: v.FPS(), Text: itoa(v.Len()) + " pictures", Heard: len(f.Sounds) > 0, tracks: f.Sounds}
	s.next = func() (*image.NRGBA, error) {
		if i >= v.Len() {
			return nil, io.EOF
		}
		p, err := v.Frame(i)
		if err != nil {
			return nil, err
		}
		i++
		im := image.NewNRGBA(image.Rect(0, 0, v.W, v.H))
		p.Paint(im)
		return im, nil
	}
	return s
}

// ffmpegSource lets ffmpeg read a video. It writes plain pictures to a pipe.
func ffmpegSource(ff, path string) (*filmSource, error) {
	const rate = 30000. / 1001
	c := exec.Command(ff, "-nostdin", "-v", "error", "-i", path, "-map", "0:v:0", "-r", "30000/1001",
		"-vf", "scale='max(2,trunc(iw*sar/2)*2)':'max(2,trunc(ih/2)*2)':out_color_matrix=bt601:out_range=tv,setsar=1", "-pix_fmt", "yuv420p", "-color_range", "tv", "-f", "yuv4mpegpipe", "-")
	hidden(c)
	pipe, err := c.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var said bytes.Buffer
	c.Stderr = &said
	if err := c.Start(); err != nil {
		return nil, fmt.Errorf("ffmpeg cannot be started: %w", err)
	}
	r := bufio.NewReaderSize(pipe, 1<<20)
	done := false
	end := func() {
		if !done {
			done = true
			c.Process.Kill()
			c.Wait()
		}
	}
	s := &filmSource{Rate: rate, Text: "A video", Heard: true, close: end}
	head, err := r.ReadString('\n')
	if err == nil && strings.HasPrefix(head, "YUV4MPEG2 ") {
		for _, x := range strings.Fields(head) {
			switch x[0] {
			case 'W':
				s.W = atoiOr(x[1:], 0)
			case 'H':
				s.H = atoiOr(x[1:], 0)
			}
		}
	}
	if s.W < 2 || s.H < 2 || s.W > 8192 || s.H > 8192 {
		end()
		t := strings.TrimSpace(said.String())
		if i := strings.LastIndexByte(t, '\n'); i >= 0 {
			t = t[i+1:]
		}
		if t == "" {
			t = "there is no video in it"
		}
		return nil, fmt.Errorf("ffmpeg cannot read this file: %s", t)
	}
	f := &yuv{w: s.W, h: s.H}
	buf := make([]byte, s.W*s.H*3/2)
	n := s.W * s.H
	f.y, f.u, f.v = buf[:n], buf[n:n+n/4], buf[n+n/4:]
	s.next = func() (*image.NRGBA, error) {
		if done {
			return nil, io.EOF
		}
		if _, err := r.ReadString('\n'); err == nil {
			_, err = io.ReadFull(r, buf)
			if err == nil {
				im := image.NewNRGBA(image.Rect(0, 0, s.W, s.H))
				f.Paint(im)
				return im, nil
			}
		}
		end()
		return nil, io.EOF
	}
	s.sound = func() ([2][]float32, int, error) { return ffmpegSound(ff, path) }
	return s, nil
}

func atoiOr(s string, or int) int {
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	return or
}

// ffmpegSound gives nothing for a video without sound.
func ffmpegSound(ff, path string) (ch [2][]float32, rate int, err error) {
	c := exec.Command(ff, "-nostdin", "-v", "error", "-i", path, "-map", "0:a:0?", "-vn", "-ac", "2", "-ar", itoa(filmSound), "-f", "s16le", "-")
	hidden(c)
	b, _ := c.Output()
	for i := 0; i+4 <= len(b); i += 4 {
		for k := range ch {
			ch[k] = append(ch[k], float32(int16(binary.LittleEndian.Uint16(b[i+k*2:])))/32768)
		}
	}
	return ch, filmSound, nil
}

// readSound reads a WAV or MP3 file, or another one with ffmpeg.
func (a *App) readSound(path string) (ch [2][]float32, rate int, err error) {
	b, err := readSmall(path)
	if err != nil {
		return ch, 0, err
	}
	var l [][]float32
	switch {
	case hasExt(path, ".wav"):
		l, rate, err = readWAV(b)
	case hasExt(path, ".mp3"):
		if b, first, _, e := cleanMP3(b); e != nil {
			err = e
		} else {
			l, _, err = DecodeMP3(b)
			rate = first.rate
		}
	default:
		ff := a.findFFmpeg()
		if ff == "" {
			return ch, 0, errors.New("the sound has to be a WAV or MP3 file. Others need ffmpeg.exe next to ArcModManager.exe")
		}
		ch, rate, err = ffmpegSound(ff, path)
		if err == nil && len(ch[0]) == 0 {
			err = errors.New("there is no sound in this file")
		}
		return
	}
	if err != nil {
		return
	}
	if len(l) == 0 || len(l[0]) == 0 {
		return ch, 0, errors.New("there is no sound in this file")
	}
	return stereo(l), rate, nil
}

func readWAV(b []byte) (ch [][]float32, rate int, err error) {
	bad := errors.New("this WAV file cannot be read. It has to have plain samples")
	if len(b) < 12 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return nil, 0, bad
	}
	le := binary.LittleEndian
	kind, n, bits := 0, 0, 0
	for at := 12; at+8 <= len(b); {
		size := int(le.Uint32(b[at+4:]))
		p := b[at+8:]
		p = p[:min(size, len(p))]
		switch string(b[at : at+4]) {
		case "fmt ":
			if len(p) < 16 {
				return nil, 0, bad
			}
			kind, n, rate, bits = int(le.Uint16(p)), int(le.Uint16(p[2:])), int(le.Uint32(p[4:])), int(le.Uint16(p[14:]))
			if kind == 0xfffe && len(p) >= 26 {
				kind = int(le.Uint16(p[24:]))
			}
		case "data":
			w := bits / 8
			ok := kind == 1 && (bits == 8 || bits == 16 || bits == 24 || bits == 32) || kind == 3 && bits == 32
			if !ok || n < 1 || n > 8 || rate < 1000 || rate > 400000 {
				return nil, 0, bad
			}
			ch = make([][]float32, n)
			for i := 0; i+w*n <= len(p); i += w * n {
				for c := range ch {
					s := p[i+c*w:]
					var v float32
					switch {
					case kind == 3:
						v = math.Float32frombits(le.Uint32(s))
					case w == 1:
						v = (float32(s[0]) - 128) / 128
					case w == 2:
						v = float32(int16(le.Uint16(s))) / 32768
					case w == 3:
						v = float32(int32(uint32(s[0])<<8|uint32(s[1])<<16|uint32(s[2])<<24)>>8) / (1 << 23)
					default:
						v = float32(int32(le.Uint32(s))) / (1 << 31)
					}
					ch[c] = append(ch[c], v)
				}
			}
			return ch, rate, nil
		}
		at += 8 + size + size&1
	}
	return nil, 0, bad
}

// ---- Making --------------------------------------------------------------------------

const (
	fitWhole = iota
	fitFill
	fitStretch
)

const (
	soundNone = iota
	soundSource
	soundFile
)

type filmPlan struct {
	Files     []string
	Source    func() (*filmSource, error) // Instead of files.
	W, H      int
	Fit       int
	Blue      bool    // Behind the pictures, or black.
	Seconds   float64 // Of a single picture.
	Sound     int
	SoundFile string
	All       bool // The sound for all five languages.
}

// The size of the films in the suit menu.
const suitFilmW, suitFilmH, suitFilmTime = 272, 448, 6.0

// place puts a picture into one with the size of the film.
func (p *filmPlan) place(im *image.NRGBA) *image.NRGBA {
	W, H := im.Rect.Dx(), im.Rect.Dy()
	if p.Source != nil && W == p.W && H == p.H {
		return im
	}
	out := image.NewNRGBA(image.Rect(0, 0, p.W, p.H))
	w, h := p.W, p.H
	if p.Fit != fitStretch {
		z := min(float64(p.W)/float64(W), float64(p.H)/float64(H))
		if p.Fit == fitFill {
			z = max(float64(p.W)/float64(W), float64(p.H)/float64(H))
		}
		w, h = max(1, int(math.Round(float64(W)*z))), max(1, int(math.Round(float64(H)*z)))
	}
	im = premultiplied(im)
	im = resample(im, w, h, false)
	x0, y0 := (p.W-w)/2, (p.H-h)/2
	parallel(p.H, func(from, to int) {
		for y := from; y < to; y++ {
			for x := range p.W {
				var r, g, b float64
				if p.Blue { // Brighter in the middle, like the films of the game.
					dx, dy := (float64(x)+.5)/float64(p.W)*2-1, (float64(y)+.5)/float64(p.H)*2-1
					k := math.Exp(-(dx*dx*1.6 + dy*dy*.9))
					r, g, b = 9*k, 40+36*k, 64+52*k
				}
				if u, v := x-x0, y-y0; u >= 0 && v >= 0 && u < w && v < h {
					q := im.Pix[v*im.Stride+u*4:][:4]
					k := 1 - float64(q[3])/255
					r, g, b = r*k+float64(q[0]), g*k+float64(q[1]), b*k+float64(q[2])
				}
				o := out.Pix[y*out.Stride+x*4:][:4]
				o[0], o[1], o[2], o[3] = byte(min(255, r+.5)), byte(min(255, g+.5)), byte(min(255, b+.5)), 255
			}
		}
	})
	return out
}

// premultiplied keeps hidden colors out of the edges.
func premultiplied(im *image.NRGBA) *image.NRGBA {
	clear := false
	for i := 3; i < len(im.Pix); i += 4 {
		if im.Pix[i] != 255 {
			clear = true
			break
		}
	}
	if !clear {
		return im
	}
	out := image.NewNRGBA(im.Rect)
	for i := 0; i < len(im.Pix); i += 4 {
		a := int(im.Pix[i+3])
		for k := range 3 {
			out.Pix[i+k] = byte((int(im.Pix[i+k])*a + 127) / 255)
		}
		out.Pix[i+3] = byte(a)
	}
	return out
}

// MakeFilm writes a film for the game.
func (a *App) MakeFilm(p filmPlan, to string, say func(string)) error {
	if !hasExt(to, ".sfd") {
		to += ".sfd"
	}
	for _, f := range append([]string{p.SoundFile}, p.Files...) {
		if f != "" && exists(to) && sameFile(f, to) {
			return errors.New("the new film cannot replace the file that it is made from")
		}
	}
	if p.W < 32 || p.H < 32 || p.W > 1920 || p.H > 1088 || p.W%16 != 0 || p.H%8 != 0 {
		return errors.New("the width has to be a multiple of 16 and the height one of 8, up to 1920 x 1088")
	}
	open := p.Source
	if open == nil {
		open = func() (*filmSource, error) { return a.openSource(p.Files) }
	}
	s, err := open()
	if err != nil {
		return err
	}
	if s.close != nil {
		defer s.close()
	}
	rate := 4 // 29.97, like most films of the game.
	if s.Rate == 30 {
		rate = 5
	}
	fps := mpRates[rate]
	total := 0
	if s.Rate == stillRate {
		if !(p.Seconds >= .1 && p.Seconds <= 600) {
			return errors.New("the film can last from 0.1 to 600 seconds")
		}
		total = max(1, int(math.Round(p.Seconds*fps)))
	} else if s.N > 0 {
		total = max(1, int(math.Round(float64(s.N)/s.Rate*fps)))
	}
	m := NewVideoMaker(p.W, p.H, rate)
	var last, placed *image.NRGBA
	read := -1
	for i := 0; total == 0 || i < total; i++ {
		over := false
		for want := int(float64(i)/fps*s.Rate + 1e-6); read < want; read++ {
			im, err := s.next()
			if err == io.EOF {
				over = true
				break
			}
			if err != nil {
				return err
			}
			if im != last {
				last, placed = im, nil
			}
		}
		if last == nil {
			return errors.New("there are no pictures in it")
		}
		if over && total == 0 {
			break
		}
		if placed == nil {
			placed = p.place(last)
		}
		m.Add(placed)
		if i%8 == 0 {
			if total > 0 {
				say(fmt.Sprintf("Picture %d of %d", i+1, total))
			} else {
				say(fmt.Sprintf("Picture %d", i+1))
			}
		}
		if len(m.out) > 900<<20 {
			return errors.New("the film is too long")
		}
	}
	v, err := NewVideo(m.End())
	if err != nil {
		return err
	}
	say("Adding the sound")
	var tracks [][]byte
	if p.Sound == soundSource && s.tracks != nil {
		tracks = s.tracks
	} else if p.Sound != soundNone {
		var ch [2][]float32
		r := 0
		if p.Sound == soundFile {
			if p.SoundFile == "" {
				return errors.New("choose a file for the sound first")
			}
			ch, r, err = a.readSound(p.SoundFile)
		} else if s.sound != nil {
			ch, r, err = s.sound()
		}
		if err != nil {
			return err
		}
		if len(ch[0]) > 0 {
			ch = resampleSound(ch, r, filmSound)
			n := int(float64(v.Len()) / fps * filmSound)
			for c := range ch {
				ch[c] = ch[c][:min(len(ch[c]), n)]
				ch[c] = append(ch[c], make([]float32, n-len(ch[c]))...)
			}
			t := EncodeADX(ch, filmSound)
			tracks = [][]byte{t}
			for p.All && len(tracks) < 5 {
				tracks = append(tracks, t)
			}
		}
	}
	say("Writing " + filepath.Base(to))
	var b bytes.Buffer
	if err := joinFilm(&b, to, v, tracks); err != nil {
		return err
	}
	return writeFile(to, b.Bytes())
}
