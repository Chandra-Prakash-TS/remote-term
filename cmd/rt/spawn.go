package main

import (
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
)

// Values of --terminal that every system has; each adds its own apps.
const (
	termAuto       = "auto"
	termBackground = "background"
)

// spawn opens a new mirrored terminal on the laptop running command in dir
// (an empty command means a plain shell). It falls back to a background
// session if no window can be opened (e.g. permission not granted yet).
func (d *daemon) spawn(dir, command string) (string, error) {
	dir, err := resolveDir(dir)
	if err != nil {
		return "", err
	}
	command = strings.TrimSpace(command)
	if len(command) > 1000 || strings.ContainsAny(command, "\r\n") {
		return "", errors.New("command must be a single line under 1000 characters")
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}

	app := d.terminal
	if app == termAuto {
		app = pickTerminal()
	}
	text := "Started in the background (no laptop window)"
	if app != termBackground {
		opened, err := openTerminal(app, exe, dir, command)
		if err == nil {
			log.Printf("spawned in %s: %q in %s", opened, command, dir)
			return "Opened in " + appName(opened), nil
		}
		log.Printf("opening %s failed, starting in background: %v", appName(app), err)
		text = openFailedText(app, err)
	}
	if err := spawnBackground(exe, dir, command); err != nil {
		return "", err
	}
	return text, nil
}

// spawnBackground runs the session in a PTY the daemon holds, with no window.
func spawnBackground(exe, dir, command string) error {
	path, args, env := backgroundCommand(exe, dir, command)
	p, err := startPTY(path, args, dir, env, winsize{Cols: 120, Rows: 36})
	if err != nil {
		return err
	}
	go func() { _, _ = io.Copy(io.Discard, p) }()
	go func() {
		p.Wait()
		p.Hangup()
		p.Close()
	}()
	log.Printf("spawned in background: %q in %s", command, dir)
	return nil
}

func resolveDir(dir string) (string, error) {
	dir = strings.TrimSpace(dir)
	home, _ := os.UserHomeDir()
	switch {
	case dir == "" || dir == "~":
		dir = home
	case strings.HasPrefix(dir, "~/") || strings.HasPrefix(dir, `~\`):
		dir = filepath.Join(home, dir[2:])
	case !filepath.IsAbs(dir):
		dir = filepath.Join(home, dir)
	}
	fi, err := os.Stat(dir)
	if err != nil || !fi.IsDir() {
		return "", fmt.Errorf("folder not found: %s", dir)
	}
	return filepath.Clean(dir), nil
}

// shQuote quotes s for a POSIX shell.
func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
