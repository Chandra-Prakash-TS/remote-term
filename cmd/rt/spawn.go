package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/creack/pty"
)

// Terminal apps a new session can be opened in.
const (
	termAuto       = "auto"
	termITerm      = "iterm"
	termTerminal   = "terminal"
	termBackground = "background"
)

// spawn opens a new mirrored terminal on the laptop running command in dir
// (an empty command means a plain shell). It types `cd dir && rt command`
// into a new iTerm2 tab or Terminal window, and falls back to a background
// session if the app can't be scripted (e.g. permission not granted yet).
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

	app := d.pickTerminal()
	if app != termBackground {
		line := "cd " + shQuote(dir) + " && "
		if command == "" {
			line += "exec " + shQuote(exe)
		} else {
			line += shQuote(exe) + " " + command
		}
		err := openInApp(app, line)
		if err == nil {
			log.Printf("spawned in %s: %s", app, line)
			return "Opened in " + appName(app), nil
		}
		log.Printf("opening %s failed, starting in background: %v", appName(app), err)
		if err := spawnBackground(exe, dir, command); err != nil {
			return "", err
		}
		if strings.Contains(err.Error(), "-1743") {
			return "Started in the background: macOS blocked opening " + appName(app) +
				". Allow it in System Settings → Privacy & Security → Automation.", nil
		}
		return "Started in the background (couldn't open " + appName(app) + ")", nil
	}
	if err := spawnBackground(exe, dir, command); err != nil {
		return "", err
	}
	return "Started in the background (no laptop window)", nil
}

// pickTerminal honours --terminal, else prefers whichever app is running,
// else iTerm2 if installed, else Terminal.
func (d *daemon) pickTerminal() string {
	if d.terminal != termAuto {
		return d.terminal
	}
	if processRunning("iTerm2") {
		return termITerm
	}
	if processRunning("Terminal") {
		return termTerminal
	}
	if _, err := os.Stat("/Applications/iTerm.app"); err == nil {
		return termITerm
	}
	return termTerminal
}

// processRunning reports whether a process with this executable name is
// running. (pgrep misses GUI apps in some contexts; ps doesn't.)
func processRunning(name string) bool {
	out, err := exec.Command("ps", "-axo", "comm=").Output()
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(out), "\n") {
		if filepath.Base(strings.TrimSpace(line)) == name {
			return true
		}
	}
	return false
}

func appName(app string) string {
	if app == termITerm {
		return "iTerm2"
	}
	return "Terminal"
}

func openInApp(app, line string) error {
	var script string
	switch app {
	case termITerm:
		script = `tell application "iTerm"
	activate
	if (count of windows) = 0 then
		create window with default profile
	else
		tell current window to create tab with default profile
	end if
	tell current session of current window to write text ` + asQuote(line) + `
end tell`
	case termTerminal:
		script = `tell application "Terminal"
	activate
	do script ` + asQuote(line) + `
end tell`
	default:
		return fmt.Errorf("unknown terminal %q", app)
	}
	// The first run may wait on macOS's automation prompt; don't hang forever.
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "osascript", "-e", script).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// spawnBackground runs the session in a PTY the daemon holds, with no window.
func spawnBackground(exe, dir, command string) error {
	script := "exec " + shQuote(exe)
	if command != "" {
		script += " " + command
	}
	cmd := exec.Command(defaultShell(), "-l", "-c", script)
	cmd.Dir = dir
	cmd.Env = envWithout("RT_SESSION")
	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: 120, Rows: 36})
	if err != nil {
		return err
	}
	go func() {
		_, _ = io.Copy(io.Discard, ptmx)
		_ = cmd.Wait()
		ptmx.Close()
	}()
	log.Printf("spawned in background: %s (in %s)", script, dir)
	return nil
}

func resolveDir(dir string) (string, error) {
	dir = strings.TrimSpace(dir)
	home, _ := os.UserHomeDir()
	switch {
	case dir == "" || dir == "~":
		dir = home
	case strings.HasPrefix(dir, "~/"):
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

// asQuote quotes s as an AppleScript string literal.
func asQuote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}
