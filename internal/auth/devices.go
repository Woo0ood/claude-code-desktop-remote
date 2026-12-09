// Package auth manages the devices and credentials that can use the phone listener.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"ccdr/internal/store"
)

const (
	deviceIdleLimit  = 30 * 24 * time.Hour
	touchInterval    = 24 * time.Hour
	revokeRetryDelay = 2 * time.Second
)

type Device struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Via        string    `json:"via"`
	From       string    `json:"from"`
	CreatedAt  time.Time `json:"createdAt"`
	LastSeenAt time.Time `json:"lastSeenAt"`
}

type deviceRecord struct {
	Device
	Hash string             `json:"hash"`
	Push []PushSubscription `json:"push,omitempty"`
}

type PushSubscription struct {
	Endpoint        string  `json:"endpoint"`
	P256DH          string  `json:"p256dh"`
	Auth            string  `json:"auth"`
	ExpiresAtMillis float64 `json:"expiresAtMillis,omitempty"`
	Version         string  `json:"version"`
}

func (s PushSubscription) expired(now time.Time) bool {
	return s.ExpiresAtMillis != 0 && float64(now.UnixMilli()) >= s.ExpiresAtMillis
}

type PushTarget struct {
	PushSubscription
	deviceID string
}

var (
	ErrPushDeviceInactive = errors.New("push device is inactive")
	ErrPushEndpointOwned  = errors.New("push endpoint belongs to another device")
	ErrInvalidDeviceName  = errors.New("device name must contain visible text")
)

type Devices struct {
	mu          sync.Mutex
	file        string
	rows        []deviceRecord
	now         func() time.Time
	watchers    map[string]*deviceWatch
	deliveries  map[*pushDelivery]struct{}
	revokeRetry *time.Timer
	// passwordOn tells the unpaired page whether to offer the pairing password.
	passwordOn atomic.Pointer[func() bool]
}

type deviceWatch struct {
	done chan struct{}
	refs int
}

type pushDelivery struct {
	deviceID string
	cancel   context.CancelFunc
}

func OpenDevices(home string) (*Devices, error) {
	dir := filepath.Join(home, "mobile")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := removeStaleWrites(dir); err != nil {
		return nil, err
	}
	d := &Devices{file: filepath.Join(dir, "devices.json"), now: time.Now}
	err := store.ReadJSON(d.file, &d.rows)
	if errors.Is(err, os.ErrNotExist) {
		err = store.WriteJSON(d.file, []deviceRecord{})
	}
	if err != nil {
		return nil, err
	}
	for i := range d.rows {
		d.rows[i].Name = cleanDeviceName(d.rows[i].Name)
	}
	return d, nil
}

func removeStaleWrites(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Type().IsRegular() && strings.HasPrefix(entry.Name(), ".ccdr-write-") {
			if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}

func (d *Devices) Create(name, via, from string) (Device, string, error) {
	if via != "code" && via != "password" {
		return Device{}, "", fmt.Errorf("unknown device pairing method %q", via)
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	now := d.now().UTC()
	id := rand.Text()
	for d.index(id) >= 0 {
		id = rand.Text()
	}
	secret := rand.Text()
	device := Device{ID: id, Name: cleanDeviceName(name), Via: via, From: from, CreatedAt: now, LastSeenAt: now}
	rows := make([]deviceRecord, 0, len(d.rows)+1)
	for _, row := range d.rows {
		if now.Sub(row.LastSeenAt) < deviceIdleLimit {
			rows = append(rows, row)
		}
	}
	if err := d.save(append(rows, deviceRecord{Device: device, Hash: secretHash(secret)})); err != nil {
		return Device{}, "", err
	}
	return device, id + "." + secret, nil
}

func (d *Devices) Verify(cookie string) (Device, bool) {
	device, ok, _ := d.verify(cookie, false)
	return device, ok
}

func (d *Devices) verify(cookie string, touch bool) (Device, bool, bool) {
	id, secret, found := strings.Cut(cookie, ".")
	if !found || id == "" || secret == "" || strings.Contains(secret, ".") {
		return Device{}, false, false
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	now := d.now().UTC()
	i := d.index(id)
	if i < 0 || now.Sub(d.rows[i].LastSeenAt) >= deviceIdleLimit ||
		subtle.ConstantTimeCompare([]byte(secretHash(secret)), []byte(d.rows[i].Hash)) != 1 {
		return Device{}, false, false
	}
	renew := touch && d.touch(i, now)
	return d.rows[i].Device, true, renew
}

func (d *Devices) Touch(id string) (renew bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.touch(d.index(id), d.now().UTC())
}

func (d *Devices) touch(i int, now time.Time) bool {
	if i < 0 {
		return false
	}
	elapsed := now.Sub(d.rows[i].LastSeenAt)
	if elapsed < touchInterval || elapsed >= deviceIdleLimit {
		return false
	}
	rows := slices.Clone(d.rows)
	rows[i].LastSeenAt = now
	return d.saveChange(rows)
}

func (d *Devices) List() []Device {
	d.mu.Lock()
	defer d.mu.Unlock()

	devices := make([]Device, 0, len(d.rows))
	for _, row := range d.rows {
		devices = append(devices, row.Device)
	}
	return devices
}

// Active rechecks a device whose request has already passed authentication.
func (d *Devices) Active(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	i := d.index(id)
	return i >= 0 && d.now().Sub(d.rows[i].LastSeenAt) < deviceIdleLimit
}

// DeviceStatus includes the presence of an active phone stream.
type DeviceStatus struct {
	Device
	Online bool `json:"online"`
}

func (d *Devices) ListStatus() []DeviceStatus {
	d.mu.Lock()
	defer d.mu.Unlock()

	devices := make([]DeviceStatus, 0, len(d.rows))
	for _, row := range d.rows {
		devices = append(devices, DeviceStatus{Device: row.Device, Online: d.watchers[row.ID] != nil})
	}
	return devices
}

func (d *Devices) Revoke(id string) bool {
	revoked, _ := d.RevokeDevice(id)
	return revoked
}

// RevokeDevice removes access in memory. A write error does not undo that change.
func (d *Devices) RevokeDevice(id string) (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	i := d.index(id)
	if i < 0 {
		return false, nil
	}
	d.rows = slices.Delete(d.rows, i, i+1)
	if watch := d.watchers[id]; watch != nil {
		close(watch.done)
		delete(d.watchers, id)
	}
	for delivery := range d.deliveries {
		if delivery.deviceID == id {
			delivery.cancel()
			delete(d.deliveries, delivery)
		}
	}
	if err := d.save(d.rows); err != nil {
		log.Printf("ERROR: device %q revoked in memory but revocation could not be saved: %v. CCDR will retry. The device could regain access after a restart before the save succeeds.", id, err)
		if d.revokeRetry == nil {
			d.revokeRetry = time.AfterFunc(revokeRetryDelay, d.retryRevocations)
		}
		return true, fmt.Errorf("save revocation for device %q: %w", id, err)
	}
	return true, nil
}

func (d *Devices) retryRevocations() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.revokeRetry == nil {
		return
	}
	if err := d.save(d.rows); err != nil {
		log.Printf("ERROR: pending device revocations still could not be saved: %v", err)
		d.revokeRetry.Reset(revokeRetryDelay)
	}
}

// TrackRevocations marks a serving process before it accepts device changes.
// The marker survives a crash even if the disk cannot record the revocation.
// Call finish only once requests have stopped.
func (d *Devices) TrackRevocations() (finish func(), err error) {
	marker := d.file + ".running"
	switch _, err := os.Stat(marker); {
	case err == nil:
		log.Print("WARNING: the previous CCDR run did not finish cleanly. CCDR loaded the last saved device list. Any revocations that could not be saved may have been lost and those devices may regain access.")
	case errors.Is(err, os.ErrNotExist):
		if err := store.WriteJSON(marker, true); err != nil {
			return nil, fmt.Errorf("create device revocation restart marker: %w", err)
		}
	default:
		return nil, fmt.Errorf("check device revocation restart marker: %w", err)
	}
	return func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.revokeRetry != nil {
			if err := d.save(d.rows); err != nil {
				log.Printf("ERROR: shutting down with unsaved device revocations: %v", err)
				return
			}
		}
		if err := os.Remove(marker); err != nil {
			log.Printf("remove device revocation restart marker: %v", err)
		}
	}, nil
}

// SubscribePush rechecks the owner under the revoke lock before persisting an
// upsert. Each registration gets a fresh version, including identical retries.
func (d *Devices) SubscribePush(id string, sub PushSubscription) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	owner := d.index(id)
	if owner < 0 || d.now().Sub(d.rows[owner].LastSeenAt) >= deviceIdleLimit {
		return ErrPushDeviceInactive
	}
	for i, row := range d.rows {
		if i != owner && slices.ContainsFunc(row.Push, func(existing PushSubscription) bool {
			return existing.Endpoint == sub.Endpoint
		}) {
			return ErrPushEndpointOwned
		}
	}
	sub.Version = rand.Text()
	rows := slices.Clone(d.rows)
	subs := slices.Clone(rows[owner].Push)
	if i := slices.IndexFunc(subs, func(existing PushSubscription) bool {
		return existing.Endpoint == sub.Endpoint
	}); i >= 0 {
		subs[i] = sub
	} else {
		subs = append(subs, sub)
	}
	rows[owner].Push = subs
	return d.save(rows)
}

func (d *Devices) PushTargets() []PushTarget {
	return d.PushTargetsExcept("")
}

func (d *Devices) PushTargetsExcept(deviceID string) []PushTarget {
	d.mu.Lock()
	defer d.mu.Unlock()

	now := d.now()
	var targets []PushTarget
	for _, row := range d.rows {
		if row.ID == deviceID || now.Sub(row.LastSeenAt) >= deviceIdleLimit {
			continue
		}
		for _, sub := range row.Push {
			if !sub.expired(now) {
				targets = append(targets, PushTarget{PushSubscription: sub, deviceID: row.ID})
			}
		}
	}
	return targets
}

// BeginPush reserves a send against the current owner and version. Revoke
// cancels any reserved requests without holding the device lock over HTTP.
func (d *Devices) BeginPush(parent context.Context, target PushTarget) (context.Context, func(), bool) {
	d.mu.Lock()
	defer d.mu.Unlock()

	row, sub := d.pushTargetIndex(target)
	now := d.now()
	if sub < 0 || parent.Err() != nil || now.Sub(d.rows[row].LastSeenAt) >= deviceIdleLimit ||
		d.rows[row].Push[sub].expired(now) {
		return nil, nil, false
	}
	ctx, cancel := context.WithCancel(parent)
	delivery := &pushDelivery{deviceID: target.deviceID, cancel: cancel}
	if d.deliveries == nil {
		d.deliveries = make(map[*pushDelivery]struct{})
	}
	d.deliveries[delivery] = struct{}{}
	return ctx, func() {
		cancel()
		d.mu.Lock()
		defer d.mu.Unlock()
		delete(d.deliveries, delivery)
	}, true
}

func (d *Devices) DropPush(target PushTarget) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	row, sub := d.pushTargetIndex(target)
	if sub < 0 {
		return nil
	}
	rows := slices.Clone(d.rows)
	rows[row].Push = slices.Delete(slices.Clone(rows[row].Push), sub, sub+1)
	return d.save(rows)
}

// pushTargetIndex is called with the device lock held.
func (d *Devices) pushTargetIndex(target PushTarget) (row, sub int) {
	row = d.index(target.deviceID)
	if row < 0 {
		return -1, -1
	}
	return row, slices.IndexFunc(d.rows[row].Push, func(current PushSubscription) bool {
		return current.Endpoint == target.Endpoint && current.Version == target.Version
	})
}

// WatchRevocation rechecks the device under the same lock as Revoke, so a
// revoke between middleware authentication and stream setup cannot be missed.
func (d *Devices) WatchRevocation(id string) (done <-chan struct{}, stop func(), ok bool) {
	d.mu.Lock()
	defer d.mu.Unlock()

	i := d.index(id)
	if i < 0 || d.now().Sub(d.rows[i].LastSeenAt) >= deviceIdleLimit {
		return nil, nil, false
	}
	if d.watchers == nil {
		d.watchers = make(map[string]*deviceWatch)
	}
	watch := d.watchers[id]
	if watch == nil {
		watch = &deviceWatch{done: make(chan struct{})}
		d.watchers[id] = watch
	}
	watch.refs++
	return watch.done, sync.OnceFunc(func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.watchers[id] == watch {
			watch.refs--
			if watch.refs == 0 {
				delete(d.watchers, id)
			}
		}
	}), true
}

func (d *Devices) Rename(id, name string) bool {
	renamed, err := d.rename(id, cleanDeviceName(name))
	if err != nil {
		log.Printf("save devices: %v", err)
	}
	return renamed
}

// RenameDevice validates the name and reports a persistence failure separately
// from a missing ID.
func (d *Devices) RenameDevice(id, name string) (bool, error) {
	name = filterDeviceName(name)
	if name == "" {
		return false, ErrInvalidDeviceName
	}
	return d.rename(id, name)
}

func (d *Devices) rename(id, name string) (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	i := d.index(id)
	if i < 0 {
		return false, nil
	}
	rows := slices.Clone(d.rows)
	rows[i].Name = name
	if err := d.save(rows); err != nil {
		return false, err
	}
	return true, nil
}

func (d *Devices) index(id string) int {
	return slices.IndexFunc(d.rows, func(row deviceRecord) bool { return row.ID == id })
}

// save and its callers hold mu through persistence and publication of the new state.
func (d *Devices) save(rows []deviceRecord) error {
	if err := store.WriteJSON(d.file, rows); err != nil {
		return err
	}
	d.rows = rows
	if d.revokeRetry != nil {
		d.revokeRetry.Stop()
		d.revokeRetry = nil
		log.Print("saved pending device revocations")
	}
	return nil
}

func (d *Devices) saveChange(rows []deviceRecord) bool {
	if err := d.save(rows); err != nil {
		log.Printf("save devices: %v", err)
		return false
	}
	return true
}

func secretHash(secret string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(secret)))
}

func cleanDeviceName(name string) string {
	if name = filterDeviceName(name); name == "" {
		return "Device"
	}
	return name
}

func filterDeviceName(name string) string {
	name = strings.TrimSpace(strings.Map(func(r rune) rune {
		// Keep the zero-width joiner used in emoji sequences.
		if r != '\u200d' && unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp) {
			return -1
		}
		return r
	}, name))
	n := 0
	for i := range name {
		if n == 60 {
			return name[:i]
		}
		n++
	}
	return name
}
