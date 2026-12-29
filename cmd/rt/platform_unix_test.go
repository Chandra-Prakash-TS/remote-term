//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestJoinArgs(t *testing.T) {
	cases := []struct {
		in   []string
		want string
	}{
		{[]string{"claude"}, "claude"},
		{[]string{"npm i && npm run dev"}, "npm i && npm run dev"},
		{[]string{"npm", "run", "dev"}, "npm run dev"},
		{[]string{"sh", "-c", "echo hi; sleep 1"}, "sh -c 'echo hi; sleep 1'"},
		{[]string{"echo", "it's"}, `echo 'it'\''s'`},
	}
	for _, c := range cases {
		if got := joinArgs(c.in); got != c.want {
			t.Errorf("joinArgs(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestQuoting(t *testing.T) {
	if got := shQuote("/Users/me/my 'proj'"); got != `'/Users/me/my '\''proj'\'''` {
		t.Errorf("shQuote: %s", got)
	}
}

func TestProcessRunning(t *testing.T) {
	exe, _ := os.Executable()
	if !processRunning(filepath.Base(exe)) {
		t.Error("this test should be running")
	}
	if processRunning("definitely-not-a-real-process") {
		t.Error("unexpected match")
	}
}
