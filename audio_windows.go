// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"runtime"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

var (
	winmm      = syscall.NewLazyDLL("winmm.dll")
	pWaveOpen  = winmm.NewProc("waveOutOpen")
	pWavePrep  = winmm.NewProc("waveOutPrepareHeader")
	pWaveFree  = winmm.NewProc("waveOutUnprepareHeader")
	pWaveWrite = winmm.NewProc("waveOutWrite")
	pWaveReset = winmm.NewProc("waveOutReset")
	pWaveClose = winmm.NewProc("waveOutClose")
)

type waveFormat struct {
	tag, channels   uint16
	rate, perSecond uint32
	align, bits     uint16
	extra           uint16
}

type waveHeader struct {
	data          unsafe.Pointer
	size, written uint32
	user          uintptr
	flags, loops  uint32
	next, unused  uintptr
}

var waveTurn atomic.Int64
var waveDone = func() chan struct{} { c := make(chan struct{}); close(c); return c }()

// openWave starts to play what the player has. One that still plays stops first.
func openWave(p *Player, rate int) error {
	turn := waveTurn.Add(1)
	before := waveDone
	f := waveFormat{tag: 1, channels: 2, rate: uint32(rate), perSecond: uint32(rate) * 4, align: 4, bits: 16}
	var h uintptr
	if r, _, _ := pWaveOpen.Call(uintptr(unsafe.Pointer(&h)), 0xFFFFFFFF, uintptr(unsafe.Pointer(&f)), 0, 0, 0); r != 0 {
		return errNoSound
	}
	done := make(chan struct{})
	waveDone = done
	go func() {
		defer close(done)
		<-before
		const parts = 4
		n := rate / 40 * 2
		var head [parts]*waveHeader
		var data [parts][]int16
		size := unsafe.Sizeof(waveHeader{})
		for i := range head {
			data[i] = make([]int16, n)
			head[i] = &waveHeader{data: unsafe.Pointer(&data[i][0]), size: uint32(2 * n)}
			pWavePrep.Call(h, uintptr(unsafe.Pointer(head[i])), size)
		}
		var used [parts]bool
		for more := true; ; {
			waiting := false
			if waveTurn.Load() != turn {
				break
			}
			for i, x := range head {
				if used[i] && atomic.LoadUint32(&x.flags)&1 == 0 {
					waiting = true
					continue
				}
				used[i] = false
				if more {
					if more = p.fill(data[i]); more {
						pWaveWrite.Call(h, uintptr(unsafe.Pointer(x)), size)
						used[i], waiting = true, true
					}
				}
			}
			if !waiting {
				break
			}
			time.Sleep(6 * time.Millisecond)
		}
		pWaveReset.Call(h)
		for _, x := range head {
			pWaveFree.Call(h, uintptr(unsafe.Pointer(x)), size)
		}
		pWaveClose.Call(h)
		runtime.KeepAlive(head)
		runtime.KeepAlive(data)
	}()
	return nil
}
