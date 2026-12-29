//go:build !windows

package main

import (
	"os/exec"
	"path/filepath"
	"strings"
)

// processRunning reports whether a process with this executable name is
// running. (pgrep misses GUI apps in some contexts; ps doesn't.)
func processRunning(name string) bool {
	out, err := exec.Command("ps", "-axo", "comm=").Output()
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(out), "\n") {
		comm := filepath.Base(strings.TrimSpace(line))
		// Linux cuts process names off at 15 characters.
		if comm == name || (len(comm) == 15 && strings.HasPrefix(name, comm)) {
			return true
		}
	}
	return false
}
