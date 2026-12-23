package names

import (
	"strings"
	"testing"
)

func TestNames(t *testing.T) {
	if LB("a", "traefik") == LB("b", "traefik") {
		t.Error("same name in two namespaces must differ")
	}
	if l := LB("ns", strings.Repeat("x", 63)); len(l) > 63 {
		t.Error("label too long", len(l))
	}
	// Published in users' DNS: this format must not change.
	for in, want := range map[[2]string]string{
		{"traefik", "traefik"}: "traefik-l3wlxt6z3jgjv3wedu6a44aqtk",
		{"ns", "a-name-that-is-a-good-deal-longer-than-36-characters"}: "a-name-that-is-a-good-deal-longer-th-rrxmcg3hxfxwwkk24fhwit7bpd",
	} {
		if got := LB(in[0], in[1]); got != want {
			t.Errorf("%v: %s", in, got)
		}
	}
	// With the old 32-bit hash these two got the same label, so one tenant could take the other's traffic.
	if LB("traefik", "traefik") == LB("tenant-a", "traefik---------------------------------x6y4241392") {
		t.Error("crafted name collides")
	}
	a := Address{LB: "web-12345678", ID: "abc", Edge: "e1"}
	if got, ok := Parse(strings.ToUpper(a.Host("edge.example.com"))+".", "edge.example.com"); !ok || got != a {
		t.Error(got, ok)
	}
	for _, h := range []string{"edge.example.com", "a.b.edge.example.com", "a.b.c.d.edge.example.com", "a.b.c.notedge.example.com", "..e1.edge.example.com"} {
		if _, ok := Parse(h, "edge.example.com"); ok {
			t.Error("parsed", h)
		}
	}
	if Under("evilexample.com", "example.com") {
		t.Error("suffix without a dot matched")
	}
}
