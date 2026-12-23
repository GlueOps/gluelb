// Package names defines the public hostname format. Users' DNS records point at it, so treat it as a stable API.
package names

import (
	"crypto/sha256"
	"encoding/base32"
	"strings"
)

// Address is <lb>.<cluster id>.<edge>.<zone>.
type Address struct{ LB, ID, Edge string }

// Key identifies a load balancer across all clusters.
func (a Address) Key() string { return a.LB + "." + a.ID }

func (a Address) Host(zone string) string {
	return a.LB + "." + a.ID + "." + a.Edge + "." + zone
}

// LB returns the DNS label for a Service, at most 63 characters. The hash is long because it is a security boundary:
// with a short one, a tenant could craft a Service name that gets another Service's label and its traffic.
func LB(namespace, name string) string {
	h := sha256.Sum256([]byte(namespace + "/" + name))
	if len(name) > 36 {
		name = name[:36]
	}
	hash := strings.ToLower(base32.StdEncoding.EncodeToString(h[:])[:26])
	return strings.TrimRight(name, "-") + "-" + hash
}

func Parse(host, zone string) (Address, bool) {
	p, ok := strings.CutSuffix(Normalize(host), "."+zone)
	if !ok {
		return Address{}, false
	}
	l := strings.Split(p, ".")
	if len(l) != 3 || l[0] == "" || l[1] == "" || l[2] == "" {
		return Address{}, false
	}
	return Address{LB: l[0], ID: l[1], Edge: l[2]}, true
}

func Normalize(host string) string { return strings.ToLower(strings.TrimSuffix(host, ".")) }

// Under reports whether host is domain or below it.
func Under(host, domain string) bool { return host == domain || strings.HasSuffix(host, "."+domain) }

// Connect is the name agents dial to reach an edge.
func Connect(edge, zone string) string { return "connect." + edge + "." + zone }

// TunnelPort is where edges accept agents.
const TunnelPort = 7000
