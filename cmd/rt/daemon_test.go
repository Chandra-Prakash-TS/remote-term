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

func TestTailscaleIface(t *testing.T) {
	for name, want := range map[string]bool{"utun4": true, "tailscale0": true, "Tailscale": true, "Wi-Fi": false, "eth0": false, "en0": false} {
		if tailscaleIface(name) != want {
			t.Errorf("tailscaleIface(%q) != %v", name, want)
		}
	}
}
