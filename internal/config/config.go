package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"ccdr/internal/platform"
	"ccdr/internal/store"
)

type NewSessionDefaults struct {
	Model        string `json:"model"`
	Effort       string `json:"effort"`
	Instructions string `json:"instructions"`
}

type Config struct {
	NewSession  NewSessionDefaults `json:"newSession"`
	Home        string             `json:"-"`
	AppAddr     string             `json:"appAddr"`
	AdminAddr   string             `json:"adminAddr"`
	PublicURL   string             `json:"-"`
	PushSubject string             `json:"-"`
	// ExplicitPushSubject is notifications.pushSubject as written; empty means PushSubject follows PublicURL.
	ExplicitPushSubject string   `json:"-"`
	PushOrigins         []string `json:"-"`
	CDPPort             int      `json:"cdpPort"`
	IdleGateSeconds     int      `json:"idleGateSeconds"`
	TrustedProxies      []string `json:"trustedProxies"`
	WebDist             string   `json:"webDist"`
	ClaudeAppDir        string   `json:"claudeAppDir"`
	ClaudeConfigDir     string   `json:"claudeConfigDir"`
	// WidgetScriptSources limits which https hosts a Claude widget may load scripts, styles and fonts from.
	// Absent: the upstream defaults (httpapi.DefaultWidgetScriptSources); [] allows none.
	WidgetScriptSources []string `json:"widgetScriptSources"`
}

// Load reads settings.json and applies environment overrides to the result.
func Load() (*Config, error) {
	p := platform.Current()
	home := os.Getenv("CCDR_HOME")
	if home == "" {
		home = p.DataDir()
	}
	if home == "" {
		return nil, errors.New("cannot determine CCDR data directory")
	}
	settings := struct {
		Config
		Remote struct {
			PublicURL string `json:"publicUrl"`
		} `json:"remote"`
		Notifications struct {
			PushSubject string   `json:"pushSubject"`
			PushOrigins []string `json:"pushOrigins"`
		} `json:"notifications"`
	}{
		Config: Config{
			Home:            home,
			AppAddr:         "127.0.0.1:8790",
			AdminAddr:       "127.0.0.1:8791",
			CDPPort:         DefaultCDPPort,
			IdleGateSeconds: 120,
			ClaudeAppDir:    p.ClaudeAppDir(),
			ClaudeConfigDir: p.ClaudeConfigDir(),
		},
	}
	if err := store.ReadJSON(filepath.Join(home, "settings.json"), &settings); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}

	cfg := settings.Config
	cfg.PublicURL = settings.Remote.PublicURL
	cfg.ExplicitPushSubject = strings.TrimSpace(settings.Notifications.PushSubject)
	cfg.PushSubject = PushSubjectFor(cfg.ExplicitPushSubject, cfg.PublicURL)
	cfg.PushOrigins = settings.Notifications.PushOrigins
	if cfg.PushOrigins == nil {
		cfg.PushOrigins = DefaultPushOrigins()
	}
	for _, override := range []struct {
		key   string
		field *string
	}{
		{"CCDR_APP_ADDR", &cfg.AppAddr},
		{"CCDR_ADMIN_ADDR", &cfg.AdminAddr},
		{"CCDR_WEB_DIST", &cfg.WebDist},
		{"CCDR_CLAUDE_APP_DIR", &cfg.ClaudeAppDir},
		{"CLAUDE_CONFIG_DIR", &cfg.ClaudeConfigDir},
	} {
		if value, ok := os.LookupEnv(override.key); ok {
			*override.field = value
		}
	}

	host, port, err := net.SplitHostPort(cfg.AdminAddr)
	if err != nil || host != "127.0.0.1" {
		return nil, fmt.Errorf("admin address %q must use 127.0.0.1 with a port", cfg.AdminAddr)
	}
	if _, err := strconv.ParseUint(port, 10, 16); err != nil {
		return nil, fmt.Errorf("admin address %q must use a numeric port from 0 to 65535", cfg.AdminAddr)
	}
	return &cfg, nil
}

// DefaultCDPPort is where Claude Desktop's Developer › Enable Main Process Debugger listens.
const DefaultCDPPort = 6665

// ValidCDPPort reports whether port can be dialed as a TCP port.
func ValidCDPPort(port int) bool { return port >= 1 && port <= 65535 }

// SaveCDPPort sets cdpPort in settings.json and keeps every other key as it was.
func SaveCDPPort(home string, port int) error {
	if !ValidCDPPort(port) {
		return fmt.Errorf("debugger port %d must be from 1 to 65535", port)
	}
	return SaveSettings(home, map[string]any{"cdpPort": port})
}

// SaveSettings replaces the given top-level keys of settings.json and keeps every other key as it was.
func SaveSettings(home string, patch map[string]any) error {
	path := filepath.Join(home, "settings.json")
	settings := map[string]json.RawMessage{}
	if err := store.ReadJSON(path, &settings); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if settings == nil {
		settings = map[string]json.RawMessage{}
	}
	for key, value := range patch {
		raw, err := json.Marshal(value)
		if err != nil {
			return fmt.Errorf("encode setting %s: %w", key, err)
		}
		settings[key] = raw
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	return store.WriteJSON(path, settings)
}

// PushSubjectFor is the web push contact: the one set in notifications.pushSubject, or else an https public URL.
func PushSubjectFor(explicit, publicURL string) string {
	if explicit = strings.TrimSpace(explicit); explicit != "" {
		return explicit
	}
	public, err := url.Parse(strings.TrimSpace(publicURL))
	if err == nil && public.Scheme == "https" && public.Hostname() != "" && public.User == nil && public.Fragment == "" {
		return strings.TrimSpace(publicURL)
	}
	return ""
}

// NormalizePublicURL accepts an empty value or an http(s) origin, and returns it as scheme://host[:port].
// Pairing links use only the origin, so a path, query or fragment is refused rather than silently dropped.
func NormalizePublicURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	switch {
	case err != nil || strings.ContainsAny(raw, " \t\r\n"):
		return "", fmt.Errorf("public URL %q is not a URL", raw)
	case u.Scheme != "http" && u.Scheme != "https":
		return "", fmt.Errorf("public URL %q must start with http:// or https://", raw)
	case u.Hostname() == "" || u.User != nil || u.Opaque != "":
		return "", fmt.Errorf("public URL %q needs a host name", raw)
	case (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery:
		return "", fmt.Errorf("public URL %q must not have a path, query or fragment", raw)
	}
	return u.Scheme + "://" + strings.ToLower(u.Host), nil
}

// SavePublicURL sets remote.publicUrl in settings.json and keeps every other key, inside remote too.
func SavePublicURL(home, publicURL string) error {
	path := filepath.Join(home, "settings.json")
	settings := map[string]json.RawMessage{}
	if err := store.ReadJSON(path, &settings); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	remote := map[string]json.RawMessage{}
	if raw, ok := settings["remote"]; ok && string(raw) != "null" {
		if err := json.Unmarshal(raw, &remote); err != nil {
			return fmt.Errorf("decode remote settings: %w", err)
		}
	}
	value, _ := json.Marshal(publicURL)
	remote["publicUrl"] = value
	return SaveSettings(home, map[string]any{"remote": remote})
}

const WindowsPushOrigin = "https://wns2-*.notify.windows.com"

func DefaultPushOrigins() []string {
	return []string{
		"https://web.push.apple.com",
		"https://fcm.googleapis.com",
		"https://updates.push.services.mozilla.com",
		WindowsPushOrigin,
	}
}
