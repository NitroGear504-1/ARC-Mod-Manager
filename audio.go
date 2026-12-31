// SPDX-License-Identifier: GPL-3.0-only

package main

import "sync"

// Player plays one sound. The system asks it for samples.
type Player struct {
	mu     sync.Mutex
	ch     [2][]float32
	rate   int
	at     int
	on     bool
	loop   bool
	volume float64
	err    string // Why nothing can be heard.
	open   func(*Player, int) error
}

func (p *Player) Load(ch [2][]float32, rate int) {
	p.mu.Lock()
	p.ch, p.rate, p.at, p.on = ch, rate, 0, false
	p.mu.Unlock()
}

func (p *Player) Play() error {
	p.mu.Lock()
	if len(p.ch[0]) == 0 {
		p.mu.Unlock()
		return nil
	}
	if p.at >= len(p.ch[0]) {
		p.at = 0
	}
	p.on = true
	rate := p.rate
	p.mu.Unlock()
	if p.open != nil {
		if err := p.open(p, rate); err != nil {
			p.Pause()
			return err
		}
	}
	return nil
}

func (p *Player) Pause() { p.mu.Lock(); p.on = false; p.mu.Unlock() }

func (p *Player) Seek(t float64) {
	p.mu.Lock()
	p.at = int(max(0, min(1, t)) * float64(len(p.ch[0])))
	p.mu.Unlock()
}

func (p *Player) Playing() bool { p.mu.Lock(); defer p.mu.Unlock(); return p.on }

// Place is how far it is, and how long the sound is, in seconds.
func (p *Player) Place() (at, all float64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.rate == 0 {
		return 0, 0
	}
	return float64(min(p.at, len(p.ch[0]))) / float64(p.rate), float64(len(p.ch[0])) / float64(p.rate)
}

// fill writes the next samples for two channels, and tells whether there were any.
func (p *Player) fill(out []int16) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	any := false
	for i := 0; i+1 < len(out); i += 2 {
		if p.on && p.at >= len(p.ch[0]) {
			if p.loop && len(p.ch[0]) > 0 {
				p.at = 0
			} else {
				p.on = false
				p.at = 0
			}
		}
		if !p.on {
			out[i], out[i+1] = 0, 0
			continue
		}
		for c := range p.ch {
			out[i+c] = int16(max(-1, min(1, float64(p.ch[c][p.at])*p.volume)) * 32767)
		}
		p.at++
		any = true
	}
	return any
}
