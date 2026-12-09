package auth

import (
	"crypto/rand"
	_ "embed"
	"encoding/base64"
	"html/template"
	"net/http"
	"regexp"
)

//go:embed pages.html
var pageHTML string

var (
	pages   = template.Must(template.New("pages").Parse(pageHTML))
	chinese = regexp.MustCompile(`(?i)^\s*zh\b`)
)

type pageData struct {
	Language string
	Kind     string
	Code     string
	Name     string
	// The unpaired page: which form is open, whether the password one exists, what went wrong and what was typed.
	Mode       string
	PasswordOn bool
	Error      string
	Entered    string
	Nonce      string
}

func renderPage(w http.ResponseWriter, r *http.Request, status int, kind string, data pageData) {
	data.Kind = kind
	data.Language = "en"
	if chinese.MatchString(r.Header.Get("Accept-Language")) {
		data.Language = "zh-CN"
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	var nonce [16]byte
	rand.Read(nonce[:])
	data.Nonce = base64.StdEncoding.EncodeToString(nonce[:])
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'nonce-"+data.Nonce+"'; img-src 'self' data:; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	w.WriteHeader(status)
	_ = pages.ExecuteTemplate(w, "page", data)
}
