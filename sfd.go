// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// The films of the game are .sfd files of CRI Sofdec: an MPEG-1 program stream of
// packs with 2048 bytes. It has MPEG-1 video and an ADX sound for every language.

type Film struct {
	Path   string
	Size   int64
	Video  *Video
	Sounds [][]byte // ADX.
}

// parallelAll does every part in its own thread.
func parallelAll(n int, f func(i int)) {
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() { defer wg.Done(); f(i) }()
	}
	wg.Wait()
}

// OpenFilm reads a .sfd file, or another file with MPEG-1 video in it.
func OpenFilm(path string) (*Film, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if st.Size() > 1<<30 {
		return nil, errors.New("the film is larger than 1 GB")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	f := &Film{Path: path, Size: int64(len(b))}
	video, sounds, err := splitFilm(b)
	if err != nil {
		return nil, err
	}
	if f.Video, err = NewVideo(video); err != nil {
		return nil, err
	}
	f.Sounds = sounds
	return f, nil
}

// splitFilm takes the streams out of the packs.
func splitFilm(b []byte) (video []byte, sounds [][]byte, err error) {
	if len(b) < 16 || !bytes.Equal(b[:3], []byte{0, 0, 1}) {
		return nil, nil, errors.New("this is not a .sfd film")
	}
	if b[3] == 0xb3 {
		return b, nil, nil // Only the video.
	}
	if b[3] != 0xba || b[4]>>4 != 2 {
		return nil, nil, errors.New("this film is not MPEG-1, which the films of the game are")
	}
	var parts [32][]byte
	video = make([]byte, 0, len(b))
	first := -1
	for at := 0; at+6 <= len(b); {
		if b[at] != 0 || b[at+1] != 0 || b[at+2] != 1 {
			i := nextCode(b, at)
			if i < 0 {
				break
			}
			at = i - 3
			continue
		}
		c := b[at+3]
		if c == 0xba {
			at += 12
			continue
		}
		if c < 0xbb {
			at += 4
			continue
		}
		end := min(len(b), at+6+int(b[at+4])<<8+int(b[at+5]))
		p := b[at+6 : end]
		at = end
		if c < 0xc0 || c > 0xef {
			continue
		}
		for len(p) > 0 && p[0] == 0xff {
			p = p[1:]
		}
		if len(p) > 1 && p[0]>>6 == 1 {
			p = p[2:]
		}
		skip := 1
		if len(p) > 0 && p[0]>>4 == 2 {
			skip = 5
		} else if len(p) > 0 && p[0]>>4 == 3 {
			skip = 10
		}
		if len(p) < skip {
			continue
		}
		p = p[skip:]
		if c < 0xe0 {
			parts[c&31] = append(parts[c&31], p...)
		} else {
			if first < 0 {
				first = int(c)
			}
			if first == int(c) {
				video = append(video, p...)
			}
		}
	}
	for _, p := range parts {
		if len(p) > 1 && p[0] == 0x80 && p[1] == 0 {
			sounds = append(sounds, p)
		}
	}
	return video, sounds, nil
}

const filmSound = 48000 // Samples in a second.

// joinFilm writes a .sfd file like those of the game. The names and times in its
// header are only notes.
func joinFilm(w io.Writer, name string, v *Video, sounds [][]byte) error {
	const pack = 2048
	es := v.es[:len(v.es)-16]
	na := len(sounds)
	bytesPerSecond := 13302004 + 54857*na
	rate := (bytesPerSecond + 49) / 50
	mux := []byte{0x80 | byte(rate>>15), byte(rate >> 7), byte(rate<<1) | 1}
	n := 0
	var fail error
	// put writes a pack and fills it up.
	put := func(parts ...[]byte) {
		p := make([]byte, 0, pack)
		scr := (int64(n)*pack*90000 + int64(rate)*25) / (int64(rate) * 50)
		p = append(p, 0, 0, 1, 0xba)
		p = append(p, stamp(2, scr)...)
		p = append(p, mux...)
		for _, x := range parts {
			p = append(p, x...)
		}
		if left := pack - len(p); left >= 7 {
			p = append(p, 0, 0, 1, 0xbe, byte((left-6)>>8), byte(left-6), 0x0f)
			for len(p) < pack {
				p = append(p, 0xff)
			}
		} else if left != 0 {
			fail = fmt.Errorf("a pack of the film has %d bytes too many or too few", left)
		}
		if fail == nil {
			_, fail = w.Write(p)
		}
		n++
	}
	part := func(id byte, data ...[]byte) []byte {
		b := []byte{0, 0, 1, id, 0, 0}
		for _, d := range data {
			b = append(b, d...)
		}
		binary.BigEndian.PutUint16(b[4:], uint16(len(b)-6))
		return b
	}
	if na > 0 {
		h := append(append([]byte{}, mux...), byte(na<<2|2), 0x20, 0xff)
		for i := range sounds {
			h = append(h, 0xc0+byte(i), 0xc0, 4)
		}
		put(part(0xbb, h))
	}
	put(part(0xbb, mux, []byte{2, 0x21, 0xff, 0xe0, 0xe0, 0x2e}))

	// When every picture is shown and when it has to be there.
	fps := v.FPS()
	time90 := func(i int) int64 { return int64(float64(i) * 90000 / fps) }
	shown := make([]int, len(v.pics))
	for i, p := range v.show {
		shown[p] = i
	}
	delay := false
	for _, p := range v.pics {
		delay = delay || p.kind == 3
	}
	most, group, apart := 0, 0, 0
	for i, p := range v.pics {
		end := len(es)
		if i+1 < len(v.pics) {
			end = v.pics[i+1].at
		}
		most = max(most, end-p.at)
		if i > 0 && group == 0 && p.kind == 1 {
			group = shown[i]
		}
		if i > 0 && apart == 0 && p.kind != 3 {
			apart = shown[i]
		}
	}
	if group == 0 {
		group = len(v.pics)
	}

	h := make([]byte, pack-12)
	at := func(i int, b ...byte) { copy(h[i-12:], b) }
	text := func(i int, s string) { copy(h[i-12:], s) }
	num := func(i, v int) { binary.LittleEndian.PutUint32(h[i-12:], uint32(v)) }
	date := time.Now().Format("200601021504")
	short := strings.ToUpper(notPlain.ReplaceAllString(strings.TrimSuffix(filepath.Base(name), filepath.Ext(name)), ""))
	short = fmt.Sprintf("%-8s", short[:min(8, len(short))])
	at(12, 0, 0, 1, 0xbf, 7, 0xee)
	text(32, "SofdecStream            ")
	at(56, 2, 0x1d)
	text(64, short+".SFD"+date)
	text(96, "Sofdec CRAFT/GUI Ver.1.80")
	at(128, 0, 8, 0, 0, 0, 0, 0, 0, 2, 0, 0, 0, 0, 8)
	at(176, byte(na+2), byte(na), 1, 1)
	num(180, bytesPerSecond)
	ms := 0
	for _, s := range sounds {
		ms = max(ms, int(int64(binary.BigEndian.Uint32(s[12:]))*1000/int64(binary.BigEndian.Uint32(s[8:]))))
	}
	num(184, ms)
	num(188, int(float64(v.Len())*1000/fps+.001))
	num(192, v.Len())
	num(196, most+8)
	num(200, (len(es)-4+v.Len()-1)/v.Len())
	text(384, "<SFM_P2>.TMP"+date)
	at(408, 0xbf)
	text(448, short+".SFV"+date)
	at(472, 0xe0, 0, 0xff, 0xff, byte(v.W>>4), byte(v.W<<4)|byte(v.H>>8), byte(v.H), byte(v.Rate), 1, 0, 0, 16, 0, byte(group), byte(apart))
	for i, s := range sounds {
		text(512+64*i, short+".SFA"+date)
		at(536+64*i, 0xc0+byte(i), 0, 0, s[7], s[11], s[10], s[9], s[8])
	}
	put(h)
	put(part(0xbf, filmNotes(v)))

	// The sound comes a little before the pictures that it belongs to.
	const chunk = 2016
	heard := make([]int, na)
	sound := func(i int) {
		d := sounds[i]
		p := d[heard[i]:min(len(d), heard[i]+chunk)]
		pts := int64(heard[i]) * 32 * 90000 / (18 * int64(d[7])) / int64(binary.BigEndian.Uint32(d[8:]))
		put(part(0xc0+byte(i), []byte{0x40, 4}, stamp(2, pts), p))
		heard[i] += len(p)
	}
	next := func(until int64) {
		for i, d := range sounds {
			for heard[i] < len(d) && int64(heard[i])*32*90000/(18*int64(d[7]))/int64(binary.BigEndian.Uint32(d[8:])) <= until {
				sound(i)
			}
		}
	}
	next(0)
	pic := 0
	for pos := 0; pos < len(es); {
		size := min(2018, len(es)-pos)
		head, stuff := []byte{0x60, 0x2e}, 9
		dts := int64(-1)
		if pic < len(v.pics) && v.pics[pic].at-4 < pos+size {
			dts = time90(pic)
			pts := time90(shown[pic])
			if v.pics[pic].kind != 3 && (delay || pic == 0) {
				head, stuff = append(append(head, stamp(3, pts)...), stamp(1, dts)...), 0
			} else {
				head, stuff = append(head, stamp(2, pts)...), 5
			}
			for pic < len(v.pics) && v.pics[pic].at-4 < pos+size {
				pic++
			}
		} else {
			head = append(head, 0x0f)
		}
		if left := 2018 - size; left > 0 && left < 7 {
			// No room for padding of its own.
			if stuff+left > 16 {
				size -= 7
			} else {
				stuff += left
			}
		}
		put(part(0xe0, bytes.Repeat([]byte{0xff}, stuff), head, es[pos:pos+size]))
		pos += size
		if dts >= 0 {
			next(dts)
		}
	}
	next(1 << 60)
	if fail != nil {
		return fail
	}
	end := bytes.Repeat([]byte{0xff}, pack)
	copy(end, []byte{0, 0, 1, 0xb9})
	_, err := w.Write(end)
	return err
}

// stamp is a time in a pack.
func stamp(mark byte, t int64) []byte {
	return []byte{mark<<4 | byte(t>>29)&14 | 1, byte(t >> 22), byte(t>>14) | 1, byte(t >> 7), byte(t<<1) | 1}
}

// filmNotes are the settings of the video, as the tools of the game wrote them.
func filmNotes(v *Video) []byte {
	b := bytes.Repeat([]byte{' '}, 576)
	put := func(i int, s ...string) {
		for _, x := range s {
			copy(b[i:], x+"\x00")
			i += len(x) + 1
		}
	}
	fps := fmt.Sprintf("%.0f", v.FPS()*1000)
	count, w, h := itoa(v.Len()), itoa(v.W), itoa(v.H)
	put(0, "CRITAGS", "0000230", "SFVFTRS", "0000210", "SFV")
	put(0x28, "200")
	put(0x30, "SFV:TOP", "30")
	put(0x40, "000:00:00:00", "0V0"+fps)
	put(0x56, count)
	put(0x60, "IPB", "234", "0")
	b[0x6c] = '1'
	put(0x70, "SFV:DCD", "10")
	put(0x80, count)
	put(0x8a, "0")
	put(0x90, "SFV:ECD", "f0")
	put(0xa0, "CRI_SVE 3.987CRI")
	put(0xc0, w)
	put(0xc5, h)
	put(0xca, "V0")
	put(0xd4, itoa(v.Len()-1))
	put(0xe0, "5399999", "5399999", "0")
	put(0xf8, "N10000")
	put(0x100, "10000")
	put(0x107, "10000")
	copy(b[0x10e:], "YN0\x00")
	put(0x11a, "NO")
	put(0x120, "0")
	put(0x126, "0")
	put(0x12c, "0")
	put(0x130, "N1")
	put(0x136, "4")
	put(0x13b, "2")
	put(0x140, "HCON", "0")
	copy(b[0x146:], "  0.0000\x00 1.0000\x00 1.0000\x00 1.0000\x00 1.0000\x00 1.0000\x00 1.0000\x00 ")
	put(0x180, "TMPGLib 2.08.17", "SFV:SRC", "30")
	put(0x1a0, "p2M")
	put(0x1b0, w)
	put(0x1b5, h)
	put(0x1ba, fps, "32", count)
	put(0x1d0, "SFV:BTM", "40")
	copy(b[0x1e0:], "!  0 /#")
	put(0x200, "Sofdec Elem Stm", "200")
	copy(b[0x21c:], "\x00\x00\x01\xb7")
	put(0x220, "SFVFTRE", "0000000", "CRITAGE", "0000000")
	return b
}
