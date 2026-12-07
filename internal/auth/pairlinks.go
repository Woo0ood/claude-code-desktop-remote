package auth

import (
	"net"
	"net/url"
	"strings"
	"sync"
)

type PairLink struct {
	Kind  string  `json:"kind"`
	Label string  `json:"label"`
	URL   string  `json:"url"`
	QR    *string `json:"qr"`
}

type PairLinks struct {
	codes  *PairCodes
	mu     sync.RWMutex
	public *url.URL // nil when no public URL is set
	local  *url.URL
}

// NewPairLinks takes the bound phone listener address so links include the
// actual port even when the configured port was zero.
func NewPairLinks(appAddr, publicURL string, codes *PairCodes) *PairLinks {
	host, port, err := net.SplitHostPort(appAddr)
	var local *url.URL
	if err == nil && port != "" {
		if host == "" || net.ParseIP(host).IsUnspecified() {
			host = "127.0.0.1"
		}
		local = pairOrigin(&url.URL{Scheme: "http", Host: net.JoinHostPort(host, port)})
	}
	links := &PairLinks{codes: codes, local: local}
	links.SetPublic(publicURL)
	return links
}

// SetPublic switches the public link; an empty or unusable URL leaves only the local link.
func (p *PairLinks) SetPublic(publicURL string) {
	var public *url.URL
	if u, err := url.Parse(strings.TrimSpace(publicURL)); err == nil {
		public = pairOrigin(u)
	}
	p.mu.Lock()
	p.public = public
	p.mu.Unlock()
}

func pairOrigin(u *url.URL) *url.URL {
	if (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return nil
	}
	host, port := strings.ToLower(u.Hostname()), u.Port()
	if port != "" && !(u.Scheme == "http" && port == "80" || u.Scheme == "https" && port == "443") {
		host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return &url.URL{Scheme: u.Scheme, Host: host}
}

func (p *PairLinks) Issue() (code string, expiresAt int64, links []PairLink) {
	return p.issue("")
}

// IssueForDevice also applies the issuing device's cap.
func (p *PairLinks) IssueForDevice(id string) (code string, expiresAt int64, links []PairLink) {
	return p.issue(id)
}

func (p *PairLinks) issue(issuer string) (code string, expiresAt int64, links []PairLink) {
	code, expires := p.codes.issue(issuer)
	if code == "" {
		return "", 0, nil
	}
	p.mu.RLock()
	public := p.public
	p.mu.RUnlock()
	links = make([]PairLink, 0, 2)
	if public != nil {
		links = append(links, makePairLink("public", public, code))
	}
	if p.local != nil && (public == nil || *public != *p.local) {
		links = append(links, makePairLink("local", p.local, code))
	}
	return code, expires.UnixMilli(), links
}

func makePairLink(kind string, origin *url.URL, code string) PairLink {
	link := PairLink{Kind: kind, Label: origin.Host, URL: origin.String() + "/p/" + code}
	if svg, err := qrSVG(link.URL); err == nil {
		link.QR = &svg
	}
	return link
}
