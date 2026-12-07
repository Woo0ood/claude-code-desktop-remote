package auth

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// TrustedProxies is the configured set of peers allowed to supply forwarding headers.
type TrustedProxies []netip.Prefix

func ParseTrustedProxies(entries []string) (TrustedProxies, error) {
	proxies := make(TrustedProxies, 0, len(entries))
	for _, entry := range entries {
		if addr, err := netip.ParseAddr(entry); err == nil && addr.Zone() == "" {
			addr = addr.Unmap()
			proxies = append(proxies, netip.PrefixFrom(addr, addr.BitLen()))
			continue
		}
		prefix, err := netip.ParsePrefix(entry)
		if err != nil {
			return nil, fmt.Errorf("invalid trustedProxies entry %q: expected an IP address or CIDR", entry)
		}
		if prefix.Addr().Is4In6() && prefix.Bits() >= 96 {
			prefix = netip.PrefixFrom(prefix.Addr().Unmap(), prefix.Bits()-96)
		}
		proxies = append(proxies, prefix.Masked())
	}
	return proxies, nil
}

func (p TrustedProxies) contains(addr netip.Addr) bool {
	addr = addr.WithZone("").Unmap()
	for _, prefix := range p {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

func peerIP(r *http.Request) netip.Addr {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip, _ := netip.ParseAddr(host)
	return ip.WithZone("").Unmap()
}

func (p TrustedProxies) source(r *http.Request) string {
	peer := peerIP(r)
	if !peer.IsValid() {
		return r.RemoteAddr
	}
	if p.contains(peer) {
		fields := r.Header.Values("X-Forwarded-For")
		for i := len(fields) - 1; i >= 0; i-- {
			for value := fields[i]; ; {
				comma := strings.LastIndexByte(value, ',')
				addr, err := netip.ParseAddr(strings.TrimSpace(value[comma+1:]))
				if err != nil || addr.Zone() != "" {
					return peer.String()
				}
				if !p.contains(addr) {
					return addr.Unmap().String()
				}
				if comma < 0 {
					break
				}
				value = value[:comma]
			}
		}
	}
	return peer.String()
}

func (p TrustedProxies) secure(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	proto := r.Header.Values("X-Forwarded-Proto")
	return len(proto) == 1 && strings.TrimSpace(proto[0]) == "https" && p.contains(peerIP(r))
}
