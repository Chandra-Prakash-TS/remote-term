package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/term"
)

// link is one connection to the daemon. Sends never block: the local
// terminal must stay responsive even if the daemon is slow or gone.
type link struct {
	mu     sync.Mutex
	closed bool
	out    chan Msg
	done   chan struct{}
}

// newLink starts the read/write loops; down is closed when the connection drops.
func newLink(c net.Conn, onMsg func(Msg), down chan struct{}) *link {
	l := &link{out: make(chan Msg, 1024), done: make(chan struct{})}
	go func() {
		defer close(l.done)
		defer c.Close()
		enc := json.NewEncoder(c)
		for m := range l.out {
			if enc.Encode(m) != nil {
				return
			}
		}
	}()
	go func() {
		defer close(down)
		dec := json.NewDecoder(c)
		for {
			var m Msg
			if dec.Decode(&m) != nil {
				c.Close()
				return
			}
			onMsg(m)
		}
	}()
	return l
}

func (l *link) send(m Msg) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return
	}
	select {
	case l.out <- m:
	default:
	}
}

func (l *link) close() {
	if l == nil {
		return
	}
	l.mu.Lock()
	if !l.closed {
		l.closed = true
		close(l.out)
	}
	l.mu.Unlock()
	select {
	case <-l.done:
	case <-time.After(500 * time.Millisecond):
	}
}

// uplink keeps a session connected to the daemon, reconnecting (and starting
// the daemon if needed) when it goes away, e.g. after an upgrade.
type uplink struct {
	mu      sync.Mutex
	cur     *link
	stopped bool
}

func (u *uplink) send(m Msg) {
	u.mu.Lock()
	l := u.cur
	u.mu.Unlock()
	l.send(m)
}

func (u *uplink) stop() {
	u.mu.Lock()
	u.stopped = true
	l := u.cur
	u.cur = nil
	u.mu.Unlock()
	l.close()
}

// attach makes conn the current link and queues hello on it, so messages sent
// right after (even by a command that exits immediately) aren't dropped.
func (u *uplink) attach(conn net.Conn, hello func() Msg, onMsg func(Msg)) (*link, chan struct{}) {
	down := make(chan struct{})
	l := newLink(conn, onMsg, down)
	l.send(hello())
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.stopped {
		l.close()
		return nil, nil
	}
	u.cur = l
	return l, down
}

// run waits on the first link (if any), then keeps reconnecting until stop.
func (u *uplink) run(l *link, down chan struct{}, hello func() Msg, onMsg func(Msg), onDown func()) {
	for {
		if l != nil {
			<-down
			u.mu.Lock()
			if u.cur == l {
				u.cur = nil
			}
			u.mu.Unlock()
			l.close()
			onDown()
		}
		time.Sleep(2 * time.Second)
		u.mu.Lock()
		stopped := u.stopped
		u.mu.Unlock()
		if stopped {
			return
		}
		l, down = nil, nil
		if conn := dialDaemon(); conn != nil {
			l, down = u.attach(conn, hello, onMsg)
		}
	}
}

type winsize struct{ Cols, Rows int }

// sizer owns the PTY size. The local terminal sets it, unless a phone
// viewing in "fit" mode has taken it over.
type sizer struct {
	mu     sync.Mutex
	pty    *ptyProc
	local  winsize
	remote *winsize
	sent   winsize
	up     *uplink
}

func (s *sizer) setLocal(ws winsize) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.local = ws
	s.applyLocked()
}

func (s *sizer) setRemote(ws *winsize) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.remote = ws
	s.applyLocked()
}

func (s *sizer) current() winsize {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sent
}

func (s *sizer) applyLocked() {
	ws := s.local
	if s.remote != nil {
		ws = *s.remote
	}
	_ = s.pty.Resize(ws)
	if ws != s.sent {
		s.sent = ws
		s.up.send(Msg{T: "size", Cols: ws.Cols, Rows: ws.Rows})
	}
}

func localSize() winsize {
	c, r, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil || c <= 0 || r <= 0 {
		c, r = 80, 24
	}
	return winsize{Cols: c, Rows: r}
}

func runWrapper(args []string) int {
	if len(args) == 0 {
		args = defaultShell()
	}
	// Already inside a mirrored session (e.g. auto-wrap from .zshrc), or not
	// attached to a terminal: just run the command.
	if os.Getenv("RT_SESSION") != "" || !term.IsTerminal(int(os.Stdin.Fd())) {
		return execDirect(args)
	}

	path, err := exec.LookPath(args[0])
	if err != nil {
		fmt.Fprintf(os.Stderr, "rt: %v\n", err)
		return 127
	}
	id := randHex(4)
	up := &uplink{}
	sz := &sizer{local: localSize(), up: up}
	sz.sent = sz.local
	p, err := startPTY(path, args[1:], "", append(os.Environ(), "RT_SESSION="+id), sz.local)
	if err != nil {
		fmt.Fprintf(os.Stderr, "rt: %v\n", err)
		return 1
	}
	defer p.Close()
	sz.pty = p

	cwd, _ := os.Getwd()
	hello := func() Msg {
		ws := sz.current()
		return Msg{
			T: "hello", ID: id, Name: filepath.Base(cwd), Cwd: cwd,
			Cmd: strings.Join(args, " "), Cols: ws.Cols, Rows: ws.Rows,
		}
	}
	onMsg := func(m Msg) {
		switch m.T {
		case "in":
			_, _ = p.Write(m.D)
		case "resize":
			if m.Cols >= 10 && m.Rows >= 5 {
				sz.setRemote(&winsize{Cols: m.Cols, Rows: m.Rows})
			}
		case "resize_reset":
			sz.setRemote(nil)
		}
	}
	var first *link
	var firstDown chan struct{}
	if conn := dialDaemon(); conn != nil {
		first, firstDown = up.attach(conn, hello, onMsg)
	}
	go up.run(first, firstDown, hello, onMsg, func() { sz.setRemote(nil) })
	defer up.stop()

	if old, err := term.MakeRaw(int(os.Stdin.Fd())); err == nil {
		defer func() { _ = term.Restore(int(os.Stdin.Fd()), old) }()
	}

	defer prepareConsole()()
	watchSize(func() { sz.setLocal(localSize()) })

	// Local keyboard -> PTY. Typing locally also clears the "waiting" badge.
	go func() {
		buf := make([]byte, 4096)
		var lastActivity time.Time
		for {
			n, err := os.Stdin.Read(buf)
			if n == 0 && err == io.EOF && eofInput != "" {
				n, err = copy(buf, eofInput), nil
			}
			if n > 0 {
				_, _ = p.Write(buf[:n])
				if time.Since(lastActivity) > 2*time.Second {
					lastActivity = time.Now()
					up.send(Msg{T: "activity"})
				}
			}
			if err != nil {
				return
			}
		}
	}()

	// PTY -> local screen + daemon.
	outDone := make(chan struct{})
	var lastOut atomic.Int64
	go func() {
		defer close(outDone)
		buf := make([]byte, 32*1024)
		for {
			n, err := p.Read(buf)
			if n > 0 {
				lastOut.Store(time.Now().UnixNano())
				_, _ = os.Stdout.Write(buf[:n])
				up.send(Msg{T: "out", D: append([]byte(nil), buf[:n]...)})
			}
			if err != nil {
				return
			}
		}
	}()

	code := p.Wait()
	// Let the reader catch up (until output has been quiet for 50ms, at most
	// 1s), then hang up so the reader sees EOF.
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); {
		if time.Since(time.Unix(0, lastOut.Load())) > 50*time.Millisecond {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	p.Hangup()
	select {
	case <-outDone:
	case <-time.After(300 * time.Millisecond):
	}
	up.send(Msg{T: "exit", Code: code})
	return code
}

// runNew asks the daemon to open a new mirrored terminal window, the same
// way the phone's "+" button does: rt new [--dir DIR] [command...]
func runNew(args []string) int {
	dir, _ := os.Getwd()
	if len(args) >= 2 && (args[0] == "--dir" || args[0] == "-C") {
		dir, args = args[1], args[2:]
	}
	c := dialDaemon()
	if c == nil {
		fmt.Fprintln(os.Stderr, "rt: couldn't reach or start the daemon")
		return 1
	}
	defer c.Close()
	if err := json.NewEncoder(c).Encode(Msg{T: "spawn", Cwd: dir, Cmd: joinArgs(args)}); err != nil {
		fmt.Fprintf(os.Stderr, "rt: %v\n", err)
		return 1
	}
	var res Msg
	if err := json.NewDecoder(c).Decode(&res); err != nil {
		fmt.Fprintf(os.Stderr, "rt: %v\n", err)
		return 1
	}
	if res.Code != 0 {
		fmt.Fprintf(os.Stderr, "rt: %s\n", res.Text)
		return res.Code
	}
	fmt.Println(res.Text)
	return 0
}

// joinArgs turns argv back into a shell command line. A single argument is
// passed through as-is, so `rt new "npm i && npm run dev"` works.
func joinArgs(args []string) string {
	if len(args) == 1 {
		return args[0]
	}
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = quoteUnlessPlain(a)
	}
	return strings.Join(quoted, " ")
}

func quoteUnlessPlain(a string) string {
	if a != "" && strings.Trim(a, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_./=:@+,") == "" {
		return a
	}
	return quoteArg(a)
}

// runRestart replaces the running daemon, e.g. after an upgrade. Sessions in
// terminal windows reconnect to the new one by themselves.
func runRestart() int {
	if c, err := net.DialTimeout("unix", sockPath(), 300*time.Millisecond); err == nil {
		_ = json.NewEncoder(c).Encode(Msg{T: "stop"})
		c.Close()
		for i := 0; ; i++ {
			time.Sleep(100 * time.Millisecond)
			c, err := net.DialTimeout("unix", sockPath(), 300*time.Millisecond)
			if err != nil {
				break
			}
			c.Close()
			if i == 30 {
				fmt.Fprintln(os.Stderr, "rt: the running daemon didn't stop (it may be an older version); end its process and try again")
				return 1
			}
		}
	}
	for i := 0; i < 3; i++ { // the old one may take a moment to let go of its lock
		if c := dialDaemon(); c != nil {
			c.Close()
			fmt.Println("rt daemon restarted")
			return 0
		}
	}
	fmt.Fprintln(os.Stderr, "rt: couldn't start the daemon; see "+filepath.Join(rtDir(), "daemon.log"))
	return 1
}

// dialDaemon connects to the daemon, starting it in the background if needed.
// Returns nil if it can't; the session then runs unmirrored.
func dialDaemon() net.Conn {
	if c, err := net.DialTimeout("unix", sockPath(), 300*time.Millisecond); err == nil {
		return c
	}
	if err := startDaemonBackground(); err != nil {
		return nil
	}
	for i := 0; i < 40; i++ {
		time.Sleep(50 * time.Millisecond)
		if c, err := net.DialTimeout("unix", sockPath(), 300*time.Millisecond); err == nil {
			return c
		}
	}
	return nil
}

func startDaemonBackground() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := ensureDir(); err != nil {
		return err
	}
	logf, err := os.OpenFile(filepath.Join(rtDir(), "daemon.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer logf.Close()
	cmd := exec.Command(exe, "daemon")
	cmd.Stdout, cmd.Stderr = logf, logf
	detachDaemon(cmd)
	cmd.Env = envWithout("RT_SESSION")
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func envWithout(key string) []string {
	var env []string
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, key+"=") {
			env = append(env, e)
		}
	}
	return env
}
