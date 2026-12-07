package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"ccdr/internal/config"
)

func TestPhoneHostGuardFollowsPublicURL(t *testing.T) {
	public := ""
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})
	h := phoneHostGuard(&config.Config{AppAddr: "127.0.0.1:8790"}, "127.0.0.1:8790", func() string { return public }, ok)
	status := func(host string) int {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Host = host
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	if status("127.0.0.1:8790") != 200 || status("ccdr.example.com") != 403 {
		t.Fatal("loopback must pass and an unknown host must not")
	}
	public = "https://ccdr.example.com"
	if status("ccdr.example.com") != 200 || status("ccdr.example.com:443") != 200 {
		t.Fatal("new public host refused")
	}
	public = ""
	if status("ccdr.example.com") != 403 {
		t.Fatal("cleared public host still allowed")
	}
}
