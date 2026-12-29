package main

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// These tests run the real binary: a daemon, a laptop terminal (a PTY we
// hold) and a phone (a WebSocket client).

const (
	answer = "42000042" // what askShell prints; it never appears in the typed text
	wait   = 20 * time.Second
)

func onWindows(win, unix string) string {
	if runtime.GOOS == "windows" {
		return win
	}
	return unix
}

var (
	shell    = onWindows("cmd", "sh")
	askShell = onWindows("set /a 42*1000001", "echo $((42*1000001))")
	escapes  = regexp.MustCompile(`\x1b(\[[0-9;?]*[ -/]*[@-~]|\][^\x07\x1b]*(\x07|\x1b\\)|[=>()][A-Z0-9]?)`)
)

// screen collects terminal output.
type screenBuf struct {
	mu  sync.Mutex
	raw []byte
}

func (s *screenBuf) add(b []byte) { s.mu.Lock(); s.raw = append(s.raw, b...); s.mu.Unlock() }
func (s *screenBuf) clear()       { s.mu.Lock(); s.raw = nil; s.mu.Unlock() }
func (s *screenBuf) bytes() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]byte(nil), s.raw...)
}
func (s *screenBuf) text() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return escapes.ReplaceAllString(string(s.raw), "")
}

func eventually(t *testing.T, what string, ok func() bool, detail func() string) {
	t.Helper()
	for end := time.Now().Add(wait); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s\n%s", what, detail())
}

var rtBinary string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "rtbin")
	if err != nil {
		panic(err)
	}
	rtBinary = filepath.Join(dir, onWindows("rt.exe", "rt"))
	if out, err := exec.Command("go", "build", "-o", rtBinary, ".").CombinedOutput(); err != nil {
		fmt.Printf("build: %v\n%s", err, out)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

type env struct {
	t             *testing.T
	exe, dir, url string
	env           []string
}

func newEnv(t *testing.T, terminal string) *env {
	t.Helper()
	// Not t.TempDir: unix socket paths must stay short.
	dir, err := os.MkdirTemp(onWindows("", "/tmp"), "rt")
	if err != nil {
		t.Fatal(err)
	}
	if dir, err = filepath.EvalSymlinks(dir); err != nil { // /tmp on macOS
		t.Fatal(err)
	}
	e := &env{t: t, dir: dir, exe: rtBinary}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	for _, v := range envWithout("RT_SESSION") {
		if !strings.HasPrefix(v, "RT_") {
			e.env = append(e.env, v)
		}
	}
	e.env = append(e.env, "RT_DIR="+dir, "RT_ADDR="+addr, "RT_TERMINAL="+terminal)
	t.Cleanup(func() {
		if c, err := net.Dial("unix", filepath.Join(dir, "rt.sock")); err == nil {
			_, _ = c.Write([]byte(`{"t":"stop"}`))
			c.Close()
		}
		if t.Failed() {
			t.Logf("daemon.log:\n%s", e.log())
		}
		time.Sleep(300 * time.Millisecond)
		os.RemoveAll(dir)
	})
	e.rt("restart") // starts it
	token, err := os.ReadFile(filepath.Join(dir, "token"))
	if err != nil {
		t.Fatalf("%v\n%s", err, e.log())
	}
	e.url = fmt.Sprintf("ws://%s/ws?token=%s", addr, strings.TrimSpace(string(token)))
	return e
}

func (e *env) log() string {
	b, _ := os.ReadFile(filepath.Join(e.dir, "daemon.log"))
	return string(b)
}

func (e *env) rt(args ...string) {
	e.t.Helper()
	cmd := exec.Command(e.exe, args...)
	cmd.Env = e.env
	if out, err := cmd.CombinedOutput(); err != nil {
		e.t.Fatalf("rt %v: %v\n%s\n%s", args, err, out, e.log())
	}
}

// laptop runs rt in a terminal, as if typed there.
type laptop struct {
	*ptyProc
	screen screenBuf
	exit   chan int
}

func (e *env) laptop(args ...string) *laptop {
	e.t.Helper()
	p, err := startPTY(e.exe, args, e.dir, e.env, winsize{Cols: 100, Rows: 30})
	if err != nil {
		e.t.Fatal(err)
	}
	l := &laptop{ptyProc: p, exit: make(chan int, 1)}
	go func() {
		b := make([]byte, 8192)
		for {
			n, err := p.Read(b)
			l.screen.add(b[:n])
			if err != nil {
				return
			}
		}
	}()
	go func() {
		code := p.Wait()
		time.Sleep(200 * time.Millisecond)
		p.Hangup()
		l.exit <- code
	}()
	return l
}

type phone struct {
	t        *testing.T
	ws       *websocket.Conn
	screen   screenBuf
	mu       sync.Mutex
	sessions []sessionInfo
	spawned  string
}

func (e *env) phone() *phone {
	e.t.Helper()
	var ws *websocket.Conn
	eventually(e.t, "the daemon", func() (ok bool) {
		var err error
		ws, _, err = websocket.DefaultDialer.Dial(e.url, nil)
		return err == nil
	}, e.log)
	p := &phone{t: e.t, ws: ws}
	e.t.Cleanup(func() { ws.Close() })
	go func() {
		for {
			var m wsOut
			if ws.ReadJSON(&m) != nil {
				return
			}
			switch m.T {
			case "sessions":
				p.mu.Lock()
				p.sessions = m.Sessions
				p.mu.Unlock()
			case "replay", "out":
				p.screen.add(m.D)
			case "spawn_result":
				p.mu.Lock()
				p.spawned = fmt.Sprint(m.OK, " ", m.Text)
				p.mu.Unlock()
			}
		}
	}()
	return p
}

func (p *phone) send(m Msg) {
	p.t.Helper()
	if err := p.ws.WriteJSON(m); err != nil {
		p.t.Fatal(err)
	}
}

func (p *phone) result() string { p.mu.Lock(); defer p.mu.Unlock(); return p.spawned }

// session waits for the only session to exist and satisfy ok.
func (p *phone) session(what string, ok func(sessionInfo) bool) sessionInfo {
	p.t.Helper()
	var s sessionInfo
	eventually(p.t, what, func() bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		if len(p.sessions) != 1 {
			return false
		}
		s = p.sessions[0]
		return ok(s)
	}, func() string { return fmt.Sprintf("sessions: %+v\nspawn: %q", p.sessions, p.spawned) })
	return s
}

func (p *phone) sees(text string) {
	p.t.Helper()
	eventually(p.t, fmt.Sprintf("%q on the phone", text), func() bool { return strings.Contains(p.screen.text(), text) },
		func() string { return fmt.Sprintf("phone: %q", p.screen.text()) })
}

// typeLine sends text and Enter separately, like the phone's Send box.
func (p *phone) typeLine(id, text string) {
	p.send(Msg{T: "in", ID: id, Text: text})
	time.Sleep(60 * time.Millisecond)
	p.send(Msg{T: "in", ID: id, Text: "\r"})
}

func any1(sessionInfo) bool { return true }

func TestMirroredTerminal(t *testing.T) {
	t.Parallel()
	e := newEnv(t, "background")
	l := e.laptop(shell)
	p := e.phone()
	s := p.session("session", any1)
	if s.Cols != 100 || s.Rows != 30 || s.Cmd != shell {
		t.Errorf("unexpected session %+v", s)
	}
	p.send(Msg{T: "attach", ID: s.ID})
	time.Sleep(time.Second)

	p.typeLine(s.ID, askShell)
	p.sees(answer)
	eventually(t, "the output on the laptop", func() bool { return strings.Contains(l.screen.text(), answer) }, l.screen.text)

	p.screen.clear()
	_, _ = l.Write([]byte(askShell + "\r"))
	p.sees(answer)

	// Fit to phone, then hand the size back.
	p.send(Msg{T: "resize", ID: s.ID, Cols: 50, Rows: 20})
	p.session("phone size", func(s sessionInfo) bool { return s.Cols == 50 && s.Rows == 20 })
	time.Sleep(300 * time.Millisecond)
	p.screen.clear()
	p.typeLine(s.ID, onWindows("mode con", "stty size"))
	if runtime.GOOS == "windows" {
		eventually(t, "50 columns", func() bool { return regexp.MustCompile(`:\s+50\b`).MatchString(p.screen.text()) }, p.screen.text)
	} else {
		p.sees("20 50")
	}
	p.send(Msg{T: "unfit", ID: s.ID})
	p.session("laptop size", func(s sessionInfo) bool { return s.Cols == 100 && s.Rows == 30 })
	if raw := l.screen.bytes(); resizeSeq.Match(raw) {
		t.Errorf("the laptop's window was told to resize: %q", raw)
	}

	// Resizing the laptop's window.
	_ = l.Resize(winsize{Cols: 110, Rows: 33})
	p.session("new laptop size", func(s sessionInfo) bool { return s.Cols == 110 && s.Rows == 33 })

	// ^C interrupts.
	p.typeLine(s.ID, onWindows("ping -n 60 127.0.0.1", "sleep 60"))
	time.Sleep(1500 * time.Millisecond)
	p.send(Msg{T: "in", ID: s.ID, Text: "\x03"})
	time.Sleep(500 * time.Millisecond)
	p.screen.clear()
	p.typeLine(s.ID, askShell)
	p.sees(answer)

	// The Claude Code hook.
	p.typeLine(s.ID, `"`+e.exe+`" notify pick one`)
	p.session("waiting badge", func(s sessionInfo) bool { return s.Waiting && s.Note == "pick one" })
	_, _ = l.Write([]byte("\r"))
	time.Sleep(2100 * time.Millisecond) // activity is throttled
	_, _ = l.Write([]byte("\r"))
	p.session("badge cleared", func(s sessionInfo) bool { return !s.Waiting })

	// The session survives a daemon restart.
	e.rt("restart")
	p = e.phone()
	if got := p.session("session after restart", any1); got.ID != s.ID {
		t.Errorf("got session %s, want %s", got.ID, s.ID)
	}
	p.send(Msg{T: "attach", ID: s.ID})
	p.typeLine(s.ID, askShell)
	p.sees(answer)

	p.typeLine(s.ID, "exit 7")
	select {
	case code := <-l.exit:
		if code != 7 {
			t.Errorf("exit code %d, want 7", code)
		}
	case <-time.After(wait):
		t.Fatal("rt didn't exit")
	}
}

// Everything a quick command prints must make it to the laptop's screen.
func TestQuickCommand(t *testing.T) {
	t.Parallel()
	e := newEnv(t, "background")
	args := []string{"sh", "-c", "echo 'a  b'; " + askShell}
	if runtime.GOOS == "windows" {
		// Like an npm-installed tool: a .cmd shim, in a folder with a space.
		shim := filepath.Join(e.dir, "my tools", "hi.cmd")
		_ = os.Mkdir(filepath.Dir(shim), 0o700)
		if err := os.WriteFile(shim, []byte("@echo off\r\necho %~1\r\nset /a n=42*1000001\r\necho %n%\r\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		args = []string{shim, "a  b"}
	}
	l := e.laptop(args...)
	select {
	case code := <-l.exit:
		if code != 0 {
			t.Errorf("exit code %d", code)
		}
	case <-time.After(wait):
		t.Fatal("rt didn't exit")
	}
	eventually(t, "the output", func() bool {
		return strings.Contains(l.screen.text(), answer) && strings.Contains(l.screen.text(), "a  b")
	}, l.screen.text)
}

func testSpawn(t *testing.T, terminal, want string) {
	t.Parallel()
	e := newEnv(t, terminal)
	dir := filepath.Join(e.dir, "it's a project")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, cmd string }{
		{"command", onWindows(`cmd /d /k "`+askShell+` && echo ."`, `sh -c '`+askShell+`; exec sh'`)},
		{"shell", ""},
	} {
		p := e.phone()
		p.send(Msg{T: "spawn", Cwd: dir, Cmd: c.cmd})
		s := p.session("spawned "+c.name, func(s sessionInfo) bool { return s.Cwd == dir })
		eventually(t, "spawn result", func() bool { return strings.HasPrefix(p.result(), "true "+want) }, p.result)
		t.Logf("%s: %s", c.name, p.result())
		p.send(Msg{T: "attach", ID: s.ID})
		if c.cmd != "" {
			p.sees(answer)
			p.screen.clear()
		}
		time.Sleep(2 * time.Second) // let the shell start
		p.typeLine(s.ID, onWindows("echo 4200^0042", "")+onWindows("", askShell))
		if runtime.GOOS != "windows" || c.cmd != "" {
			p.sees(answer)
		} else { // PowerShell
			p.typeLine(s.ID, "42*1000001")
			p.sees(answer)
		}
		p.typeLine(s.ID, "exit")
		eventually(t, "the session to end", func() bool {
			p.mu.Lock()
			defer p.mu.Unlock()
			return len(p.sessions) == 0
		}, p.screen.text)
		p.ws.Close()
	}
}

func TestSpawnBackground(t *testing.T) { testSpawn(t, "background", "Started in the background") }

// Opens real windows, so only on request (CI): RT_E2E_WINDOW=xterm go test ./...
func TestSpawnWindow(t *testing.T) {
	apps := os.Getenv("RT_E2E_WINDOW")
	if apps == "" {
		t.Skip("RT_E2E_WINDOW not set")
	}
	for _, app := range strings.Split(apps, ",") {
		t.Run(app, func(t *testing.T) { testSpawn(t, app, "Opened in ") })
	}
}
