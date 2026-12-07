package httpapi

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/mail"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"ccdr/internal/auth"
	"ccdr/internal/store"
)

const (
	pushTimeout            = 15 * time.Second
	placeholderPushSubject = "mailto:admin@localhost"
	noPushRoute            = "nowhere (no phone subscribed to push, no backup channel)"
	pushOutageGrace        = 30 * time.Minute
	pairPushQueueLimit     = 32
)

type PushAPI struct {
	devices     *auth.Devices
	key         *ecdsa.PrivateKey
	publicKey   string
	origins     pushOrigins
	contact     pushContact
	client      *http.Client
	logger      *log.Logger
	configPath  string
	devicesPath string
	subscribeMu sync.Mutex
	healthPath  string
	pairNotices chan pairPush

	attentionRead  *ReadAPI
	peekPermission func(context.Context, string) (Permission, error)
	donePath       string
	doneStamps     map[string]time.Time // Owned by Run.

	mu            sync.Mutex
	notifications notificationSettings
	health        pushHealth
}

type pushHealth struct {
	HadSubscriber bool      `json:"hadSubscriber"`
	ZeroSince     time.Time `json:"zeroSince,omitzero"`
	Offline       bool      `json:"offline"`
	Missed        int       `json:"missed"`
	Dropped       int       `json:"dropped"`
}

type pairPush struct {
	targets []auth.PushTarget
	notice  attentionAlert
}

type notificationSettings struct {
	Enabled  bool `json:"enabled"`
	Awaiting bool `json:"awaiting"`
	Done     bool `json:"done"`
}

type notificationPatch struct {
	Enabled  *bool `json:"enabled"`
	Awaiting *bool `json:"awaiting"`
	Done     *bool `json:"done"`
}

type pushContact struct {
	Subject     string `json:"subject"`
	Set         string `json:"set"`
	Valid       bool   `json:"valid"`
	Placeholder bool   `json:"placeholder"`
}

func OpenPush(home, subject string, devices *auth.Devices) (*PushAPI, error) {
	return OpenPushWithOrigins(home, subject, devices, nil)
}

// OpenPushWithOrigins uses the locally configured provider list. A nil list
// selects the defaults and an empty non-nil list disables push delivery.
func OpenPushWithOrigins(home, subject string, devices *auth.Devices, origins []string) (*PushAPI, error) {
	return openPush(home, subject, devices, origins, newPushTransport())
}

func openPush(home, subject string, devices *auth.Devices, allowed []string, transport http.RoundTripper) (*PushAPI, error) {
	origins, err := parsePushOrigins(allowed)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(home, "state")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	key, err := loadVAPID(filepath.Join(dir, "vapid.json"))
	if err != nil {
		return nil, err
	}
	raw, err := key.PublicKey.Bytes()
	if err != nil {
		return nil, err
	}
	p := &PushAPI{
		devices: devices, key: key, publicKey: pushEncoding.EncodeToString(raw), origins: origins,
		contact: describePushContact(subject), logger: log.Default(),
		configPath:    filepath.Join(dir, "notifications.json"),
		devicesPath:   filepath.Join(home, "mobile", "devices.json"),
		healthPath:    filepath.Join(dir, "push-health.json"),
		donePath:      filepath.Join(dir, "done-notified.json"),
		pairNotices:   make(chan pairPush, pairPushQueueLimit),
		notifications: notificationSettings{Enabled: true, Awaiting: true, Done: true},
		client: &http.Client{
			Transport: transport,
			Timeout:   pushTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
	if err := store.ReadJSON(p.configPath, &p.notifications); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err := store.ReadJSON(p.healthPath, &p.health); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err := store.ReadJSON(p.donePath, &p.doneStamps); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	p.count()
	return p, nil
}

func describePushContact(subject string) pushContact {
	subject = strings.TrimSpace(subject)
	contact := pushContact{Subject: placeholderPushSubject, Set: subject, Placeholder: true}
	u, err := url.Parse(subject)
	if err != nil || u.User != nil || strings.ContainsAny(subject, " \t\r\n") {
		return contact
	}
	switch u.Scheme {
	case "mailto":
		address, err := mail.ParseAddress(u.Opaque)
		_, domain, _ := strings.Cut(u.Opaque, "@")
		contact.Valid = err == nil && address.Address == u.Opaque && strings.Contains(domain, ".")
	case "https":
		contact.Valid = validPushHostname(strings.ToLower(u.Hostname()))
	}
	if contact.Valid {
		contact.Subject = subject
		contact.Placeholder = false
	}
	return contact
}

func (p *PushAPI) PublicKey() string { return p.publicKey }

func (p *PushAPI) Routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /api/notify-config":   p.notifyConfig,
		"POST /api/notify-config":  p.notifyConfig,
		"POST /api/push/subscribe": p.subscribe,
		"POST /api/push/state":     p.pushState,
		"POST /api/push/test":      p.testPush,
	}
}

func (p *PushAPI) notifyConfig(w http.ResponseWriter, r *http.Request) {
	var patch notificationPatch
	if r.Method == http.MethodPost && !decodeJSONObject(w, r, &patch) {
		return
	}
	settings, err := p.updateSettings(patch)
	if err != nil {
		p.logger.Printf("push: could not save notification settings")
		apiError(w, http.StatusInternalServerError, "NOTIFY_CONFIG_SAVE_FAILED")
		return
	}
	count := p.count()
	route := noPushRoute
	if count != 0 {
		route = fmt.Sprintf("web push (%d)", count)
	}
	writeDiscoveryJSON(w, http.StatusOK, struct {
		OK            bool                 `json:"ok"`
		Notifications notificationSettings `json:"notifications"`
		Push          int                  `json:"push"`
		Route         string               `json:"route"`
		Contact       pushContact          `json:"contact"`
	}{true, settings, count, route, p.pushContact()})
}

func (p *PushAPI) updateSettings(patch notificationPatch) (notificationSettings, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	next := p.notifications
	if patch.Enabled != nil {
		next.Enabled = *patch.Enabled
	}
	if patch.Awaiting != nil {
		next.Awaiting = *patch.Awaiting
	}
	if patch.Done != nil {
		next.Done = *patch.Done
	}
	if next != p.notifications {
		if err := store.WriteJSON(p.configPath, next); err != nil {
			return p.notifications, err
		}
		p.notifications = next
	}
	return p.notifications, nil
}

type pushSubscriptionRequest struct {
	Endpoint       string   `json:"endpoint"`
	ExpirationTime *float64 `json:"expirationTime"`
	Keys           struct {
		P256DH string `json:"p256dh"`
		Auth   string `json:"auth"`
	} `json:"keys"`
}

type pushCountResponse struct {
	OK   bool `json:"ok"`
	Subs int  `json:"subs"`
}

func (p *PushAPI) subscribe(w http.ResponseWriter, r *http.Request) {
	device, ok := auth.DeviceFromContext(r.Context())
	if !ok {
		apiError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var data pushSubscriptionRequest
	if !decodeJSONObject(w, r, &data) {
		return
	}
	endpoint := p.origins.endpoint(data.Endpoint)
	_, _, keyErr := pushRecipient(data.Keys.P256DH, data.Keys.Auth)
	if endpoint == nil || keyErr != nil {
		apiError(w, http.StatusBadRequest, "INVALID_PUSH_SUBSCRIPTION")
		return
	}
	sub := auth.PushSubscription{
		Endpoint: endpoint.String(), P256DH: data.Keys.P256DH, Auth: data.Keys.Auth,
	}
	if data.ExpirationTime != nil {
		// The wire uses epoch milliseconds or null. Zero is the storage
		// sentinel for an unspecified expiry, so use -1 for an expired zero.
		sub.ExpiresAtMillis = *data.ExpirationTime
		if sub.ExpiresAtMillis == 0 {
			sub.ExpiresAtMillis = -1
		}
	}
	err := p.storeSubscription(device.ID, sub, endpoint)
	switch {
	case errors.Is(err, auth.ErrPushDeviceInactive):
		apiError(w, http.StatusUnauthorized, "unauthorized")
	case errors.Is(err, auth.ErrPushEndpointOwned):
		apiError(w, http.StatusConflict, "PUSH_ENDPOINT_OWNED")
	case errors.Is(err, errPushSubscriptionLimit):
		apiError(w, http.StatusTooManyRequests, "PUSH_SUBSCRIPTION_LIMIT")
	case err != nil:
		p.logger.Printf("push: could not persist subscription")
		apiError(w, http.StatusInternalServerError, "PUSH_SUBSCRIBE_FAILED")
	default:
		writeDiscoveryJSON(w, http.StatusOK, pushCountResponse{true, p.count()})
	}
}

var errPushSubscriptionLimit = errors.New("push subscription limit")

// Read only the push fields of the existing device file. auth owns all writes
// and validates target versions at delivery, including concurrent revocation.
type pushDevice struct {
	ID   string
	Push []auth.PushSubscription
}

func (p *PushAPI) subscriptionOwners() ([]pushDevice, error) {
	var owners []pushDevice
	err := store.ReadJSON(p.devicesPath, &owners)
	return owners, err
}

func (p *PushAPI) storeSubscription(id string, sub auth.PushSubscription, endpoint *url.URL) error {
	p.subscribeMu.Lock()
	defer p.subscribeMu.Unlock()
	owners, err := p.subscriptionOwners()
	if err != nil {
		return err
	}
	key := pushEndpointKey(endpoint)
	var own int
	var existing string
	for _, owner := range owners {
		if owner.ID == id {
			own = len(owner.Push)
		}
		for _, old := range owner.Push {
			parsed := parsePushURL(old.Endpoint)
			if parsed == nil || pushEndpointKey(parsed) != key {
				continue
			}
			if owner.ID != id {
				return auth.ErrPushEndpointOwned
			}
			existing = old.Endpoint
		}
	}
	if existing != "" {
		sub.Endpoint = existing // Upsert the original storage key for pre-existing subscriptions.
	} else if own >= devicePushSubscriptions {
		return errPushSubscriptionLimit
	}
	return p.devices.SubscribePush(id, sub)
}

func (p *PushAPI) pushState(w http.ResponseWriter, r *http.Request) {
	var report struct {
		OK         bool
		Reason     string
		Detail     string
		Permission string
		Secure     bool
	}
	if !decodeJSONObject(w, r, &report) {
		return
	}
	subs := p.count()
	p.logger.Printf("push: browser reports ok=%t reason=%q detail=%q permission=%q secure=%t (server subs %d)",
		report.OK, pushDiagnostic(report.Reason, 40), pushDiagnostic(report.Detail, 80),
		pushDiagnostic(report.Permission, 12), report.Secure, subs)
	writeDiscoveryJSON(w, http.StatusOK, pushCountResponse{true, subs})
}

func pushDiagnostic(value string, limit int) string {
	// These client fields are codes. Keep URLs and free-form text out of logs.
	if strings.IndexFunc(value, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_')
	}) >= 0 {
		return "unrecognized"
	}
	return prefixText(value, limit)
}

func (p *PushAPI) testPush(w http.ResponseWriter, r *http.Request) {
	var body struct{}
	if !decodeJSONObject(w, r, &body) {
		return
	}
	device, ok := auth.DeviceFromContext(r.Context())
	if !ok {
		apiError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	targets, err := p.devicePushTargets(device.ID)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "PUSH_TEST_FAILED")
		return
	}
	result := p.sendPushTo(r.Context(), struct {
		Title string `json:"title"`
		Body  string `json:"body"`
	}{"Claude Code Desktop Remote", "Test notification"}, targets)
	remaining, _ := p.devicePushTargets(device.ID)
	writeDiscoveryJSON(w, http.StatusOK, struct {
		OK   bool `json:"ok"`
		Sent int  `json:"sent"`
		Subs int  `json:"subs"`
	}{result.sent > 0, result.sent, len(remaining)})
	p.count()
}

func decodeJSONObject(w http.ResponseWriter, r *http.Request, destination any) bool {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<10))
	raw = bytes.TrimSpace(raw)
	if err != nil || len(raw) != 0 && (raw[0] != '{' || json.Unmarshal(raw, destination) != nil) {
		apiError(w, http.StatusBadRequest, "INVALID_JSON")
		return false
	}
	return true
}

func (p *PushAPI) targets() []auth.PushTarget {
	return p.allowedTargets(p.devices.PushTargets())
}

func (p *PushAPI) allowedTargets(snapshot []auth.PushTarget) []auth.PushTarget {
	targets := snapshot[:0]
	for _, target := range snapshot {
		if p.origins.endpoint(target.Endpoint) != nil {
			targets = append(targets, target)
		}
	}
	return targets
}

func (p *PushAPI) notificationsEnabled() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.notifications.Enabled
}

// DevicePaired snapshots the other devices' subscriptions after a successful
// pairing. Delivery runs under the service context independently of the login.
func (p *PushAPI) DevicePaired(device auth.Device) {
	if !p.notificationsEnabled() {
		return
	}
	targets := p.allowedTargets(p.devices.PushTargetsExcept(device.ID))
	if len(targets) == 0 {
		return
	}
	notice := attentionAlert{
		Kind: "device-paired", Title: "New device paired", Body: device.Name,
		Tag: "device-paired-" + rand.Text(), URL: "/",
	}
	select {
	case p.pairNotices <- pairPush{targets, notice}:
	default:
		p.logger.Print("push: pairing notification queue full")
	}
}

func (p *PushAPI) RunPairNotifications(ctx context.Context) {
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case event := <-p.pairNotices:
			if p.notificationsEnabled() {
				p.sendPushTo(ctx, event.notice, event.targets)
			}
		}
	}
}

func (p *PushAPI) devicePushTargets(id string) ([]auth.PushTarget, error) {
	owners, err := p.subscriptionOwners()
	if err != nil {
		return nil, err
	}
	for _, owner := range owners {
		if owner.ID != id {
			continue
		}
		versions := make(map[string]string, len(owner.Push))
		for _, sub := range owner.Push {
			versions[sub.Endpoint] = sub.Version
		}
		var mine []auth.PushTarget
		for _, target := range p.targets() {
			if version, ok := versions[target.Endpoint]; ok && version == target.Version {
				mine = append(mine, target)
			}
		}
		return mine, nil
	}
	return nil, nil
}

func (p *PushAPI) attentionEnabled(kind string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.notifications.Enabled &&
		(kind == "awaiting" && p.notifications.Awaiting || kind == "done" && p.notifications.Done)
}

func (p *PushAPI) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()

	count := len(p.targets())
	p.observePushHealth(count, nil)
	return count
}

type pushDelivery struct {
	sent, targets int
}

func (p *PushAPI) recordAttentionDelivery(result pushDelivery) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.observePushHealth(len(p.targets()), &result)
}

// observePushHealth is called under p.mu. Count misses from the original
// delivery snapshot, and diagnose outages from the current subscriptions.
func (p *PushAPI) observePushHealth(count int, delivery *pushDelivery) {
	next := p.health
	if delivery != nil && delivery.sent == 0 {
		if delivery.targets == 0 {
			next.Missed++
		} else {
			next.Dropped++
		}
	}
	now := time.Now()
	switch {
	case count > 0:
		next.HadSubscriber, next.Offline = true, false
		next.ZeroSince, next.Missed = time.Time{}, 0
	case next.HadSubscriber && next.ZeroSince.IsZero():
		next.ZeroSince = now
	case next.HadSubscriber && p.notifications.Enabled && now.Sub(next.ZeroSince) >= pushOutageGrace:
		next.Offline = true
	}
	if next == p.health {
		return
	}
	if err := store.WriteJSON(p.healthPath, next); err != nil {
		p.logger.Print("push: could not save local delivery health")
		return
	}
	switch {
	case p.health.ZeroSince.IsZero() && !next.ZeroSince.IsZero():
		p.logger.Print("push: no phone subscribed")
	case !p.health.ZeroSince.IsZero() && next.ZeroSince.IsZero():
		p.logger.Printf("push: recovered (%d subscription(s))", count)
	case !p.health.Offline && next.Offline:
		p.logger.Printf("push: no phone subscribed for 30 minutes (missed=%d, dropped=%d)", next.Missed, next.Dropped)
	}
	p.health = next
}

func (p *PushAPI) send(ctx context.Context, notice any) int {
	return p.sendPush(ctx, notice).sent
}

func (p *PushAPI) sendPush(ctx context.Context, notice any) pushDelivery {
	return p.sendPushTo(ctx, notice, p.targets())
}

func (p *PushAPI) sendPushTo(ctx context.Context, notice any, targets []auth.PushTarget) pushDelivery {
	result := pushDelivery{targets: len(targets)}
	plaintext, err := json.Marshal(notice)
	if err != nil || len(plaintext) > maxPushPlaintext {
		p.logger.Printf("push: invalid or oversized payload")
		return result
	}
	var gone, failed int
	for _, target := range targets {
		if ctx.Err() != nil {
			break
		}
		switch status := p.deliver(ctx, target, plaintext); {
		case status >= 200 && status < 300:
			result.sent++
		case status == http.StatusGone || status == http.StatusNotFound:
			if err := p.devices.DropPush(target); err != nil {
				p.logger.Printf("push: could not remove expired subscription")
				failed++
			} else {
				gone++
			}
		case status != 0: // A skipped target did not produce a delivery attempt.
			failed++
		}
	}
	p.logger.Printf("push: sent=%d gone=%d failed=%d (snapshot subs %d)", result.sent, gone, failed, len(targets))
	return result
}

func (p *PushAPI) deliver(ctx context.Context, target auth.PushTarget, plaintext []byte) int {
	endpoint := p.origins.endpoint(target.Endpoint)
	key, secret, err := pushRecipient(target.P256DH, target.Auth)
	if endpoint == nil || err != nil {
		return -1
	}
	payload, err := encryptPush(plaintext, key, secret)
	if err != nil {
		return -1
	}
	r, err := p.pushRequest(endpoint, payload)
	if err != nil {
		return -1
	}
	ctx, finish, ok := p.devices.BeginPush(ctx, target)
	if !ok {
		return 0
	}
	defer finish()
	if ctx.Err() != nil {
		return 0
	}
	response, err := p.client.Do(r.WithContext(ctx))
	if err != nil {
		p.logger.Printf("push: the push service could not be reached")
		return -1
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		p.logger.Printf("push: the push service answered %d%s", response.StatusCode, pushRefusal(response.Body))
	}
	return response.StatusCode
}

var pushReasonRX = regexp.MustCompile(`^[A-Za-z0-9 _.-]{1,60}$`)

// pushRefusal reads the reason a push service gives (Apple: {"reason":"BadJwtToken"}), safe to log.
func pushRefusal(body io.Reader) string {
	var answer struct{ Reason string }
	if json.NewDecoder(io.LimitReader(body, 4096)).Decode(&answer) == nil && pushReasonRX.MatchString(answer.Reason) {
		return ": " + answer.Reason
	}
	return ""
}

// NotificationSettings are the global push switches, as the admin page edits them.
type NotificationSettings = notificationSettings

func (p *PushAPI) NotificationSettings() NotificationSettings {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.notifications
}

// UpdateNotifications changes the switches that are not nil and saves them.
func (p *PushAPI) UpdateNotifications(enabled, awaiting, done *bool) (NotificationSettings, error) {
	return p.updateSettings(notificationPatch{Enabled: enabled, Awaiting: awaiting, Done: done})
}

// DevicePushCount is how many working push subscriptions a device has.
func (p *PushAPI) DevicePushCount(id string) int {
	targets, err := p.devicePushTargets(id)
	if err != nil {
		return 0
	}
	return len(targets)
}

// TestDevice sends a test notification to one device and reports how many were delivered.
func (p *PushAPI) TestDevice(ctx context.Context, id string) (int, error) {
	targets, err := p.devicePushTargets(id)
	if err != nil {
		return 0, err
	}
	result := p.sendPushTo(ctx, struct {
		Title string `json:"title"`
		Body  string `json:"body"`
	}{"Claude Code Desktop Remote", "Test notification"}, targets)
	p.count()
	return result.sent, nil
}

// SetSubject changes the web push contact, e.g. when the public URL changes and no explicit subject is set.
func (p *PushAPI) SetSubject(subject string) {
	contact := describePushContact(subject)
	p.mu.Lock()
	p.contact = contact
	p.mu.Unlock()
}

func (p *PushAPI) pushContact() pushContact {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.contact
}
