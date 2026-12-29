package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const termChoices = "auto, background, or a terminal app such as gnome-terminal, konsole, kitty or xterm"

// linuxTerms are the terminal apps we know how to open, in order of
// preference. args come before the command to run; {dir} is the folder.
var linuxTerms = []struct {
	name string
	proc string // process name, if different
	args []string
}{
	{"gnome-terminal", "gnome-terminal-server", []string{"--working-directory={dir}", "--"}},
	{"ptyxis", "", []string{"--new-window", "--working-directory={dir}", "--"}},
	{"kgx", "", []string{"--working-directory={dir}", "--"}},
	{"konsole", "", []string{"--workdir", "{dir}", "-e"}},
	{"xfce4-terminal", "", []string{"--working-directory={dir}", "-x"}},
	{"mate-terminal", "", []string{"--working-directory={dir}", "-x"}},
	{"kitty", "", []string{"--directory", "{dir}"}},
	{"alacritty", "", []string{"--working-directory", "{dir}", "-e"}},
	{"wezterm", "wezterm-gui", []string{"start", "--cwd", "{dir}", "--"}},
	{"ghostty", "", []string{"-e"}},
	{"foot", "", []string{"--working-directory={dir}"}},
	{"x-terminal-emulator", "", []string{"-e"}},
	{"xterm", "", []string{"-e"}},
}

func validTerminal(name string) bool {
	for _, t := range linuxTerms {
		if t.name == name {
			return true
		}
	}
	return false
}

// pickTerminal prefers $TERMINAL, then an app that's already running, then
// any that's installed. Without a desktop (SSH, server) it's the background.
func pickTerminal() string {
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return termBackground
	}
	if t := filepath.Base(os.Getenv("TERMINAL")); validTerminal(t) && installed(t) {
		return t
	}
	for _, t := range linuxTerms {
		proc := t.proc
		if proc == "" {
			proc = t.name
		}
		if installed(t.name) && processRunning(proc) {
			return t.name
		}
	}
	for _, t := range linuxTerms {
		if installed(t.name) {
			return t.name
		}
	}
	return termBackground
}

func installed(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func appName(app string) string { return app }

func openTerminal(app, exe, dir, command string) (string, error) {
	for _, t := range linuxTerms {
		if t.name != app {
			continue
		}
		var args []string
		for _, a := range t.args {
			args = append(args, strings.ReplaceAll(a, "{dir}", dir))
		}
		script := "cd " + shQuote(dir) + " && "
		if command == "" {
			script += "exec " + shQuote(exe)
		} else { // leave a shell behind, so the window doesn't vanish with the output
			script += shQuote(exe) + " " + command + "; exec " + shQuote(defaultShell()[0])
		}
		// Through env, because some apps start the command from a server process.
		args = append(args, "env", "-u", "RT_SESSION", "RT_SPAWN=1", "RT_DIR="+rtDir())
		args = append(args, loginShell(script)...)
		return app, launch(exec.Command(app, args...))
	}
	return app, fmt.Errorf("unknown terminal %q", app)
}

// launch starts a terminal app. Some keep running, others hand over to a
// server and exit; only an early failure counts as an error.
func launch(cmd *exec.Cmd) error {
	cmd.Env = envWithout("RT_SESSION")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			return errors.New(filepath.Base(cmd.Path) + ": " + err.Error())
		}
	case <-time.After(1500 * time.Millisecond):
	}
	return nil
}

func openFailedText(app string, _ error) string {
	return "Started in the background (couldn't open " + app + ")"
}

// loginShell runs script in an interactive login shell: most Linux setups add
// npm, nvm and the like to PATH in .bashrc, which only interactive shells read.
func loginShell(script string) []string {
	return []string{defaultShell()[0], "-l", "-i", "-c", script}
}

// RT_SPAWN tells an auto-mirroring .bashrc to leave this shell alone.
func backgroundCommand(exe, dir, command string) (path string, args, env []string) {
	argv := loginShell(strings.TrimSpace("cd " + shQuote(dir) + " && exec " + shQuote(exe) + " " + command))
	return argv[0], argv[1:], append(envWithout("RT_SESSION"), "RT_SPAWN=1")
}
