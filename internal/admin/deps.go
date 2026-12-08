package admin

import (
	"context"
	"time"

	"ccdr/internal/httpapi"
	"ccdr/internal/logbuf"
)

// Deps is what the admin page reads and changes beyond devices and pairing.
// A nil func or field turns its route off.
type Deps struct {
	CDP          CDPControl
	Version      string
	Backend      string
	Connection   *BackendControl
	Started      time.Time
	PhoneAddr    string
	PublicURL    func() string // current remote.publicUrl; changes when saved from the settings page
	KnownVersion func(version string) bool
	Folders      func(ctx context.Context) (folders []httpapi.FolderSummary, running, awaiting int, err error)
	PushCount    func(deviceID string) int
	TestPush     func(ctx context.Context, deviceID string) (sent int, err error)
	Settings     SettingsStore
	Logs         func(level, query string) []logbuf.Line
}
