//go:build !windows

// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"fmt"
	"os/exec"
)

// The window is only there on Windows. Elsewhere the tests drive the interface.
func run() { fmt.Println("Arc Mod Manager", version, "is a program for Windows") }

// hidden starts a program without a window of its own. Only Windows needs it.
func hidden(*exec.Cmd) {}
