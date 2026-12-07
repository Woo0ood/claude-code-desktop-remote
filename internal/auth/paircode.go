package auth

import (
	"crypto/rand"
	"strings"
	"sync"
	"time"
)

const (
	pairAlphabet      = "23456789ABCDEFGHJKMNPQRSTVWXYZ"
	pairLength        = 8
	pairTTL           = 10 * time.Minute
	maxPairCodes      = 32
	maxCodesPerDevice = 4
)

type Result uint8

const (
	OK Result = iota
	Bad
	Locked
)

type PairCodes struct {
	mu      sync.Mutex
	codes   map[string]pairCode
	limiter *Limiter
	now     func() time.Time
}

type pairCode struct {
	expires time.Time
	issuer  string
}

func NewPairCodes(limiter *Limiter) *PairCodes {
	return &PairCodes{codes: make(map[string]pairCode), limiter: limiter, now: time.Now}
}

// Issue creates an admin code. At capacity it returns an empty code and a zero expiry.
func (p *PairCodes) Issue() (code string, expires time.Time) {
	return p.issue("")
}

func (p *PairCodes) issue(issuer string) (code string, expires time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()

	now := p.now()
	var issuedByDevice int
	for code, entry := range p.codes {
		if !now.Before(entry.expires) {
			delete(p.codes, code)
		} else if issuer != "" && entry.issuer == issuer {
			issuedByDevice++
		}
	}
	if len(p.codes) >= maxPairCodes || issuedByDevice >= maxCodesPerDevice {
		return "", time.Time{}
	}
	for {
		code = randomPairCode()
		if _, exists := p.codes[code]; !exists {
			break
		}
	}
	expires = now.Add(pairTTL)
	p.codes[code] = pairCode{expires: expires, issuer: issuer}
	return code, expires
}

func randomPairCode() string {
	var code [pairLength]byte
	const limit = 256 - 256%len(pairAlphabet)
	for i := 0; i < len(code); {
		var random [pairLength]byte
		rand.Read(random[:])
		for _, b := range random {
			if int(b) >= limit {
				continue
			}
			code[i] = pairAlphabet[int(b)%len(pairAlphabet)]
			i++
			if i == len(code) {
				break
			}
		}
	}
	return string(code[:])
}

func (p *PairCodes) Redeem(code, from string) Result {
	result, _ := p.redeem(code, from, func() error { return nil })
	return result
}

// redeem consumes a code only after the caller has persisted the new device.
func (p *PairCodes) redeem(code, from string, pair func() error) (Result, error) {
	code = normalizeCode(code)
	return p.limiter.attempt(from, p.now, true, func() (bool, error) {
		p.mu.Lock()
		defer p.mu.Unlock()

		if !p.now().Before(p.codes[code].expires) {
			delete(p.codes, code)
			return false, nil
		}
		if err := pair(); err != nil {
			return false, err
		}
		delete(p.codes, code)
		return true, nil
	})
}

func (p *PairCodes) preview(code, from string) Result {
	result, _ := p.limiter.attempt(from, p.now, false, func() (bool, error) {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.now().Before(p.codes[normalizeCode(code)].expires), nil
	})
	return result
}

func normalizeCode(code string) string {
	return strings.ToUpper(strings.TrimSpace(code))
}
