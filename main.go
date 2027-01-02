// SPDX-License-Identifier: GPL-3.0-only

// Arc Mod Manager looks into the packages of Iron Man (2008) for the Xbox 360,
// changes single objects in them and installs such changes as small patches.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"time"
)

const version = "1.0.0"

// configDir is where the settings and the log are.
func configDir() string {
	d, err := os.UserConfigDir()
	if err != nil {
		d = os.TempDir()
	}
	return filepath.Join(d, "Arc Mod Manager")
}

// crash keeps what went wrong, so that it can be sent to somebody.
func crash(x any) string {
	path := filepath.Join(configDir(), "crash.txt")
	os.MkdirAll(filepath.Dir(path), 0o755)
	os.WriteFile(path, []byte(fmt.Sprintf("Arc Mod Manager %s, %s\n%v\n\n%s", version, time.Now().Format(time.RFC3339), x, debug.Stack())), 0o644)
	return path
}

func main() { run() }
