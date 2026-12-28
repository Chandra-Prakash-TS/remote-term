package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTailnetOnly(t *testing.T) {
	h := tailnetOnly(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	cases := map[string]int{
		"127.0.0.1:5000":         http.StatusOK,
		"[::1]:5000":             http.StatusOK,
		"100.101.12.3:5000":      http.StatusOK, // Tailscale IPv4
		"[fd7a:115c:a1e0::1]:80": http.StatusOK, // Tailscale IPv6
		"192.168.1.20:5000":      http.StatusForbidden,
		"172.0.9.64:5000":        http.StatusForbidden,
		"8.8.8.8:5000":           http.StatusForbidden,
	}
	for remote, want := range cases {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = remote
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("%s: got %d, want %d", remote, w.Code, want)
		}
	}
}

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
	if got := asQuote(`cd '/a b' && rt echo "hi" \x`); got != `"cd '/a b' && rt echo \"hi\" \\x"` {
		t.Errorf("asQuote: %s", got)
	}
}

func TestProcessRunning(t *testing.T) {
	if !processRunning("launchd") {
		t.Error("launchd should always be running")
	}
	if processRunning("definitely-not-a-real-process") {
		t.Error("unexpected match")
	}
}
