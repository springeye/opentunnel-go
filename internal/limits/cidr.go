// CIDR matching for the trusted-proxy ranges, upstream limits::Cidr.
package limits

import (
	"fmt"
	"net"
	"strings"
)

type cidr struct {
	network net.IP
	prefix  int
}

// parseCIDR parses "address/len" or a bare address (upstream
// Cidr::parse, minus the error text).
func parseCIDR(value string) (cidr, error) {
	value = strings.TrimSpace(value)
	address := value
	prefix := -1
	if at := strings.IndexByte(value, '/'); at >= 0 {
		address = value[:at]
		n, err := fmt.Sscanf(value[at+1:], "%d", &prefix)
		if err != nil || n != 1 {
			return cidr{}, fmt.Errorf("%q is not a CIDR", value)
		}
	}
	ip := net.ParseIP(address)
	if ip == nil {
		return cidr{}, fmt.Errorf("%q is not a CIDR", value)
	}
	ip = canonicalIP(ip)
	bits := 32
	if ip.To4() == nil {
		bits = 128
	}
	if prefix < 0 {
		prefix = bits
	}
	if prefix > bits || prefix < 0 {
		return cidr{}, fmt.Errorf("%q is not a CIDR", value)
	}
	return cidr{network: ip, prefix: prefix}, nil
}

// maskIP zeroes everything right of the prefix.
func maskIP(ip net.IP, prefix int) net.IP {
	masked := make(net.IP, len(ip))
	whole := prefix / 8
	copy(masked, ip)
	for i := whole; i < len(masked); i++ {
		masked[i] = 0
	}
	if whole < len(masked) && prefix%8 != 0 {
		shift := 8 - uint(prefix%8)
		masked[whole] &= byte(0xff << shift)
	}
	return masked
}

// contains reports whether ip falls in the network (upstream
// Cidr::contains). An IPv4 network never contains an IPv6 address and
// the other way around.
func (c cidr) contains(ip net.IP) bool {
	ip = canonicalIP(ip)
	if c.network.To4() != nil {
		if ip.To4() == nil {
			return false
		}
		return string(maskIP(ip.To4(), c.prefix)) == string(maskIP(c.network.To4(), c.prefix))
	}
	if ip.To4() != nil {
		return false
	}
	return string(maskIP(ip, c.prefix)) == string(maskIP(c.network, c.prefix))
}
