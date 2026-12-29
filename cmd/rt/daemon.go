package main

import (
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gorilla/websocket"
	"github.com/mdp/qrterminal/v3"
)

//go:embed all:webdist
var webdist embed.FS

// ringCap is how much recent output per session is replayed when a phone
// switches to that tab.
const ringCap = 256 * 1024

// osc 0/2 sets the terminal title; Claude Code and oh-my-zsh use it, so it
// makes a good tab label.
var titleRe = regexp.MustCompile(`\x1b\][02];([^\x07\x1b]*)(?:\x07|\x1b\\)`)

type sessionInfo struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Title   string `json:"title,omitempty"`
	Cwd     string `json:"cwd"`
	Cmd     string `json:"cmd"`
	Cols    int    `json:"cols"`
	Rows    int    `json:"rows"`
	Waiting bool   `json:"waiting"`
	Note    string `json:"note,omitempty"`
	Started int64  `json:"started"`
}

type session struct {
	sessionInfo
	buf         []byte
	toWrap      chan Msg
	closed      bool
	viewers     map[*client]bool
	remoteSized bool
}

// sendWrap must be called with daemon.mu held.
func (s *session) sendWrap(m Msg) {
	if s.closed {
		return
	}
	select {
	case s.toWrap <- m:
	default:
	}
}

type client struct {
	send     chan []byte
	closed   bool
	attached string
}

// enqueue must be called with daemon.mu held. A phone that can't keep up is
// dropped; it reconnects and gets a fresh replay.
func (c *client) enqueue(b []byte) {
	if c.closed {
		return
	}
	select {
	case c.send <- b:
	default:
		c.closed = true
		close(c.send)
	}
}

// wsOut is a daemon -> phone message.
type wsOut struct {
	T        string        `json:"t"`
	ID       string        `json:"id,omitempty"`
	D        []byte        `json:"d,omitempty"`
	Text     string        `json:"text,omitempty"`
	OK       bool          `json:"ok,omitempty"`
	Sessions []sessionInfo `json:"sessions,omitempty"`
	Recent   []string      `json:"recent,omitempty"`
}

type daemon struct {
	mu       sync.Mutex
	token    string
	terminal string
	sessions map[string]*session
	clients  map[*client]bool
	recent   []string
	quit     chan struct{}
}

const maxRecent = 8

func recentPath() string { return filepath.Join(rtDir(), "recent.json") }

func loadRecent() []string {
	var r []string
	if b, err := os.ReadFile(recentPath()); err == nil {
		_ = json.Unmarshal(b, &r)
	}
	return r
}

// addRecentLocked remembers dir for the phone's folder picker. d.mu must be held.
func (d *daemon) addRecentLocked(dir string) {
	if dir == "" {
		return
	}
	r := []string{dir}
	for _, x := range d.recent {
		if x != dir && len(r) < maxRecent {
			r = append(r, x)
		}
	}
	d.recent = r
	_ = os.WriteFile(recentPath(), mustJSON(r), 0o600)
}

func runDaemon(args []string) int {
	fset := flag.NewFlagSet("daemon", flag.ContinueOnError)
	port := fset.Int("port", 7681, "port for the phone UI")
	addr := fset.String("addr", os.Getenv("RT_ADDR"), "listen on this address instead of Tailscale-only (e.g. :7681 for every network; less safe)")
	terminal := fset.String("terminal", envOr("RT_TERMINAL", termAuto), "where phone-started terminals open: "+termChoices)
	if err := fset.Parse(args); err != nil {
		return 2
	}
	if *terminal != termAuto && *terminal != termBackground && !validTerminal(*terminal) {
		fmt.Fprintf(os.Stderr, "rt: unknown --terminal %q (use %s)\n", *terminal, termChoices)
		return 2
	}
	if err := ensureDir(); err != nil {
		log.Print(err)
		return 1
	}
	// One daemon at a time, even if several wrappers try to start one at once.
	lock, err := os.OpenFile(filepath.Join(rtDir(), "daemon.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		log.Print(err)
		return 1
	}
	defer lock.Close()
	if lockFile(lock) != nil {
		fmt.Println("rt daemon is already running")
		return runURL()
	}
	_ = os.Remove(sockPath())
	ln, err := net.Listen("unix", sockPath())
	if err != nil {
		log.Print(err)
		return 1
	}
	_ = os.Chmod(sockPath(), 0o600)

	token, err := loadToken()
	if err != nil {
		log.Print(err)
		return 1
	}
	d := &daemon{
		token: token, terminal: *terminal, recent: loadRecent(),
		sessions: map[string]*session{}, clients: map[*client]bool{},
		quit: make(chan struct{}, 1),
	}
	go d.acceptWrappers(ln)

	ui, err := fs.Sub(webdist, "webdist")
	if err != nil {
		log.Print(err)
		return 1
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", d.handleWS)
	mux.Handle("/", http.FileServer(http.FS(ui)))

	var handler http.Handler = mux
	listenAddr := net.JoinHostPort("127.0.0.1", strconv.Itoa(*port))
	if *addr != "" {
		listenAddr = *addr
		host, p, err := net.SplitHostPort(*addr)
		if err != nil {
			log.Print(err)
			return 2
		}
		writeURLs(phoneURLs(host, p, token))
		printURLs(readURLs())
	} else {
		// Default: only this laptop and your Tailscale devices can connect.
		handler = tailnetOnly(mux)
		writeURLs(nil)
		go serveTailnet(handler, *port, token)
	}
	srv := &http.Server{Addr: listenAddr, Handler: handler, ReadHeaderTimeout: 10 * time.Second}

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		select {
		case <-sig:
		case <-d.quit:
		}
		ln.Close()
		_ = os.Remove(sockPath())
		_ = srv.Close()
	}()

	log.Printf("rt daemon listening on %s", listenAddr)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Print(err)
		ln.Close()
		_ = os.Remove(sockPath())
		return 1
	}
	return 0
}

var (
	tailnet4 = mustCIDR("100.64.0.0/10")
	tailnet6 = mustCIDR("fd7a:115c:a1e0::/48")
)

func mustCIDR(s string) *net.IPNet {
	_, n, err := net.ParseCIDR(s)
	if err != nil {
		panic(err)
	}
	return n
}

// tailscaleIP returns this machine's Tailscale IPv4, or nil if Tailscale isn't
// connected. It checks the interface type too, because some ISPs and hotspots
// also hand out 100.64.0.0/10 addresses on Wi-Fi.
func tailscaleIP() net.IP {
	ifaces, _ := net.Interfaces()
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || !tailscaleIface(ifc.Name) {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && ipn.IP.To4() != nil && tailnet4.Contains(ipn.IP) {
				return ipn.IP
			}
		}
	}
	return nil
}

// tailscaleIface: utunN on macOS, tailscale0 on Linux, "Tailscale" on Windows.
func tailscaleIface(name string) bool {
	return strings.HasPrefix(name, "utun") || strings.HasPrefix(strings.ToLower(name), "tailscale")
}

// tailnetOnly rejects anything that isn't from this laptop or a Tailscale peer.
func tailnetOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		ip := net.ParseIP(host)
		if ip == nil || !(ip.IsLoopback() || tailnet4.Contains(ip) || tailnet6.Contains(ip)) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// serveTailnet listens on the Tailscale IP only, waiting for Tailscale to
// connect and re-binding if the IP changes.
func serveTailnet(handler http.Handler, port int, token string) {
	var bound string
	var srv *http.Server
	failed := make(chan struct{}, 1)
	waiting := false
	for {
		ip := tailscaleIP()
		switch {
		case ip == nil && srv == nil && !waiting:
			waiting = true
			log.Print("waiting for Tailscale to connect; phone access starts automatically")
		case ip != nil && (srv == nil || ip.String() != bound):
			if srv != nil {
				_ = srv.Close()
				srv = nil
			}
			addr := net.JoinHostPort(ip.String(), strconv.Itoa(port))
			l, err := net.Listen("tcp", addr)
			if err != nil {
				log.Printf("listen %s: %v", addr, err)
				break
			}
			waiting = false
			bound = ip.String()
			srv = &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
			go func(s *http.Server) {
				if err := s.Serve(l); err != nil && !errors.Is(err, http.ErrServerClosed) {
					log.Printf("tailscale listener: %v", err)
					select {
					case failed <- struct{}{}:
					default:
					}
				}
			}(srv)
			writeURLs([]string{fmt.Sprintf("http://%s/#token=%s", addr, token)})
			log.Printf("phone access on Tailscale at %s", addr)
			printURLs(readURLs())
		}
		select {
		case <-time.After(5 * time.Second):
		case <-failed:
			srv = nil
		}
	}
}

func loadToken() (string, error) {
	if b, err := os.ReadFile(tokenPath()); err == nil && len(strings.TrimSpace(string(b))) >= 32 {
		return strings.TrimSpace(string(b)), nil
	}
	t := randHex(16)
	return t, os.WriteFile(tokenPath(), []byte(t+"\n"), 0o600)
}

// phoneURLs is used with an explicit --addr: the given host, or every IPv4
// address when the host is empty.
func phoneURLs(host, port, token string) []string {
	if host != "" && host != "0.0.0.0" {
		return []string{fmt.Sprintf("http://%s/#token=%s", net.JoinHostPort(host, port), token)}
	}
	var urls []string
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok && !ipn.IP.IsLoopback() && ipn.IP.To4() != nil {
			urls = append(urls, fmt.Sprintf("http://%s:%s/#token=%s", ipn.IP, port, token))
		}
	}
	return urls
}

func writeURLs(urls []string) {
	_ = os.WriteFile(urlPath(), []byte(strings.Join(urls, "\n")), 0o600)
}

func readURLs() []string {
	b, _ := os.ReadFile(urlPath())
	return strings.Fields(string(b))
}

func printURLs(urls []string) {
	if len(urls) == 0 {
		return
	}
	fmt.Println("Open on your phone:")
	for _, u := range urls {
		fmt.Println("  " + u)
	}
	qrterminal.GenerateHalfBlock(urls[0], qrterminal.L, os.Stdout)
}

func runURL() int {
	if c, err := net.DialTimeout("unix", sockPath(), 300*time.Millisecond); err != nil {
		fmt.Fprintln(os.Stderr, "rt: daemon isn't running; start it with `rt daemon` or by running `rt`")
		return 1
	} else {
		c.Close()
	}
	urls := readURLs()
	if len(urls) == 0 {
		fmt.Fprintln(os.Stderr, "rt: Tailscale isn't connected on this laptop yet. Open Tailscale and sign in,")
		fmt.Fprintln(os.Stderr, "    make sure your phone is signed in to the same account, then run `rt url` again.")
		return 1
	}
	printURLs(urls)
	return 0
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

// sessionsLocked must be called with d.mu held.
func (d *daemon) sessionsLocked() []byte {
	list := make([]sessionInfo, 0, len(d.sessions))
	for _, s := range d.sessions {
		list = append(list, s.sessionInfo)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Started < list[j].Started })
	return mustJSON(wsOut{T: "sessions", Sessions: list, Recent: d.recent})
}

func (d *daemon) broadcastSessionsLocked() {
	b := d.sessionsLocked()
	for c := range d.clients {
		c.enqueue(b)
	}
}

func (d *daemon) acceptWrappers(ln net.Listener) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go d.handleWrapper(c)
	}
}

func (d *daemon) handleWrapper(c net.Conn) {
	defer c.Close()
	dec := json.NewDecoder(c)
	var hello Msg
	if dec.Decode(&hello) != nil {
		return
	}
	switch hello.T {
	case "notify":
		d.notify(hello.ID, hello.Text)
		return
	case "stop":
		select {
		case d.quit <- struct{}{}:
		default:
		}
		return
	case "spawn":
		res := Msg{T: "spawn_result"}
		if text, err := d.spawn(hello.Cwd, hello.Cmd); err != nil {
			res.Text, res.Code = err.Error(), 1
		} else {
			res.Text = text
		}
		_ = json.NewEncoder(c).Encode(res)
		return
	case "hello":
	default:
		return
	}

	s := &session{
		sessionInfo: sessionInfo{
			ID: hello.ID, Name: hello.Name, Cwd: hello.Cwd, Cmd: hello.Cmd,
			Cols: hello.Cols, Rows: hello.Rows, Started: time.Now().UnixMilli(),
		},
		toWrap:  make(chan Msg, 256),
		viewers: map[*client]bool{},
	}
	d.mu.Lock()
	d.sessions[s.ID] = s
	d.addRecentLocked(s.Cwd)
	d.broadcastSessionsLocked()
	d.mu.Unlock()
	log.Printf("session %s started: %s (%s)", s.ID, s.Cmd, s.Cwd)

	go func() {
		enc := json.NewEncoder(c)
		for m := range s.toWrap {
			if enc.Encode(m) != nil {
				return
			}
		}
	}()

loop:
	for {
		var m Msg
		if dec.Decode(&m) != nil {
			break
		}
		switch m.T {
		case "out":
			d.output(s, m.D)
		case "size":
			d.mu.Lock()
			s.Cols, s.Rows = m.Cols, m.Rows
			d.broadcastSessionsLocked()
			d.mu.Unlock()
		case "activity":
			d.setWaiting(s.ID, false, "")
		case "exit":
			break loop
		}
	}

	d.mu.Lock()
	delete(d.sessions, s.ID)
	s.closed = true
	close(s.toWrap)
	for v := range s.viewers {
		v.attached = ""
	}
	d.broadcastSessionsLocked()
	d.mu.Unlock()
	log.Printf("session %s ended", s.ID)
}

func (d *daemon) output(s *session, data []byte) {
	d.mu.Lock()
	defer d.mu.Unlock()
	s.buf = append(s.buf, data...)
	if len(s.buf) > 2*ringCap {
		s.buf = append([]byte(nil), s.buf[len(s.buf)-ringCap:]...)
	}
	if m := titleRe.FindAllSubmatch(data, -1); len(m) > 0 {
		if t := strings.TrimSpace(string(m[len(m)-1][1])); t != s.Title {
			s.Title = t
			d.broadcastSessionsLocked()
		}
	}
	if len(s.viewers) == 0 {
		return
	}
	b := mustJSON(wsOut{T: "out", ID: s.ID, D: data})
	for c := range s.viewers {
		c.enqueue(b)
	}
}

func (d *daemon) setWaiting(id string, waiting bool, note string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	s := d.sessions[id]
	if s == nil || (s.Waiting == waiting && s.Note == note) {
		return
	}
	s.Waiting, s.Note = waiting, note
	d.broadcastSessionsLocked()
}

func (d *daemon) notify(id, text string) {
	d.setWaiting(id, true, text)
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sessions[id] == nil {
		return
	}
	b := mustJSON(wsOut{T: "notify", ID: id, Text: text})
	for c := range d.clients {
		c.enqueue(b)
	}
}

var upgrader = websocket.Upgrader{
	// Access is gated by the token, so any origin (e.g. the Vite dev server) is fine.
	CheckOrigin: func(*http.Request) bool { return true },
}

func (d *daemon) handleWS(w http.ResponseWriter, r *http.Request) {
	tok := r.URL.Query().Get("token")
	if subtle.ConstantTimeCompare([]byte(tok), []byte(d.token)) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	c := &client{send: make(chan []byte, 512)}
	d.mu.Lock()
	d.clients[c] = true
	c.enqueue(d.sessionsLocked())
	d.mu.Unlock()
	log.Printf("phone connected from %s", r.RemoteAddr)

	go func() {
		defer ws.Close()
		ping := time.NewTicker(30 * time.Second)
		defer ping.Stop()
		for {
			select {
			case b, ok := <-c.send:
				if !ok {
					return
				}
				_ = ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
				if ws.WriteMessage(websocket.TextMessage, b) != nil {
					return
				}
			case <-ping.C:
				_ = ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
				if ws.WriteMessage(websocket.PingMessage, nil) != nil {
					return
				}
			}
		}
	}()

	const idle = 75 * time.Second
	ws.SetReadLimit(64 * 1024)
	_ = ws.SetReadDeadline(time.Now().Add(idle))
	ws.SetPongHandler(func(string) error { return ws.SetReadDeadline(time.Now().Add(idle)) })
	for {
		var m Msg
		if ws.ReadJSON(&m) != nil {
			break
		}
		_ = ws.SetReadDeadline(time.Now().Add(idle))
		switch m.T {
		case "attach":
			d.attach(c, m.ID)
		case "in":
			d.input(m.ID, m.Text)
		case "resize":
			d.resize(m.ID, m.Cols, m.Rows)
		case "unfit":
			d.unfit(m.ID)
		case "spawn":
			go d.spawnFor(c, m.Cwd, m.Cmd)
		}
	}

	d.mu.Lock()
	d.detachLocked(c)
	delete(d.clients, c)
	if !c.closed {
		c.closed = true
		close(c.send)
	}
	d.mu.Unlock()
	log.Printf("phone disconnected from %s", r.RemoteAddr)
}

func (d *daemon) attach(c *client, id string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.detachLocked(c)
	s := d.sessions[id]
	if s == nil {
		return
	}
	c.attached = id
	s.viewers[c] = true
	replay := s.buf
	if len(replay) > ringCap {
		replay = replay[len(replay)-ringCap:]
	}
	c.enqueue(mustJSON(wsOut{T: "replay", ID: id, D: replay}))
}

// detachLocked hands the PTY size back to the laptop once no phone is viewing.
func (d *daemon) detachLocked(c *client) {
	s := d.sessions[c.attached]
	c.attached = ""
	if s == nil {
		return
	}
	delete(s.viewers, c)
	if len(s.viewers) == 0 && s.remoteSized {
		s.remoteSized = false
		s.sendWrap(Msg{T: "resize_reset"})
	}
}

func (d *daemon) input(id, text string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	s := d.sessions[id]
	if s == nil || text == "" {
		return
	}
	s.sendWrap(Msg{T: "in", D: []byte(text)})
	if s.Waiting {
		s.Waiting, s.Note = false, ""
		d.broadcastSessionsLocked()
	}
}

func (d *daemon) resize(id string, cols, rows int) {
	if cols < 10 || rows < 5 || cols > 500 || rows > 300 {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if s := d.sessions[id]; s != nil {
		s.remoteSized = true
		s.sendWrap(Msg{T: "resize", Cols: cols, Rows: rows})
	}
}

func (d *daemon) unfit(id string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if s := d.sessions[id]; s != nil && s.remoteSized {
		s.remoteSized = false
		s.sendWrap(Msg{T: "resize_reset"})
	}
}

// spawnFor handles a phone's "+" request and reports back to that phone.
func (d *daemon) spawnFor(c *client, dir, command string) {
	res := wsOut{T: "spawn_result"}
	if text, err := d.spawn(dir, command); err != nil {
		res.Text = err.Error()
	} else {
		res.Text, res.OK = text, true
	}
	d.mu.Lock()
	c.enqueue(mustJSON(res))
	d.mu.Unlock()
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
