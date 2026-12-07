package auth

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
	"unicode/utf8"

	"ccdr/internal/store"
)

const (
	pairPasswordVersion    = 1
	pairPasswordIterations = 600_000
	pairPasswordSaltBytes  = 16
	pairPasswordKeyBytes   = 32
	pairPasswordMinRunes   = 15
	pairPasswordMaxBytes   = 256
)

// ErrInvalidPairPassword indicates that an input to Set violates the password policy.
var ErrInvalidPairPassword = errors.New("pairing password must be valid UTF-8 with at least 15 code points and at most 256 bytes")
var errPairPasswordDisabled = errors.New("pairing password is disabled")

type pairPasswordRecord struct {
	Version    int       `json:"version"`
	Iterations int       `json:"iterations,omitempty"`
	Salt       []byte    `json:"salt,omitempty"`
	Digest     []byte    `json:"digest,omitempty"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

// PairPasswords manages one reusable pairing password for the phone listener.
type PairPasswords struct {
	mu      sync.RWMutex
	file    string
	record  pairPasswordRecord
	limiter *Limiter
	now     func() time.Time
}

// OpenPairPasswords loads the password state. Pass the same limiter used by PairCodes.
func OpenPairPasswords(home string, limiter *Limiter) (*PairPasswords, error) {
	if limiter == nil {
		return nil, errors.New("pairing password requires a shared limiter")
	}
	dir := filepath.Join(home, "mobile")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	p := &PairPasswords{file: filepath.Join(dir, "pair-password.json"), limiter: limiter, now: time.Now}
	if err := store.ReadJSON(p.file, &p.record); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return p, nil
		}
		var pathErr *os.PathError
		if errors.As(err, &pathErr) {
			return nil, err
		}
		return nil, errors.New("invalid pairing password file")
	}

	record := p.record
	if record.Version != pairPasswordVersion {
		return nil, fmt.Errorf("unsupported pairing password file version %d", record.Version)
	}
	disabled := record.Iterations == 0 && record.Salt == nil && record.Digest == nil
	enabled := record.Iterations == pairPasswordIterations &&
		len(record.Salt) == pairPasswordSaltBytes && len(record.Digest) == pairPasswordKeyBytes
	if record.UpdatedAt.IsZero() || (!disabled && !enabled) {
		return nil, errors.New("invalid pairing password file")
	}
	return p, nil
}

// Status reports whether pairing is enabled and when the state last changed.
// A zero time means no change has been saved yet.
func (p *PairPasswords) Status() (enabled bool, updatedAt time.Time) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.record.Digest != nil, p.record.UpdatedAt
}

// Set enables password pairing or replaces the current password.
func (p *PairPasswords) Set(password string) error {
	if !validPairPassword(password) {
		return ErrInvalidPairPassword
	}
	salt := make([]byte, pairPasswordSaltBytes)
	rand.Read(salt)
	digest, err := pbkdf2.Key(sha256.New, password, salt, pairPasswordIterations, pairPasswordKeyBytes)
	if err != nil {
		return err
	}
	return p.save(pairPasswordRecord{Iterations: pairPasswordIterations, Salt: salt, Digest: digest})
}

// Disable closes password pairing while preserving devices that already paired.
func (p *PairPasswords) Disable() error {
	return p.save(pairPasswordRecord{})
}

func (p *PairPasswords) save(record pairPasswordRecord) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	record.Version = pairPasswordVersion
	record.UpdatedAt = p.now().UTC()
	if err := store.WriteJSON(p.file, record); err != nil {
		return err
	}
	p.record = record
	return nil
}

func validPairPassword(password string) bool {
	return len(password) <= pairPasswordMaxBytes && utf8.ValidString(password) &&
		utf8.RuneCountInString(password) >= pairPasswordMinRunes
}

func (p *PairPasswords) redeem(password, from string, pair func() error) (Result, error) {
	return p.limiter.attempt(from, p.now, true, func() (bool, error) {
		// A password change must wait until any device write it authorized finishes.
		p.mu.RLock()
		defer p.mu.RUnlock()

		record := p.record
		if record.Digest == nil {
			return false, errPairPasswordDisabled
		}
		if !validPairPassword(password) {
			return false, nil
		}
		digest, err := pbkdf2.Key(sha256.New, password, record.Salt, record.Iterations, pairPasswordKeyBytes)
		if err != nil {
			return false, err
		}
		if subtle.ConstantTimeCompare(digest, record.Digest) != 1 {
			return false, nil
		}
		return true, pair()
	})
}
