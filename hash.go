// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"strings"
	"sync"
)

// HashID is the string id hash the game uses for names.
func HashID(s string) uint32 {
	n := len(s)
	h := uint32(n)
	low := func(i int) uint32 { return uint32(uint16(int16(int8(s[i])))) }
	pair := func(i int) uint32 { return uint32(s[i+1])<<8 | low(i) }
	i := 0
	for ; i+4 <= n; i += 4 {
		h += pair(i)
		h ^= (pair(i+2) ^ (h << 5)) << 11
		h += h >> 11
	}
	switch n - i {
	case 3:
		h += pair(i)
		h ^= (uint32(s[i+2])<<2 ^ h) << 16
		h += h >> 11
	case 2:
		h += pair(i)
		h ^= h << 11
		h += h >> 17
	case 1:
		h += uint32(int32(int8(s[i])))
		h ^= h << 10
		h += h >> 1
	}
	h ^= h << 3
	h += h >> 5
	h ^= h << 2
	h += h >> 15
	h ^= h << 10
	return h
}

// Names of material parameters. Packages only keep their hashes.
var knownNames = map[uint32]string{}
var knownMu sync.RWMutex

func learn(s string) {
	if s != "" {
		h := HashID(s)
		knownMu.Lock()
		knownNames[h] = s
		knownMu.Unlock()
	}
}

func nameOfHash(h uint32) (string, bool) {
	knownMu.RLock()
	defer knownMu.RUnlock()
	s, ok := knownNames[h]
	return s, ok
}

func init() {
	for _, s := range strings.Fields(materialNames) {
		learn(s)
	}
}
