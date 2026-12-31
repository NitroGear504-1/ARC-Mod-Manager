// SPDX-License-Identifier: GPL-3.0-only

package main

import "math/bits"

// The tables of MPEG-1 video, ISO 11172-2. A code is its value and its length.

type vlc struct {
	code uint16
	n    uint8
}

var mpDCY = [12]vlc{{4, 3}, {0, 2}, {1, 2}, {5, 3}, {6, 3}, {14, 4}, {30, 5}, {62, 6}, {126, 7}, {254, 8}, {510, 9}, {511, 9}}
var mpDCC = [12]vlc{{0, 2}, {1, 2}, {2, 2}, {6, 3}, {14, 4}, {30, 5}, {62, 6}, {126, 7}, {254, 8}, {510, 9}, {1022, 10}, {1023, 10}}

// The codes for coefficients: for every run the codes for level 1 and up.
var mpAC = [32][]vlc{
	{{3, 2}, {4, 4}, {5, 5}, {6, 7}, {0x26, 8}, {0x21, 8}, {0xa, 10}, {0x1d, 12}, {0x18, 12}, {0x13, 12}, {0x10, 12}, {0x1a, 13},
		{0x19, 13}, {0x18, 13}, {0x17, 13}, {0x1f, 14}, {0x1e, 14}, {0x1d, 14}, {0x1c, 14}, {0x1b, 14}, {0x1a, 14}, {0x19, 14},
		{0x18, 14}, {0x17, 14}, {0x16, 14}, {0x15, 14}, {0x14, 14}, {0x13, 14}, {0x12, 14}, {0x11, 14}, {0x10, 14}, {0x18, 15},
		{0x17, 15}, {0x16, 15}, {0x15, 15}, {0x14, 15}, {0x13, 15}, {0x12, 15}, {0x11, 15}, {0x10, 15}},
	{{3, 3}, {6, 6}, {0x25, 8}, {0xc, 10}, {0x1b, 12}, {0x16, 13}, {0x15, 13}, {0x1f, 15}, {0x1e, 15}, {0x1d, 15}, {0x1c, 15},
		{0x1b, 15}, {0x1a, 15}, {0x19, 15}, {0x13, 16}, {0x12, 16}, {0x11, 16}, {0x10, 16}},
	{{5, 4}, {4, 7}, {0xb, 10}, {0x14, 12}, {0x14, 13}},
	{{7, 5}, {0x24, 8}, {0x1c, 12}, {0x13, 13}},
	{{6, 5}, {0xf, 10}, {0x12, 12}},
	{{7, 6}, {9, 10}, {0x12, 13}},
	{{5, 6}, {0x1e, 12}, {0x14, 16}},
	{{4, 6}, {0x15, 12}}, {{7, 7}, {0x11, 12}}, {{5, 7}, {0x11, 13}}, {{0x27, 8}, {0x10, 13}}, {{0x23, 8}, {0x1a, 16}},
	{{0x22, 8}, {0x19, 16}}, {{0x20, 8}, {0x18, 16}}, {{0xe, 10}, {0x17, 16}}, {{0xd, 10}, {0x16, 16}}, {{8, 10}, {0x15, 16}},
	{{0x1f, 12}}, {{0x1a, 12}}, {{0x19, 12}}, {{0x17, 12}}, {{0x16, 12}}, {{0x1f, 13}}, {{0x1e, 13}}, {{0x1d, 13}}, {{0x1c, 13}},
	{{0x1b, 13}}, {{0x1f, 16}}, {{0x1e, 16}}, {{0x1d, 16}}, {{0x1c, 16}}, {{0x1b, 16}},
}

var mpCBP = [64]vlc{{1, 9}, {0xb, 5}, {9, 5}, {0xd, 6}, {0xd, 4}, {0x17, 7}, {0x13, 7}, {0x1f, 8},
	{0xc, 4}, {0x16, 7}, {0x12, 7}, {0x1e, 8}, {0x13, 5}, {0x1b, 8}, {0x17, 8}, {0x13, 8},
	{0xb, 4}, {0x15, 7}, {0x11, 7}, {0x1d, 8}, {0x11, 5}, {0x19, 8}, {0x15, 8}, {0x11, 8},
	{0xf, 6}, {0xf, 8}, {0xd, 8}, {3, 9}, {0xf, 5}, {0xb, 8}, {7, 8}, {7, 9},
	{0xa, 4}, {0x14, 7}, {0x10, 7}, {0x1c, 8}, {0xe, 6}, {0xe, 8}, {0xc, 8}, {2, 9},
	{0x10, 5}, {0x18, 8}, {0x14, 8}, {0x10, 8}, {0xe, 5}, {0xa, 8}, {6, 8}, {6, 9},
	{0x12, 5}, {0x1a, 8}, {0x16, 8}, {0x12, 8}, {0xd, 5}, {9, 8}, {5, 8}, {5, 9},
	{0xc, 5}, {8, 8}, {4, 8}, {4, 9}, {7, 3}, {0xa, 5}, {8, 5}, {0xc, 6}}

var mpMotion = [17]vlc{{1, 1}, {1, 2}, {1, 3}, {1, 4}, {3, 6}, {5, 7}, {4, 7}, {3, 7}, {0xb, 9}, {0xa, 9}, {9, 9}, {0x11, 10},
	{0x10, 10}, {0xf, 10}, {0xe, 10}, {0xd, 10}, {0xc, 10}}

// Steps from 1 to 33, then the escape for 33 more and the one to ignore.
var mpStep = [35]vlc{{1, 1}, {3, 3}, {2, 3}, {3, 4}, {2, 4}, {3, 5}, {2, 5}, {7, 7}, {6, 7}, {0xb, 8}, {0xa, 8}, {9, 8}, {8, 8},
	{7, 8}, {6, 8}, {0x17, 10}, {0x16, 10}, {0x15, 10}, {0x14, 10}, {0x13, 10}, {0x12, 10}, {0x23, 11}, {0x22, 11}, {0x21, 11},
	{0x20, 11}, {0x1f, 11}, {0x1e, 11}, {0x1d, 11}, {0x1c, 11}, {0x1b, 11}, {0x1a, 11}, {0x19, 11}, {0x18, 11}, {8, 11}, {0xf, 11}}

// What a block of 16 pixels comes with.
const (
	mbIntra = 1 << iota
	mbCoded
	mbBack
	mbFwd
	mbQuant
)

type mbKind struct {
	vlc
	kind uint8
}

var mpKinds = [4][]mbKind{1: {{vlc{1, 1}, mbIntra}, {vlc{1, 2}, mbIntra | mbQuant}},
	2: {{vlc{1, 1}, mbFwd | mbCoded}, {vlc{1, 2}, mbCoded}, {vlc{1, 3}, mbFwd}, {vlc{3, 5}, mbIntra},
		{vlc{2, 5}, mbFwd | mbCoded | mbQuant}, {vlc{1, 5}, mbCoded | mbQuant}, {vlc{1, 6}, mbIntra | mbQuant}},
	3: {{vlc{2, 2}, mbFwd | mbBack}, {vlc{3, 2}, mbFwd | mbBack | mbCoded}, {vlc{2, 3}, mbBack}, {vlc{3, 3}, mbBack | mbCoded},
		{vlc{2, 4}, mbFwd}, {vlc{3, 4}, mbFwd | mbCoded}, {vlc{3, 5}, mbIntra}, {vlc{2, 5}, mbFwd | mbBack | mbCoded | mbQuant},
		{vlc{3, 6}, mbFwd | mbCoded | mbQuant}, {vlc{2, 6}, mbBack | mbCoded | mbQuant}, {vlc{1, 6}, mbIntra | mbQuant}}}

var mpZigzag = [64]uint8{0, 1, 8, 16, 9, 2, 3, 10, 17, 24, 32, 25, 18, 11, 4, 5, 12, 19, 26, 33, 40, 48, 41, 34, 27, 20, 13, 6, 7, 14, 21, 28,
	35, 42, 49, 56, 57, 50, 43, 36, 29, 22, 15, 23, 30, 37, 44, 51, 58, 59, 52, 45, 38, 31, 39, 46, 53, 60, 61, 54, 47, 55, 62, 63}

// The usual matrix for whole pictures, by row.
var mpIntra = [64]uint8{8, 16, 19, 22, 26, 27, 29, 34, 16, 16, 22, 24, 27, 29, 34, 37, 19, 22, 26, 27, 29, 34, 34, 38, 22, 22, 26, 27, 29, 34, 37, 40,
	22, 26, 27, 29, 32, 35, 40, 48, 26, 27, 29, 32, 35, 40, 48, 58, 26, 27, 29, 34, 38, 46, 56, 69, 27, 29, 35, 38, 46, 56, 69, 83}

var mpRates = [9]float64{0, 24000. / 1001, 24, 25, 30000. / 1001, 30, 50, 60000. / 1001, 60}

// lookup makes a table by the next bits. An entry is the value times 32 and the length.
func lookup(bitsN int, codes []vlc) []uint16 {
	t := make([]uint16, 1<<bitsN)
	for i, c := range codes {
		if c.n == 0 {
			continue
		}
		at := int(c.code) << (bitsN - int(c.n))
		for k := range 1 << (bitsN - int(c.n)) {
			t[at+k] = uint16(i)<<5 | uint16(c.n)
		}
	}
	return t
}

func kindCodes(l []mbKind) []vlc {
	t := make([]vlc, 32)
	for _, x := range l {
		t[x.kind] = x.vlc
	}
	return t
}

// acEntry has the length with the sign, the run and the level. A level of 0 is
// an escape and a run of 64 the end.
type acEntry struct{ n, run, level uint8 }

var (
	tabDCY, tabDCC   = lookup(9, mpDCY[:]), lookup(10, mpDCC[:])
	tabCBP, tabStep  = lookup(9, mpCBP[:]), lookup(11, mpStep[:])
	tabMotion        = lookup(10, mpMotion[:])
	tabKind          = [4][]uint16{nil, lookup(6, kindCodes(mpKinds[1])), lookup(6, kindCodes(mpKinds[2])), lookup(6, kindCodes(mpKinds[3]))}
	tabAC10, tabAC16 = acTables()
)

// acTables are by the next 10 bits, and by the next 16 if the first 6 are zero.
func acTables() (short, long [1024]acEntry) {
	put := func(c vlc, e acEntry) {
		at, k := int(c.code)<<(16-c.n), 1<<(16-c.n)
		if at < 1024 {
			for i := range k {
				long[at+i] = e
			}
		} else {
			for i := 0; i < k; i += 64 {
				short[(at+i)>>6] = e
			}
		}
	}
	for run, l := range mpAC {
		for i, c := range l {
			put(c, acEntry{c.n + 1, uint8(run), uint8(i + 1)})
		}
	}
	put(vlc{2, 2}, acEntry{2, 64, 1})
	put(vlc{1, 6}, acEntry{6, 0, 0})
	return
}

func bitLen(v int) int { return bits.Len(uint(max(v, -v))) }
