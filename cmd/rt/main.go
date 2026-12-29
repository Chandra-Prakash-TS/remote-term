// rt mirrors terminal sessions to your phone.
//
//	rt [command...]   run command (default: your shell) in a mirrored terminal
//	rt daemon         run the hub that phones connect to (auto-started by rt)
//	rt new [cmd...]   open a new mirrored terminal window (like the phone's "+")
//	rt restart        restart the daemon (after an upgrade)
//	rt url            print the phone link + QR code
//	rt notify [text]  mark the current session as waiting for input (Claude Code hook)
package main

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
)

// Msg is the frame used on the unix socket (wrapper <-> daemon) and for
// phone -> daemon WebSocket messages. []byte fields travel as base64.
type Msg struct {
	T    string `json:"t"`
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
	Cwd  string `json:"cwd,omitempty"`
	Cmd  string `json:"cmd,omitempty"`
	Cols int    `json:"cols,omitempty"`
	Rows int    `json:"rows,omitempty"`
	D    []byte `json:"d,omitempty"`
	Text string `json:"text,omitempty"`
	Code int    `json:"code,omitempty"`
}

func main() {
	args := os.Args[1:]
	if len(args) > 0 {
		switch args[0] {
		case "daemon":
			os.Exit(runDaemon(args[1:]))
		case "url":
			os.Exit(runURL())
		case "new":
			os.Exit(runNew(args[1:]))
		case "restart":
			os.Exit(runRestart())
		case "__open":
			os.Exit(runOpen(args[1:]))
		case "notify":
			os.Exit(runNotify(args[1:]))
		case "help", "-h", "--help":
			fmt.Println("usage: rt [command...] | rt new [--dir DIR] [command...] | rt url | rt restart | rt notify [text]")
			fmt.Println("       rt daemon [--port 7681] [--terminal NAME] [--addr HOST:PORT]")
			fmt.Println("       NAME is " + termChoices)
			fmt.Println("use `rt -- <cmd>` to run a command named like a subcommand (daemon, new, url, restart, notify)")
			return
		case "--":
			args = args[1:]
		}
	}
	os.Exit(runWrapper(args))
}

// rtDir holds the socket, token and logs. Override with $RT_DIR (keep the
// path short: macOS caps unix socket paths at 104 bytes).
func rtDir() string {
	if d := os.Getenv("RT_DIR"); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".rt")
}

func sockPath() string  { return filepath.Join(rtDir(), "rt.sock") }
func urlPath() string   { return filepath.Join(rtDir(), "url") }
func tokenPath() string { return filepath.Join(rtDir(), "token") }

func ensureDir() error { return os.MkdirAll(rtDir(), 0o700) }

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
