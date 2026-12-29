//go:build !windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"syscall"

	"github.com/creack/pty"
)

// ptyProc is a command running in its own pseudo-terminal.
type ptyProc struct {
	*os.File
	tty *os.File
	cmd *exec.Cmd
}

// startPTY is like pty.Start, but keeps our copy of the tty open until Hangup:
// on macOS, output still buffered when the last tty fd closes is discarded,
// which loses everything a quick command (rt ls) prints.
func startPTY(path string, args []string, dir string, env []string, ws winsize) (*ptyProc, error) {
	ptmx, tty, err := pty.Open()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(path, args...)
	cmd.Dir, cmd.Env = dir, env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = tty, tty, tty
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	p := &ptyProc{File: ptmx, tty: tty, cmd: cmd}
	_ = p.Resize(ws)
	if err := cmd.Start(); err != nil {
		tty.Close()
		ptmx.Close()
		return nil, err
	}
	return p, nil
}

func (p *ptyProc) Resize(ws winsize) error {
	return pty.Setsize(p.File, &pty.Winsize{Cols: uint16(ws.Cols), Rows: uint16(ws.Rows)})
}

// Wait returns the command's exit code (128+n if killed by signal n).
func (p *ptyProc) Wait() int {
	err := p.cmd.Wait()
	st := p.cmd.ProcessState
	if st == nil {
		if err != nil {
			return 1
		}
		return 0
	}
	if ws, ok := st.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return st.ExitCode()
}

// Hangup makes Read return EOF once the remaining output has been read.
func (p *ptyProc) Hangup() { p.tty.Close() }

// watchSize calls changed whenever the local terminal is resized.
func watchSize(changed func()) {
	winch := make(chan os.Signal, 1)
	signal.Notify(winch, syscall.SIGWINCH)
	go func() {
		for range winch {
			changed()
		}
	}()
}

func prepareConsole() (restore func()) { return func() {} }

// eofInput is what the terminal key that Go reports as EOF should send; only
// the Windows console has one.
const eofInput = ""

func execDirect(args []string) int {
	path, err := exec.LookPath(args[0])
	if err != nil {
		fmt.Fprintf(os.Stderr, "rt: %v\n", err)
		return 127
	}
	err = syscall.Exec(path, args, os.Environ())
	fmt.Fprintf(os.Stderr, "rt: %v\n", err)
	return 126
}

func defaultShell() []string {
	for _, sh := range []string{os.Getenv("SHELL"), "/bin/zsh", "/bin/bash"} {
		if sh == "" {
			continue
		}
		if _, err := exec.LookPath(sh); err == nil {
			return []string{sh}
		}
	}
	return []string{"/bin/sh"}
}

func quoteArg(s string) string { return shQuote(s) }

func detachDaemon(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

func lockFile(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}

func runOpen([]string) int { return 2 } // Windows only
