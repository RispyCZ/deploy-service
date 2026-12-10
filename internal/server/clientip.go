package server

import (
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"strings"
)

// ParsePrefixes parses a comma-separated list of IPs and CIDR ranges.
func ParsePrefixes(list string) ([]netip.Prefix, error) {
	var prefixes []netip.Prefix
	for entry := range strings.SplitSeq(list, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if ip, err := netip.ParseAddr(entry); err == nil {
			ip = normalize(ip)
			prefixes = append(prefixes, netip.PrefixFrom(ip, ip.BitLen()))
			continue
		}
		p, err := netip.ParsePrefix(entry)
		if err != nil || p.Addr().Is4In6() {
			return nil, fmt.Errorf("%q is not an IP address or CIDR range", entry)
		}
		prefixes = append(prefixes, p)
	}
	return prefixes, nil
}

// clientIP returns the caller's address. X-Forwarded-For can be forged, so only
// the entries added by trusted proxies count: the caller is the last address
// that is not one of them.
func clientIP(r *http.Request, trusted []netip.Prefix) (netip.Addr, error) {
	ip, err := parseIP(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}, err
	}
	header := strings.Join(r.Header.Values("X-Forwarded-For"), ",")
	if header == "" {
		return ip, nil
	}
	for _, entry := range slices.Backward(strings.Split(header, ",")) {
		if !contains(trusted, ip) {
			break
		}
		if ip, err = parseIP(strings.TrimSpace(entry)); err != nil {
			return netip.Addr{}, fmt.Errorf("X-Forwarded-For: %w", err)
		}
	}
	return ip, nil
}

// parseIP accepts an address with or without a port; some proxies forward both.
func parseIP(s string) (netip.Addr, error) {
	if ap, err := netip.ParseAddrPort(s); err == nil {
		return normalize(ap.Addr()), nil
	}
	ip, err := netip.ParseAddr(s)
	return normalize(ip), err
}

// normalize makes equal addresses compare equal.
func normalize(ip netip.Addr) netip.Addr { return ip.Unmap().WithZone("") }

func contains(prefixes []netip.Prefix, ip netip.Addr) bool {
	return slices.ContainsFunc(prefixes, func(p netip.Prefix) bool { return p.Contains(ip) })
}
