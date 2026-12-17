// Package split turns the user's split-tunnel list (IPs, networks,
// hostnames, URLs) into networks. Hostnames are resolved with the normal
// resolver before the VPN exists; the root helper only ever sees networks.
package split

import (
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"sort"
	"strings"
)

// Target is a parsed entry: either Net is valid, or Host is set.
type Target struct {
	Net  netip.Prefix
	Host string
}

var hostRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$`)

// ParseEntry accepts `10.0.0.0/8`, `192.0.2.7`, `2001:db8::/32`,
// `git.example.com`, `https://user@git.example.com:8443/some/path`.
func ParseEntry(raw string) (Target, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return Target{}, fmt.Errorf("empty entry")
	}
	if _, rest, ok := strings.Cut(s, "://"); ok {
		s = rest
	}
	if p, err := netip.ParsePrefix(s); err == nil {
		return Target{Net: p.Masked()}, nil
	} else if strings.Contains(s, "/") {
		if a, _, _ := strings.Cut(s, "/"); isAddr(a) {
			return Target{}, fmt.Errorf("%s: bad prefix length", raw)
		}
	}
	// URL-ish: drop path/query, user info and port.
	host := s
	if i := strings.IndexAny(host, "/?#"); i >= 0 {
		host = host[:i]
	}
	if i := strings.LastIndex(host, "@"); i >= 0 {
		host = host[i+1:]
	}
	if strings.HasPrefix(host, "[") {
		host, _, _ = strings.Cut(host[1:], "]")
	} else if strings.Count(host, ":") == 1 {
		host, _, _ = strings.Cut(host, ":")
	}
	if a, err := netip.ParseAddr(host); err == nil {
		return Target{Net: netip.PrefixFrom(a, a.BitLen())}, nil
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if len(host) > 253 || !hostRE.MatchString(host) {
		return Target{}, fmt.Errorf("%s: not an IP address, network or hostname", raw)
	}
	return Target{Host: host}, nil
}

func isAddr(s string) bool { _, err := netip.ParseAddr(s); return err == nil }

// lookup is swapped out in tests.
var lookup = net.LookupHost

// Resolve parses and resolves every entry. It returns the deduplicated
// networks plus human-readable notes (what each hostname resolved to, and
// what was skipped).
func Resolve(entries []string) ([]netip.Prefix, []string) {
	set := map[netip.Prefix]bool{}
	var notes []string
	for _, raw := range entries {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		t, err := ParseEntry(raw)
		if err != nil {
			notes = append(notes, fmt.Sprintf("split tunnel: %v — skipped", err))
			continue
		}
		if t.Host == "" {
			set[t.Net] = true
			continue
		}
		addrs, err := lookup(t.Host)
		if err != nil || len(addrs) == 0 {
			notes = append(notes, fmt.Sprintf("split tunnel: cannot resolve %s — skipped", t.Host))
			continue
		}
		sort.Strings(addrs)
		notes = append(notes, fmt.Sprintf("split tunnel: %s → %s", t.Host, strings.Join(addrs, ", ")))
		for _, s := range addrs {
			if a, err := netip.ParseAddr(s); err == nil {
				a = a.Unmap().WithZone("")
				set[netip.PrefixFrom(a, a.BitLen())] = true
			}
		}
	}
	out := make([]netip.Prefix, 0, len(set))
	for p := range set {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].String() < out[j].String() })
	return out, notes
}
