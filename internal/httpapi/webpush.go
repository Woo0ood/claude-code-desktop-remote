package httpapi

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"ccdr/internal/config"
	"ccdr/internal/store"
)

const (
	pushRecordSize   = 4096
	pushHeaderSize   = 16 + 4 + 1 + 65
	maxPushPlaintext = pushRecordSize - pushHeaderSize - 1 - 16
)

var (
	pushEncoding = base64.RawURLEncoding.Strict()
	vapidFileMu  sync.Mutex
)

type vapidRecord struct {
	PrivateKey string `json:"privateKey"`
}

func loadVAPID(path string) (*ecdsa.PrivateKey, error) {
	vapidFileMu.Lock()
	defer vapidFileMu.Unlock()

	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return nil, err
		}
		scalar, err := key.Bytes()
		if err != nil {
			return nil, err
		}
		if err := store.WriteJSON(path, vapidRecord{PrivateKey: pushEncoding.EncodeToString(scalar)}); err != nil {
			return nil, err
		}
		return key, nil
	}
	if err != nil {
		return nil, err
	}
	var record vapidRecord
	if !info.Mode().IsRegular() || store.ReadJSON(path, &record) != nil {
		return nil, errors.New("state/vapid.json is unreadable")
	}
	raw, err := pushEncoding.DecodeString(record.PrivateKey)
	if err != nil {
		return nil, errors.New("state/vapid.json contains an invalid VAPID key")
	}
	key, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), raw)
	if err != nil {
		return nil, errors.New("state/vapid.json contains an invalid VAPID key")
	}
	return key, nil
}

type pushOrigins struct {
	hosts   map[string]struct{}
	windows bool
}

func parsePushOrigins(configured []string) (pushOrigins, error) {
	if configured == nil {
		configured = config.DefaultPushOrigins()
	}
	origins := pushOrigins{hosts: make(map[string]struct{}, len(configured))}
	for _, raw := range configured {
		if raw == config.WindowsPushOrigin {
			origins.windows = true
			continue
		}
		u := parsePushURL(raw)
		if u == nil || u.Path != "" || u.ForceQuery || u.RawQuery != "" {
			return pushOrigins{}, errors.New("invalid notifications.pushOrigins entry")
		}
		origins.hosts[u.Host] = struct{}{}
	}
	return origins, nil
}

func (o pushOrigins) endpoint(raw string) *url.URL {
	u := parsePushURL(raw)
	if u == nil {
		return nil
	}
	if _, ok := o.hosts[u.Host]; ok {
		return u
	}
	if o.windows {
		label, suffix, _ := strings.Cut(u.Host, ".")
		if suffix == "notify.windows.com" && strings.HasPrefix(label, "wns2-") {
			return u
		}
	}
	return nil
}

func parsePushURL(raw string) *url.URL {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || strings.Contains(raw, "#") {
		return nil
	}
	host := strings.ToLower(u.Hostname())
	if u.Host != u.Hostname() && u.Host != u.Hostname()+":443" {
		return nil
	}
	// Push services have DNS names. Disallow IP literals and DNS search names.
	if !validPushHostname(host) {
		return nil
	}
	u.Host = host
	return u
}

// Normalise escaped unreserved bytes for ownership comparisons while
// preserving encoded delimiters and the provider's original request target.
func pushEndpointKey(u *url.URL) string {
	path := u.EscapedPath()
	if path == "" {
		path = "/"
	}
	key := u.Scheme + "://" + u.Host + normalizePushEscapes(path)
	if u.ForceQuery || u.RawQuery != "" {
		key += "?" + normalizePushEscapes(u.RawQuery)
	}
	return key
}

func normalizePushEscapes(text string) string {
	var key strings.Builder
	for i := 0; i < len(text); i++ {
		if text[i] == '%' && i+2 < len(text) {
			escape := text[i+1 : i+3]
			decoded, err := strconv.ParseUint(escape, 16, 8)
			if err == nil {
				if c := byte(decoded); c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' ||
					c >= '0' && c <= '9' || strings.ContainsRune("-._~", rune(c)) {
					key.WriteByte(c)
				} else {
					key.WriteByte('%')
					key.WriteString(strings.ToUpper(escape))
				}
				i += 2
				continue
			}
		}
		key.WriteByte(text[i])
	}
	return key.String()
}

func validPushHostname(host string) bool {
	if len(host) > 253 || !strings.Contains(host, ".") || net.ParseIP(host) != nil {
		return false
	}
	for label := range strings.SplitSeq(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}

func newPushTransport() *http.Transport {
	dialer := &net.Dialer{Timeout: pushTimeout}
	return &http.Transport{
		ForceAttemptHTTP2:      true,
		IdleConnTimeout:        90 * time.Second,
		MaxIdleConns:           16,
		MaxResponseHeaderBytes: 16 << 10,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			return dialPush(ctx, network, address, net.DefaultResolver.LookupNetIP, dialer.DialContext)
		},
	}
}

func dialPush(ctx context.Context, network, address string,
	lookup func(context.Context, string, string) ([]netip.Addr, error),
	dial func(context.Context, string, string) (net.Conn, error),
) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil || port != "443" || !validPushHostname(host) {
		return nil, errors.New("invalid push dial address")
	}
	addresses, err := lookup(ctx, "ip", host+".")
	if err != nil {
		return nil, err
	}
	for _, ip := range addresses {
		if !publicPushIP(ip) {
			return nil, errors.New("push host resolved to a non-public address")
		}
	}
	lastErr := errors.New("push host has no addresses")
	for _, ip := range addresses {
		// The URL stays intact for TLS certificate verification and SNI.
		conn, err := dial(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
		if err == nil {
			return conn, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			break
		}
	}
	return nil, lastErr
}

func publicPushIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Zone() != "" {
		return false
	}
	if ip.Is4() {
		a := ip.As4()
		// Shared, protocol, documentation, and reserved networks. The benchmark network 198.18.0.0/15 is let
		// through: proxies that answer DNS with fake IPs (Clash, Surge and the like, common on office
		// computers) use it, and carry the connection to the real host. The host itself is already one of
		// the allowed push services.
		return !(a[0] == 0 || a[0] >= 240 ||
			a[0] == 100 && a[1]&0xc0 == 64 ||
			a[0] == 192 && (a[1] == 0 && (a[2] == 0 || a[2] == 2) || a[1] == 88 && a[2] == 99) ||
			a[0] == 198 && a[1] == 51 && a[2] == 100 ||
			a[0] == 203 && a[1] == 0 && a[2] == 113)
	}
	a := ip.As16()
	// Require IPv6 global unicast space, excluding special allocations,
	// documentation and deprecated transition space within it.
	return a[0]&0xe0 == 0x20 &&
		!(a[0] == 0x20 && a[1] == 0x01 && (a[2] < 2 || a[2] == 0x0d && a[3] == 0xb8)) &&
		!(a[0] == 0x20 && a[1] == 0x02) &&
		!(a[0] == 0x3f && (a[1] == 0xfe || a[1] == 0xff && a[2] < 0x10))
}

func pushRecipient(p256dh, authSecret string) (*ecdh.PublicKey, []byte, error) {
	raw, err := pushEncoding.DecodeString(p256dh)
	if err != nil || len(raw) != 65 {
		return nil, nil, errors.New("invalid subscription public key")
	}
	key, err := ecdh.P256().NewPublicKey(raw)
	if err != nil {
		return nil, nil, errors.New("invalid subscription public key")
	}
	secret, err := pushEncoding.DecodeString(authSecret)
	if err != nil || len(secret) != 16 {
		return nil, nil, errors.New("invalid subscription auth secret")
	}
	return key, secret, nil
}

func encryptPush(plaintext []byte, recipient *ecdh.PublicKey, authSecret []byte) ([]byte, error) {
	if len(plaintext) > maxPushPlaintext {
		return nil, errors.New("push payload exceeds 4096 bytes after encryption")
	}
	sender, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	shared, err := sender.ECDH(recipient)
	if err != nil {
		return nil, err
	}
	senderPublic := sender.PublicKey().Bytes()
	info := "WebPush: info\x00" + string(recipient.Bytes()) + string(senderPublic)
	ikm, err := hkdf.Key(sha256.New, shared, authSecret, info, 32)
	if err != nil {
		return nil, err
	}

	header := make([]byte, pushHeaderSize, pushHeaderSize+len(plaintext)+1+16)
	salt := header[:16]
	rand.Read(salt)
	prk, err := hkdf.Extract(sha256.New, ikm, salt)
	if err != nil {
		return nil, err
	}
	cek, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	binary.BigEndian.PutUint32(header[16:20], pushRecordSize)
	header[20] = byte(len(senderPublic))
	copy(header[21:], senderPublic)
	padded := make([]byte, len(plaintext)+1)
	copy(padded, plaintext)
	padded[len(plaintext)] = 2
	return gcm.Seal(header, nonce, padded, nil), nil
}

func vapidToken(key *ecdsa.PrivateKey, audience, subject string, now time.Time) (string, error) {
	claims, err := json.Marshal(struct {
		Audience string `json:"aud"`
		Expires  int64  `json:"exp"`
		Subject  string `json:"sub"`
	}{audience, now.Add(12 * time.Hour).Unix(), subject})
	if err != nil {
		return "", err
	}
	header := pushEncoding.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`))
	message := header + "." + pushEncoding.EncodeToString(claims)
	digest := sha256.Sum256([]byte(message))
	r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		return "", err
	}
	var signature [64]byte
	r.FillBytes(signature[:32])
	s.FillBytes(signature[32:])
	return message + "." + pushEncoding.EncodeToString(signature[:]), nil
}

func (p *PushAPI) pushRequest(endpoint *url.URL, payload []byte) (*http.Request, error) {
	audience := endpoint.Scheme + "://" + endpoint.Host
	token, err := vapidToken(p.key, audience, p.pushContact().Subject, time.Now())
	if err != nil {
		return nil, err
	}
	r, err := http.NewRequest(http.MethodPost, endpoint.String(), bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	r.Header.Set("Content-Encoding", "aes128gcm")
	r.Header.Set("Content-Type", "application/octet-stream")
	r.Header.Set("TTL", "86400")
	r.Header.Set("Urgency", "normal")
	r.Header.Set("Authorization", "vapid t="+token+", k="+p.publicKey)
	return r, nil
}
