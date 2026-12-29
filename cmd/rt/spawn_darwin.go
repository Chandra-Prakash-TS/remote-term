package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Terminal apps a new session can be opened in.
const (
	termITerm    = "iterm"
	termTerminal = "terminal"
	termChoices  = "auto, iterm, terminal or background"
)

func validTerminal(name string) bool { return name == termITerm || name == termTerminal }

// pickTerminal prefers whichever app is running, else iTerm2 if installed,
// else Terminal.
func pickTerminal() string {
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

func appName(app string) string {
	if app == termITerm {
		return "iTerm2"
	}
	return "Terminal"
}

// openTerminal types `cd dir && rt command` into a new iTerm2 tab or Terminal window.
func openTerminal(app, exe, dir, command string) (string, error) {
	line := "cd " + shQuote(dir) + " && "
	if command == "" {
		line += "exec " + shQuote(exe)
	} else {
		line += shQuote(exe) + " " + command
	}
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
		return app, fmt.Errorf("unknown terminal %q", app)
	}
	// The first run may wait on macOS's automation prompt; don't hang forever.
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "osascript", "-e", script).CombinedOutput()
	if err != nil {
		return app, fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return app, nil
}

func openFailedText(app string, err error) string {
	if strings.Contains(err.Error(), "-1743") {
		return "Started in the background: macOS blocked opening " + appName(app) +
			". Allow it in System Settings → Privacy & Security → Automation."
	}
	return "Started in the background (couldn't open " + appName(app) + ")"
}

func backgroundCommand(exe, dir, command string) (path string, args, env []string) {
	return defaultShell()[0], []string{"-l", "-c", strings.TrimSpace("exec " + shQuote(exe) + " " + command)}, envWithout("RT_SESSION")
}

// asQuote quotes s as an AppleScript string literal.
func asQuote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}
