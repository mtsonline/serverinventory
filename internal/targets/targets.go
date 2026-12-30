// Package targets reads where a website sends its visitors (redirect) or
// fetches its pages (proxy), and asks these places what they are.
package targets

import (
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Target is one place a website leads to.
type Target struct {
	Host string // name or address; "" is the server, or the container, itself
	Port int
	TLS  bool
}

// Max is how many places of one website count.
const Max = 20

var (
	hostName = regexp.MustCompile(`^([a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9_])?\.)*[a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9_])?$`)
	// what a web server puts behind the name to keep the page: that is not a part of the name
	pageRest = regexp.MustCompile(`(?i)^(\$request_uri|\$uri|\$\{(request_)?uri\}|\$[0-9]|%\{(REQUEST_URI|THE_REQUEST)\}|\{(http\.request\.)?uri\})`)
	aPort    = regexp.MustCompile(`^[0-9]{1,5}$`)
)

// Parse reads the target of a website as the web server has it. What depends
// on the visitor, or is no network address (a socket, a file), gives nothing.
func Parse(target string) []Target {
	var out []Target
	for part := range strings.SplitSeq(target, ",") {
		if t, ok := one(strings.TrimSpace(part)); ok && !slices.Contains(out, t) && len(out) < Max {
			out = append(out, t)
		}
	}
	return out
}

func one(s string) (Target, bool) {
	t := Target{Port: 80}
	scheme, rest, ok := strings.Cut(s, "://")
	switch scheme = strings.ToLower(scheme); {
	case !ok:
		rest = s
		if !strings.Contains(s, ":") && !strings.Contains(s, ".") || strings.HasPrefix(s, "unix/") { // "app": the name of something in the configuration
			return t, false
		}
	case scheme == "https":
		t.Port, t.TLS = 443, true
	case scheme != "http" && scheme != "h2c":
		return t, false
	}
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		rest = rest[:i]
	}
	if i := strings.IndexAny(rest, "$%{"); i > 0 && pageRest.MatchString(rest[i:]) {
		rest = rest[:i]
	}
	if i := strings.LastIndex(rest, "@"); i >= 0 {
		rest = rest[i+1:]
	}
	host := rest
	if i := strings.LastIndex(rest, ":"); i >= 0 && (strings.HasSuffix(rest[:i], "]") || strings.Count(rest, ":") == 1) {
		n, err := strconv.Atoi(rest[i+1:])
		if err != nil || !aPort.MatchString(rest[i+1:]) || n < 1 || n > 65535 {
			return t, false
		}
		host, t.Port = rest[:i], n
	} else if rest == "" {
		return t, false
	}
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")), ".")
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap().WithZone("")
		if t.Host = ip.String(); ip.IsLoopback() || ip.IsUnspecified() {
			t.Host = ""
		}
		return t, true
	}
	if host == "localhost" {
		host = ""
	}
	t.Host = host
	return t, host == "" || len(host) <= 253 && hostName.MatchString(host)
}
