package tunnel

import (
	"strconv"
	"strings"
)

// Name validation, matching packages/protocol/src/names.ts and the
// spec/vectors/names.json vectors.

// RootRoute is the route name for the tunnel hostname itself.
const RootRoute = "@"

// IsValidLabel reports whether value is one lowercase DNS label:
// [a-z0-9] then up to 61 of [a-z0-9-], ending in [a-z0-9].
func IsValidLabel(value string) bool {
	if len(value) < 1 || len(value) > 63 {
		return false
	}
	if !isLabelByte(value[0]) || !isLabelByte(value[len(value)-1]) {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		if !isLabelByte(c) && c != '-' {
			return false
		}
	}
	return true
}

func isLabelByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
}

// IsValidRoute reports whether value is a route name: `@` or one
// lowercase DNS label.
func IsValidRoute(value string) bool {
	return value == RootRoute || IsValidLabel(value)
}

// IsValidProfile reports whether value is a profile name: one lowercase
// DNS label.
func IsValidProfile(value string) bool {
	return IsValidLabel(value)
}

// TargetHost is a parsed host:port route target.
type TargetHost struct {
	Host string
	Port int
}

// ParseTarget validates a host:port route target, mirroring
// names.ts parseTarget. IPv6 hosts are given in brackets.
func ParseTarget(value string) (TargetHost, bool) {
	sep := strings.LastIndex(value, ":")
	if sep == -1 {
		return TargetHost{}, false
	}
	portText := value[sep+1:]
	if len(portText) < 1 || len(portText) > 5 {
		return TargetHost{}, false
	}
	for i := 0; i < len(portText); i++ {
		if portText[i] < '0' || portText[i] > '9' {
			return TargetHost{}, false
		}
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return TargetHost{}, false
	}
	host := value[:sep]
	if strings.HasPrefix(host, "[") {
		if !strings.HasSuffix(host, "]") {
			return TargetHost{}, false
		}
		host = host[1 : len(host)-1]
	}
	if host == "" {
		return TargetHost{}, false
	}
	for i := 0; i < len(host); i++ {
		c := host[i]
		ok := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') ||
			(c >= '0' && c <= '9') || c == '.' || c == '-' || c == ':' || c == '_'
		if !ok {
			return TargetHost{}, false
		}
	}
	return TargetHost{Host: host, Port: port}, true
}

// ValidTunnelID reports whether id can name a tunnel: one DNS label of
// lowercase letters, digits and inner hyphens (upstream csr.rs
// valid_tunnel_id).
func ValidTunnelID(id string) bool {
	return IsValidLabel(id)
}

// HostnameFor is the public hostname of a tunnel: <id>.<domain>.
func HostnameFor(id, domain string) string {
	return id + "." + domain
}
