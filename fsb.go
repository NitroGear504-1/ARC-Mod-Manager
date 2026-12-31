// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"sync"
)

// Sound is one entry of a sound bank.
type Sound struct {
	Index    int    `json:"i"`
	Name     string `json:"name"`
	Codec    string `json:"codec"`
	Rate     int    `json:"rate"`
	Channels int    `json:"channels"`
	Samples  int    `json:"samples"`
	Size     int64  `json:"size"`
	Off      int64  `json:"-"`
	head     []byte
}

type Bank struct {
	Path   string
	Header []byte
	Sounds []*Sound
	size   int64
}

func OpenBank(path string) (*Bank, error) {
	bad := errors.New("not a sound bank of this game")
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	h, err := readAt(f, 0, 48)
	if err != nil || string(h[:4]) != "FSB4" {
		return nil, bad
	}
	n, size := int(le.Uint32(h[4:])), int64(le.Uint32(h[8:]))
	list, err := readAt(f, 48, size)
	if err != nil || n > 100000 {
		return nil, bad
	}
	b := &Bank{Path: path, Header: h, size: st.Size()}
	at, off := 0, 48+size
	for i := 0; i < n; i++ {
		if at+80 > len(list) {
			return nil, bad
		}
		l := int(le.Uint16(list[at:]))
		if l < 80 || at+l > len(list) {
			return nil, bad
		}
		e := list[at : at+l]
		s := &Sound{Index: i, Name: strings.TrimSuffix(cstr(e[2:32], 0), ".wav"), Samples: int(le.Uint32(e[32:])),
			Size: int64(le.Uint32(e[36:])), Rate: int(le.Uint32(e[52:])), Channels: int(le.Uint16(e[62:])), Off: off, head: e}
		switch mode := le.Uint32(e[48:]); {
		case mode&0x01000000 != 0:
			s.Codec = "XMA"
		case mode&0x200 != 0:
			s.Codec = "MP3"
		default:
			s.Codec = "?"
		}
		b.Sounds = append(b.Sounds, s)
		at += l
		off += s.Size
	}
	if off > st.Size() {
		return nil, bad
	}
	return b, nil
}

func (b *Bank) Read(s *Sound) ([]byte, error) {
	f, err := os.Open(b.Path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readAt(f, s.Off, s.Size)
}

func wavBytes(ch [][]float32, rate int) []byte {
	n := len(ch[0])
	out := make([]byte, 44+2*n*len(ch))
	copy(out, "RIFF")
	le.PutUint32(out[4:], uint32(len(out)-8))
	copy(out[8:], "WAVEfmt ")
	le.PutUint32(out[16:], 16)
	le.PutUint16(out[20:], 1)
	le.PutUint16(out[22:], uint16(len(ch)))
	le.PutUint32(out[24:], uint32(rate))
	le.PutUint32(out[28:], uint32(rate*2*len(ch)))
	le.PutUint16(out[32:], uint16(2*len(ch)))
	le.PutUint16(out[34:], 16)
	copy(out[36:], "data")
	le.PutUint32(out[40:], uint32(len(out)-44))
	at := 44
	for i := 0; i < n; i++ {
		for _, c := range ch {
			le.PutUint16(out[at:], uint16(int16(max(-1, min(1, c[i]))*32767)))
			at += 2
		}
	}
	return out
}

// ---- MP3 -----------------------------------------------------------------------------

type mp3Frame struct {
	size, rate, samples, channels int
}

func mp3Header(b []byte) (f mp3Frame, ok bool) {
	if len(b) < 4 || b[0] != 0xff || b[1]&0xe0 != 0xe0 {
		return
	}
	ver, layer, br, sr := b[1]>>3&3, b[1]>>1&3, int(b[2]>>4), int(b[2]>>2&3)
	if ver == 1 || layer != 1 || br == 0 || br == 15 || sr == 3 {
		return
	}
	rate := [3]int{44100, 48000, 32000}[sr]
	kbps := [15]int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320}[br]
	f.samples = 1152
	if ver != 3 {
		kbps = [15]int{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160}[br]
		rate /= 2
		if ver == 0 {
			rate /= 2
		}
		f.samples = 576
	}
	f.rate = rate
	f.channels = 2
	if b[3]>>6 == 3 {
		f.channels = 1
	}
	f.size = f.samples/8*kbps*1000/rate + int(b[2]>>1&1)
	return f, true
}

// mp3Streams takes the frames of a sound apart. With more than two channels, every
// channel (or pair of them) is a stream of its own and their frames take turns.
func mp3Streams(data []byte, channels int) [][]byte {
	var out [][]byte
	k := 0
	for at := 0; at < len(data); {
		f, ok := mp3Header(data[at:])
		if !ok {
			at++
			continue
		}
		if out == nil {
			out = make([][]byte, max(1, channels/f.channels))
		}
		end := min(at+f.size, len(data))
		out[k%len(out)] = append(out[k%len(out)], data[at:end]...)
		at = end
		k++
	}
	return out
}

// decode gives all channels of a sound.
func (s *Sound) decode(d []byte) ([][]float32, error) {
	switch s.Codec {
	case "XMA":
		return DecodeXMA(d, s.Channels, s.Rate, s.Samples)
	case "MP3":
		streams := mp3Streams(d, s.Channels)
		parts, errs := make([][][]float32, len(streams)), make([]error, len(streams))
		var wg sync.WaitGroup
		for i, x := range streams {
			wg.Add(1)
			go func() {
				defer wg.Done()
				parts[i], _, errs[i] = DecodeMP3(x)
			}()
		}
		wg.Wait()
		var out [][]float32
		n := math.MaxInt
		for i, p := range parts {
			if errs[i] != nil {
				return nil, errs[i]
			}
			for _, c := range p {
				out = append(out, c)
				n = min(n, len(c))
			}
		}
		if len(out) == 0 {
			return nil, errors.New("the sound is damaged")
		}
		for i := range out {
			out[i] = out[i][:n]
		}
		return out, nil
	}
	return nil, errors.New("this kind of sound cannot be played")
}

// stereo mixes channels for two loudspeakers.
func stereo(ch [][]float32) [2][]float32 {
	if len(ch) == 1 {
		return [2][]float32{ch[0], ch[0]}
	}
	if len(ch) == 2 {
		return [2][]float32{ch[0], ch[1]}
	}
	// 5.1 has the center and the bass in the middle. Others are pairs.
	gain := make([][2]float32, len(ch))
	for i := range gain {
		gain[i][i&1] = 1
	}
	if len(ch) == 6 {
		gain[2], gain[3], gain[4], gain[5] = [2]float32{.7, .7}, [2]float32{.5, .5}, [2]float32{.7, 0}, [2]float32{0, .7}
	}
	var out [2][]float32
	top := float32(1)
	for s := range out {
		out[s] = make([]float32, len(ch[0]))
		for i, c := range ch {
			if g := gain[i][s]; g != 0 {
				for k, v := range c {
					out[s][k] += v * g
				}
			}
		}
		for _, v := range out[s] {
			top = max(top, v, -v)
		}
	}
	for s := range out {
		for k := range out[s] {
			out[s][k] /= top
		}
	}
	return out
}

// cleanMP3 takes the frames out of a file, without its tags.
func cleanMP3(b []byte) (frames []byte, first mp3Frame, samples int, err error) {
	at := 0
	if len(b) > 10 && string(b[:3]) == "ID3" {
		at = 10 + int(b[6])<<21 + int(b[7])<<14 + int(b[8])<<7 + int(b[9])
	}
	for at < len(b) {
		f, ok := mp3Header(b[at:])
		if ok && at+f.size < len(b) {
			// Something that looks like a frame is one when another follows.
			g, more := mp3Header(b[at+f.size:])
			ok = more && g.rate == f.rate || len(frames) > 0
		}
		if !ok {
			at++
			continue
		}
		if at+f.size > len(b) {
			break
		}
		d := b[at : at+f.size]
		at += f.size
		if len(frames) == 0 {
			if bytes.Contains(d, []byte("Xing")) || bytes.Contains(d, []byte("Info")) {
				if first.rate == 0 {
					continue // It only describes the file.
				}
			}
			first = f
		}
		if f.rate != first.rate || f.channels != first.channels {
			return nil, first, 0, errors.New("the MP3 file changes its format on the way")
		}
		frames = append(frames, d...)
		samples += f.samples
	}
	if len(frames) == 0 {
		return nil, first, 0, errors.New("this is not an MP3 file")
	}
	return
}

// SoundChange is the new data of a sound.
type SoundChange struct {
	Data    []byte
	Samples int
}

// replaceMP3 checks that the game can play a file in the place of a sound.
func (s *Sound) replaceMP3(file []byte) (*SoundChange, error) {
	if s.Codec != "MP3" || s.Channels != 2 {
		return nil, errors.New("only stereo MP3 sounds can be replaced by an MP3 file")
	}
	d, f, n, err := cleanMP3(file)
	if err != nil {
		return nil, err
	}
	if f.rate != s.Rate || f.channels != 2 {
		return nil, fmt.Errorf("the MP3 file has to be stereo with %d Hz like the sound it replaces. This one has %d Hz and %d channel(s)", s.Rate, f.rate, f.channels)
	}
	return &SoundChange{d, n}, nil
}

// Build writes the bank with some sounds replaced.
func (b *Bank) Build(out io.Writer, changes map[int]SoundChange) error {
	src, err := os.Open(b.Path)
	if err != nil {
		return err
	}
	defer src.Close()
	head := append([]byte(nil), b.Header...)
	var list []byte
	total := int64(0)
	for _, s := range b.Sounds {
		e := append([]byte(nil), s.head...)
		n := s.Size
		if c, ok := changes[s.Index]; ok {
			n = alignUp(int64(len(c.Data)), 16)
			le.PutUint32(e[32:], uint32(c.Samples))
			le.PutUint32(e[36:], uint32(n))
			le.PutUint32(e[40:], 0)
			le.PutUint32(e[44:], uint32(c.Samples-1))
		}
		total += n
		list = append(list, e...)
	}
	rest := int64(le.Uint32(head[8:])) - int64(len(list))
	list = append(list, make([]byte, rest)...)
	last := b.Sounds[len(b.Sounds)-1]
	tail := b.size - last.Off - last.Size
	old := int64(le.Uint32(head[12:]))
	used := last.Off + last.Size - b.Sounds[0].Off
	le.PutUint32(head[12:], uint32(old-used+total))
	if _, err := out.Write(append(head, list...)); err != nil {
		return err
	}
	for _, s := range b.Sounds {
		if c, ok := changes[s.Index]; ok {
			d := append([]byte(nil), c.Data...)
			d = append(d, make([]byte, alignUp(int64(len(d)), 16)-int64(len(d)))...)
			if _, err := out.Write(d); err != nil {
				return err
			}
			continue
		}
		if _, err := io.Copy(out, io.NewSectionReader(src, s.Off, s.Size)); err != nil {
			return err
		}
	}
	_, err = io.Copy(out, io.NewSectionReader(src, b.size-tail, tail))
	return err
}
