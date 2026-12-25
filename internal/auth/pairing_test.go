package auth

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestCodeFromInputAcceptsGroupedCodes(t *testing.T) {
	for input, want := range map[string]string{
		"ABCD2345":                        "ABCD2345",
		"abcd2345":                        "ABCD2345",
		"ABCD·2345":                       "ABCD2345",
		" abcd-2345 ":                     "ABCD2345",
		"ABCD 2345":                       "ABCD2345",
		"https://host.example/p/ABCD2345": "ABCD2345",
		"ABCD·23456":                      "",
		"hello":                           "",
	} {
		if got := codeFromInput(input); got != want {
			t.Errorf("codeFromInput(%q) = %q, want %q", input, got, want)
		}
	}
}

func pairingServer(t *testing.T, password string) (*Devices, http.Handler) {
	t.Helper()
	home := t.TempDir()
	devices, err := OpenDevices(home)
	if err != nil {
		t.Fatal(err)
	}
	limiter := &Limiter{}
	passwords, err := OpenPairPasswords(home, limiter)
	if err != nil {
		t.Fatal(err)
	}
	if password != "" {
		if err := passwords.Set(password); err != nil {
			t.Fatal(err)
		}
	}
	return devices, Pairing(devices, NewPairCodes(limiter), nil, passwords)
}

func TestUnpairedPageOffersPasswordOnlyWhenSet(t *testing.T) {
	for _, set := range []bool{false, true} {
		password := ""
		if set {
			password = "a long pairing password"
		}
		devices, _ := pairingServer(t, password)
		w := httptest.NewRecorder()
		devices.Require(nil, http.NotFoundHandler()).ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
		if got := strings.Contains(w.Body.String(), `action="/pair"`); got != set {
			t.Errorf("password set %v: page offers password form %v", set, got)
		}
		if strings.Contains(w.Body.String(), "手机") {
			t.Error("unpaired page still says 手机")
		}
	}
}

func TestWrongPasswordShowsErrorOnForm(t *testing.T) {
	_, pairing := pairingServer(t, "a long pairing password")
	r := httptest.NewRequest("POST", "/pair", strings.NewReader("password=wrong&name=Mac"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	pairing.ServeHTTP(w, r)
	body := w.Body.String()
	if w.Code != http.StatusUnauthorized || !strings.Contains(body, `id="password-error"`) || !strings.Contains(body, `id="m-pass" class="mode" checked`) {
		t.Fatalf("status %d, body lacks the password error on the password form:\n%s", w.Code, body)
	}

	r = httptest.NewRequest("POST", "/pair", strings.NewReader("password=a+long+pairing+password&name=Mac"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w = httptest.NewRecorder()
	pairing.ServeHTTP(w, r)
	if w.Code != http.StatusFound || w.Header().Get("Set-Cookie") == "" {
		t.Fatalf("right password: status %d, cookie %q", w.Code, w.Header().Get("Set-Cookie"))
	}
}

func TestUnknownCodeShowsErrorOnForm(t *testing.T) {
	_, pairing := pairingServer(t, "")
	for _, input := range []string{"not a code", "ABCD2345"} {
		w := httptest.NewRecorder()
		pairing.ServeHTTP(w, httptest.NewRequest("GET", "/p?code="+url.QueryEscape(input), nil))
		if w.Code == http.StatusFound || !strings.Contains(w.Body.String(), `id="code-error"`) {
			t.Errorf("%q: status %d without the code error", input, w.Code)
		}
	}
}

func TestPairingSameOriginWithOpaqueOrigin(t *testing.T) {
	for _, tc := range []struct {
		name   string
		origin []string
		site   []string
		host   string
		want   bool
	}{
		{"browser on plain HTTP LAN omits fetch metadata", []string{"null"}, nil, "192.168.1.40:8790", true},
		{"opaque origin with same-origin metadata", []string{"null"}, []string{"same-origin"}, "192.168.1.40:8790", true},
		{"opaque origin from cross-site page", []string{"null"}, []string{"cross-site"}, "192.168.1.40:8790", false},
		{"no origin and no metadata", nil, nil, "192.168.1.40:8790", true},
		{"same-origin page", []string{"http://192.168.1.40:8790"}, []string{"same-origin"}, "192.168.1.40:8790", true},
		{"cross-site page", []string{"https://evil.example"}, []string{"cross-site"}, "192.168.1.40:8790", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "http://"+tc.host+"/p/ABCD2345", nil)
			r.Host = tc.host
			for _, o := range tc.origin {
				r.Header.Add("Origin", o)
			}
			for _, site := range tc.site {
				r.Header.Add("Sec-Fetch-Site", site)
			}
			if got := pairingSameOrigin(r, false); got != tc.want {
				t.Errorf("pairingSameOrigin = %v, want %v", got, tc.want)
			}
		})
	}
}
