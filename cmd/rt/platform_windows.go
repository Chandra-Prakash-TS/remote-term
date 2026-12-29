package main

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ptyProc is a command running in its own pseudo console (ConPTY, Windows 10
// 1809 or later).
type ptyProc struct {
	in, out *os.File
	proc    windows.Handle
	mu      sync.Mutex
	pc      windows.Handle // 0 after Hangup
	filter  resizeFilter
}

var procSetConsoleCtrlHandler = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetConsoleCtrlHandler")

func startPTY(path string, args []string, dir string, env []string, ws winsize) (_ *ptyProc, err error) {
	var inR, inW, outR, outW, pc windows.Handle
	if err := windows.CreatePipe(&inR, &inW, nil, 0); err != nil {
		return nil, err
	}
	if err := windows.CreatePipe(&outR, &outW, nil, 0); err != nil {
		windows.CloseHandle(inR)
		windows.CloseHandle(inW)
		return nil, err
	}
	err = windows.CreatePseudoConsole(coord(ws), inR, outW, 0, &pc)
	windows.CloseHandle(inR)
	windows.CloseHandle(outW)
	p := &ptyProc{in: os.NewFile(uintptr(inW), "conpty-in"), out: os.NewFile(uintptr(outR), "conpty-out"), pc: pc}
	defer func() {
		if err != nil {
			p.Hangup()
			p.Close()
		}
	}()
	if err != nil {
		p.pc = 0
		return nil, fmt.Errorf("pseudo console (needs Windows 10 1809 or later): %w", err)
	}

	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return nil, err
	}
	defer attrs.Delete()
	// The attribute's value is the handle itself, not a pointer to it.
	if err = attrs.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, *(*unsafe.Pointer)(unsafe.Pointer(&pc)), unsafe.Sizeof(pc)); err != nil {
		return nil, err
	}
	si := windows.StartupInfoEx{ProcThreadAttributeList: attrs.List()}
	si.Cb = uint32(unsafe.Sizeof(si))
	// Empty std handles: otherwise the child gets ours when they're redirected,
	// instead of the pseudo console.
	si.Flags = windows.STARTF_USESTDHANDLES

	line, err := windows.UTF16PtrFromString(commandLine(path, args))
	if err != nil {
		return nil, err
	}
	var dirp *uint16
	if dir != "" {
		if dirp, err = windows.UTF16PtrFromString(dir); err != nil {
			return nil, err
		}
	}
	block, err := envBlock(env)
	if err != nil {
		return nil, err
	}
	// "Ignore Ctrl+C" is inherited; make sure the child doesn't start with it.
	_, _, _ = procSetConsoleCtrlHandler.Call(0, 0)
	var pi windows.ProcessInformation
	if err = windows.CreateProcess(nil, line, nil, nil, false,
		windows.EXTENDED_STARTUPINFO_PRESENT|windows.CREATE_UNICODE_ENVIRONMENT,
		&block[0], dirp, &si.StartupInfo, &pi); err != nil {
		return nil, err
	}
	windows.CloseHandle(pi.Thread)
	p.proc = pi.Process
	return p, nil
}

func coord(ws winsize) windows.Coord { return windows.Coord{X: int16(ws.Cols), Y: int16(ws.Rows)} }

func (p *ptyProc) Read(b []byte) (int, error) {
	n, err := p.out.Read(b[:len(b)-maxResizeSeq])
	return p.filter.apply(b, n), err
}

func (p *ptyProc) Write(b []byte) (int, error) { return p.in.Write(b) }

func (p *ptyProc) Resize(ws winsize) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pc == 0 {
		return os.ErrClosed
	}
	return windows.ResizePseudoConsole(p.pc, coord(ws))
}

func (p *ptyProc) Wait() int {
	if _, err := windows.WaitForSingleObject(p.proc, windows.INFINITE); err != nil {
		return 1
	}
	var code uint32
	if err := windows.GetExitCodeProcess(p.proc, &code); err != nil {
		return 1
	}
	return int(code)
}

// Hangup flushes the remaining output (someone must be reading it) and makes
// Read return EOF after it.
func (p *ptyProc) Hangup() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pc != 0 {
		windows.ClosePseudoConsole(p.pc)
		p.pc = 0
	}
}

func (p *ptyProc) Close() error {
	if p.proc != 0 {
		windows.CloseHandle(p.proc)
		p.proc = 0
	}
	p.in.Close()
	return p.out.Close()
}

// commandLine builds the CreateProcess command line. npm-installed tools
// (claude, npm, npx) are .cmd files, which have to go through cmd.exe.
func commandLine(path string, args []string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".cmd", ".bat":
		parts := []string{`"` + path + `"`}
		for _, a := range args {
			parts = append(parts, quoteUnlessPlain(a))
		}
		return cmdExe() + ` /d /s /c "` + strings.Join(parts, " ") + `"`
	}
	return windows.ComposeCommandLine(append([]string{path}, args...))
}

func cmdExe() string {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return "cmd.exe"
	}
	return filepath.Join(dir, "cmd.exe")
}

func envBlock(env []string) ([]uint16, error) {
	var block []uint16
	for _, e := range env {
		u, err := windows.UTF16FromString(e)
		if err != nil {
			return nil, err
		}
		block = append(block, u...)
	}
	return append(block, 0, 0), nil
}

// watchSize polls, because Windows has no resize signal.
func watchSize(changed func()) {
	go func() {
		last := localSize()
		for range time.Tick(250 * time.Millisecond) {
			if ws := localSize(); ws != last {
				last = ws
				changed()
			}
		}
	}()
}

// prepareConsole makes the local console understand escape sequences.
func prepareConsole() (restore func()) {
	h := windows.Handle(os.Stdout.Fd())
	var mode uint32
	if windows.GetConsoleMode(h, &mode) != nil {
		return func() {}
	}
	_ = windows.SetConsoleMode(h, mode|windows.ENABLE_PROCESSED_OUTPUT|
		windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING|windows.DISABLE_NEWLINE_AUTO_RETURN)
	return func() { _ = windows.SetConsoleMode(h, mode) }
}

// eofInput: Go reports Ctrl+Z on a Windows console as EOF, but the program
// inside should get the key.
const eofInput = "\x1a"

// execDirect runs args in this terminal, unmirrored. Windows has no exec().
func execDirect(args []string) int {
	path, err := exec.LookPath(args[0])
	if err != nil {
		fmt.Fprintf(os.Stderr, "rt: %v\n", err)
		return 127
	}
	return runAttached(exec.Command(path, args[1:]...))
}

func runAttached(cmd *exec.Cmd) int {
	// Ctrl+C goes to every process on the console; it's the child's to handle.
	signal.Notify(make(chan os.Signal, 1), os.Interrupt)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil && cmd.ProcessState == nil {
		fmt.Fprintf(os.Stderr, "rt: %v\n", err)
		return 126
	}
	return cmd.ProcessState.ExitCode()
}

// defaultShell is $SHELL when it's usable (Git Bash), else PowerShell.
func defaultShell() []string {
	if sh := os.Getenv("SHELL"); sh != "" {
		if _, err := exec.LookPath(sh); err == nil {
			return []string{sh}
		}
	}
	if _, err := exec.LookPath("pwsh"); err == nil {
		return []string{"pwsh", "-NoLogo"}
	}
	return []string{"powershell", "-NoLogo"}
}

// quoteArg quotes s for cmd.exe.
func quoteArg(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

func detachDaemon(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.DETACHED_PROCESS}
	// A process's working folder can't be deleted or renamed; don't pin the user's.
	cmd.Dir, _ = os.UserHomeDir()
}

func lockFile(f *os.File) error {
	return windows.LockFileEx(windows.Handle(f.Fd()),
		windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, new(windows.Overlapped))
}
