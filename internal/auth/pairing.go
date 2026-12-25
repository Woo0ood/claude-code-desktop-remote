package auth

import (
	"errors"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

var pastedCode = regexp.MustCompile(`^[A-Za-z0-9]{8}$`)

var codeSeparators = strings.NewReplacer("·", "", "•", "", "・", "", "-", "", " ", "", "\u00a0", "")

// Pairing serves both pairing methods and optionally reports committed devices.
// The password store, when supplied, must share the codes' limiter.
func Pairing(devices *Devices, codes *PairCodes, proxies TrustedProxies, passwords *PairPasswords, callbacks ...func(Device)) http.Handler {
	if passwords != nil && passwords.limiter != codes.limiter {
		panic("pairing codes and passwords must share a limiter")
	}
	var onPaired func(Device)
	if len(callbacks) > 1 {
		panic("pairing accepts one completion callback")
	}
	if len(callbacks) == 1 {
		onPaired = callbacks[0]
	}
	passwordOn := func() bool { return passwordPairingEnabled(passwords) }
	devices.passwordOn.Store(&passwordOn)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if r.URL.Path == "/pair" {
			if !passwordPairingEnabled(passwords) {
				http.NotFound(w, r)
				return
			}
			switch r.Method {
			case http.MethodGet, http.MethodHead:
				renderPage(w, r, http.StatusOK, "unpaired", pageData{Name: guessName(r.UserAgent()), PasswordOn: true, Mode: "password"})
			case http.MethodPost:
				pairDevice(w, r, devices, proxies, "password", http.StatusUnauthorized, onPaired, func(from string, pair func() error) (Result, error) {
					return passwords.redeem(r.PostForm.Get("password"), from, pair)
				})
			default:
				w.Header().Set("Allow", "GET, HEAD, POST")
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			}
			return
		}
		if r.URL.Path == "/p" {
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				w.Header().Set("Allow", "GET, HEAD")
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			input := r.URL.Query().Get("code")
			code := codeFromInput(input)
			if code == "" {
				if strings.TrimSpace(input) == "" {
					http.Redirect(w, r, "/", http.StatusFound)
					return
				}
				renderPage(w, r, http.StatusBadRequest, "unpaired", pageData{Name: guessName(r.UserAgent()), PasswordOn: passwordOn(), Error: "code", Entered: input})
				return
			}
			switch codes.preview(code, proxies.source(r)) {
			case OK:
				http.Redirect(w, r, "/p/"+code, http.StatusFound)
			case Locked:
				renderPage(w, r, http.StatusTooManyRequests, "locked", pageData{})
			case Bad:
				renderPage(w, r, http.StatusGone, "unpaired", pageData{Name: guessName(r.UserAgent()), PasswordOn: passwordOn(), Error: "code", Entered: input})
			}
			return
		}

		code, found := strings.CutPrefix(r.URL.Path, "/p/")
		if !found {
			http.NotFound(w, r)
			return
		}
		code = normalizeCode(code)
		switch r.Method {
		case http.MethodGet, http.MethodHead:
			switch codes.preview(code, proxies.source(r)) {
			case OK:
				renderPage(w, r, http.StatusOK, "confirm", pageData{Code: code, Name: guessName(r.UserAgent())})
			case Locked:
				renderPage(w, r, http.StatusTooManyRequests, "locked", pageData{})
			case Bad:
				renderPage(w, r, http.StatusGone, "failed", pageData{})
			}
		case http.MethodPost:
			pairDevice(w, r, devices, proxies, "code", http.StatusGone, onPaired, func(from string, pair func() error) (Result, error) {
				return codes.redeem(code, from, pair)
			})
		default:
			w.Header().Set("Allow", "GET, HEAD, POST")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})
}

func passwordPairingEnabled(passwords *PairPasswords) bool {
	if passwords == nil {
		return false
	}
	enabled, _ := passwords.Status()
	return enabled
}

func pairDevice(w http.ResponseWriter, r *http.Request, devices *Devices, proxies TrustedProxies, via string, badStatus int, onPaired func(Device), redeem func(string, func() error) (Result, error)) {
	failedPage, lockedPage := "failed", "locked"
	if via == "password" {
		lockedPage = "password-locked"
	}
	secure := proxies.secure(r)
	if !pairingSameOrigin(r, secure) {
		if via == "code" {
			renderPage(w, r, http.StatusForbidden, failedPage, pageData{})
		} else {
			http.Error(w, "forbidden", http.StatusForbidden)
		}
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := r.ParseForm(); err != nil {
		status := http.StatusBadRequest
		var overflow *http.MaxBytesError
		if errors.As(err, &overflow) {
			status = http.StatusRequestEntityTooLarge
		}
		http.Error(w, http.StatusText(status), status)
		return
	}
	name := r.PostForm.Get("name")
	if strings.TrimSpace(name) == "" {
		name = guessName(r.UserAgent())
	}
	from := proxies.source(r)

	var device Device
	var cookie string
	result, err := redeem(from, func() error {
		var err error
		device, cookie, err = devices.Create(name, via, from)
		return err
	})
	if errors.Is(err, errPairPasswordDisabled) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		log.Printf("save paired device: %v", err)
		http.Error(w, "could not save device", http.StatusInternalServerError)
		return
	}
	switch result {
	case OK:
		if onPaired != nil {
			onPaired(device)
		}
		setDeviceCookie(w, cookie, secure)
		http.Redirect(w, r, "/", http.StatusFound)
	case Locked:
		renderPage(w, r, http.StatusTooManyRequests, lockedPage, pageData{})
	case Bad:
		if via == "password" {
			renderPage(w, r, badStatus, "unpaired", pageData{Name: name, PasswordOn: true, Mode: "password", Error: "password"})
			return
		}
		renderPage(w, r, badStatus, failedPage, pageData{Name: name})
	}
}

func pairingSameOrigin(r *http.Request, secure bool) bool {
	site := r.Header.Values("Sec-Fetch-Site")
	sameOrigin := len(site) == 1 && site[0] == "same-origin"
	if len(site) != 0 && !sameOrigin {
		return false
	}
	origin := r.Header.Values("Origin")
	if len(origin) == 0 {
		return true
	}
	if len(origin) != 1 {
		return false
	}
	// A form served with Referrer-Policy: no-referrer sends an opaque Origin.
	// Browsers omit Sec-Fetch-Site on plain-HTTP LAN origins (not potentially
	// trustworthy), so a null Origin there arrives without any fetch metadata.
	// Treat it like an absent Origin; a real cross-site request still carries a
	// site Origin or Sec-Fetch-Site and was rejected above.
	if origin[0] == "null" {
		return sameOrigin || len(site) == 0
	}
	scheme, defaultPort := "http", ":80"
	if secure {
		scheme, defaultPort = "https", ":443"
	}
	host := strings.TrimSuffix(r.Host, defaultPort)
	return strings.EqualFold(origin[0], scheme+"://"+host)
}

func codeFromInput(input string) string {
	input = strings.TrimSpace(input)
	if pastedCode.MatchString(input) {
		return normalizeCode(input)
	}
	// A code copied as shown may carry the grouping dot, a dash or a space between its halves.
	if bare := codeSeparators.Replace(input); pastedCode.MatchString(bare) {
		return normalizeCode(bare)
	}
	u, err := url.Parse(input)
	if err != nil || !strings.HasPrefix(u.Path, "/p/") {
		return ""
	}
	code := strings.TrimSuffix(strings.TrimPrefix(u.Path, "/p/"), "/")
	if !pastedCode.MatchString(code) {
		return ""
	}
	return normalizeCode(code)
}

func guessName(ua string) string {
	switch {
	case strings.Contains(ua, "iPhone"):
		return "iPhone"
	case strings.Contains(ua, "iPad"):
		return "iPad"
	case strings.Contains(ua, "Android"):
		return "Android"
	case strings.Contains(ua, "Macintosh"):
		return "Mac"
	case strings.Contains(ua, "Windows"):
		return "Windows"
	default:
		return "Device"
	}
}
