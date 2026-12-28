package main

import (
	"encoding/json"
	"net"
	"os"
	"strings"
	"time"

	"golang.org/x/term"
)

// runNotify flags the current session as waiting for input. Meant to be used
// as a Claude Code Notification hook, which passes {"message": ...} on stdin.
// It always exits 0 so it never interferes with the hook caller.
func runNotify(args []string) int {
	id := os.Getenv("RT_SESSION")
	if id == "" {
		return 0
	}
	text := strings.Join(args, " ")
	if text == "" && !term.IsTerminal(int(os.Stdin.Fd())) {
		var payload struct {
			Message string `json:"message"`
		}
		_ = json.NewDecoder(os.Stdin).Decode(&payload)
		text = payload.Message
	}
	if text == "" {
		text = "Needs your attention"
	}
	c, err := net.DialTimeout("unix", sockPath(), 300*time.Millisecond)
	if err != nil {
		return 0
	}
	defer c.Close()
	_ = json.NewEncoder(c).Encode(Msg{T: "notify", ID: id, Text: text})
	return 0
}
