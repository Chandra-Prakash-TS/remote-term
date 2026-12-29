package main

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	termWT      = "wt"      // Windows Terminal
	termConsole = "console" // a classic console window
	termChoices = "auto, wt, console or background"
)

func validTerminal(name string) bool { return name == termWT || name == termConsole }

func pickTerminal() string {
	if _, err := exec.LookPath("wt.exe"); err == nil {
		return termWT
	}
	return termConsole
}

func appName(app string) string {
	if app == termWT {
		return "Windows Terminal"
	}
	return "a console window"
}

// openRequest is handed to `rt __open`, which runs inside the new window. Hex
// JSON survives every layer of Windows quoting untouched.
type openRequest struct {
	Dir     string `json:"dir"`
	Command string `json:"command"`
	RTDir   string `json:"rtdir"`
	Keep    bool   `json:"keep"`   // leave a shell behind when the command ends
	Ticket  string `json:"ticket"` // file to claim (delete) before starting
}

func openArgs(dir, command, ticket string, keep bool) []string {
	return []string{"__open", hex.EncodeToString(mustJSON(openRequest{dir, command, rtDir(), keep, ticket}))}
}

// openTerminal returns the app that was used in the end.
func openTerminal(app, exe, dir, command string) (string, error) {
	err := openWindow(app, exe, dir, command)
	if err != nil && app == termWT {
		log.Printf("Windows Terminal didn't open (%v), trying a console window", err)
		app = termConsole
		err = openWindow(app, exe, dir, command)
	}
	return app, err
}

// openWindow starts the app and waits for our process inside it: wt.exe
// reports success even when no window appears. Whoever deletes the ticket
// file first wins, so a window that shows up too late does nothing.
func openWindow(app, exe, dir, command string) error {
	f, err := os.CreateTemp(rtDir(), "open-*")
	if err != nil {
		return err
	}
	ticket := f.Name()
	f.Close()
	args := openArgs(dir, command, ticket, true)
	if app == termWT {
		cmd := exec.Command("wt.exe", append([]string{"-w", "0", "new-tab", exe}, args...)...)
		cmd.Env = envWithout("RT_SESSION")
		if err = cmd.Start(); err == nil {
			go func() { _ = cmd.Wait() }()
		}
	} else {
		err = openConsole(exe, args, dir)
	}
	if err != nil {
		os.Remove(ticket)
		return err
	}
	for i := 0; i < 80; i++ {
		time.Sleep(100 * time.Millisecond)
		if _, err := os.Stat(ticket); os.IsNotExist(err) {
			return nil
		}
	}
	if os.Remove(ticket) != nil {
		return nil // claimed at the last moment
	}
	return errors.New("no window appeared")
}

// openConsole can't use os/exec: it always passes std handles, and the new
// console's own are wanted.
func openConsole(exe string, args []string, dir string) error {
	line, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(append([]string{exe}, args...)))
	if err != nil {
		return err
	}
	dirp, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	block, err := envBlock(envWithout("RT_SESSION"))
	if err != nil {
		return err
	}
	si := windows.StartupInfo{}
	si.Cb = uint32(unsafe.Sizeof(si))
	var pi windows.ProcessInformation
	if err := windows.CreateProcess(nil, line, nil, nil, false,
		windows.CREATE_NEW_CONSOLE|windows.CREATE_UNICODE_ENVIRONMENT, &block[0], dirp, &si, &pi); err != nil {
		return err
	}
	windows.CloseHandle(pi.Thread)
	windows.CloseHandle(pi.Process)
	return nil
}

func openFailedText(app string, _ error) string {
	return "Started in the background (couldn't open " + appName(app) + ")"
}

func backgroundCommand(exe, dir, command string) (path string, args, env []string) {
	return exe, openArgs(dir, command, "", false), envWithout("RT_SESSION")
}

// runOpen is the first process in a window opened from the phone.
func runOpen(args []string) int {
	req, err := parseOpen(args)
	if err == nil {
		err = os.Chdir(req.Dir)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "rt: %v\n", err)
		return 2
	}
	if req.Ticket != "" && os.Remove(req.Ticket) != nil {
		return 0 // the daemon gave up on this window and opened another
	}
	os.Unsetenv("RT_SESSION")
	os.Setenv("RT_SPAWN", "1") // tells an auto-mirroring $PROFILE to stay out of it
	os.Setenv("RT_DIR", req.RTDir)
	if req.Command == "" {
		return runWrapper(nil)
	}
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintf(os.Stderr, "rt: %v\n", err)
		return 1
	}
	// cmd.exe interprets the line, so && and quotes work.
	cmd := exec.Command(cmdExe())
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `cmd.exe /d /s /c ""` + filepath.Clean(exe) + `" ` + req.Command + `"`}
	code := runAttached(cmd)
	if req.Keep {
		return execDirect(defaultShell())
	}
	return code
}

func parseOpen(args []string) (req openRequest, err error) {
	if len(args) != 1 {
		return req, errors.New("bad __open request")
	}
	b, err := hex.DecodeString(args[0])
	if err != nil {
		return req, err
	}
	return req, json.Unmarshal(b, &req)
}
