package edge

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/miekg/dns"
)

func testConfig() *Config {
	c := &Config{Zone: "edge.test", Name: "e1", AllowDomains: []string{"captain.test"}}
	c.DNS.MinTTL.Duration = 0
	c.Limits.Conns, c.Limits.ConnsPerSource, c.Limits.ConnsPerCluster, c.Limits.LBsPerCluster = 100, 100, 100, 2
	c.Limits.Idle.Duration = time.Minute
	return c
}

func fakeDNS(records map[string]string, fail *error, count *int) func(string) (*dns.Msg, error) {
	return func(h string) (*dns.Msg, error) {
		*count++
		if *fail != nil {
			return nil, *fail
		}
		m := new(dns.Msg)
		n := h
		for i := 0; i < 20 && records[n] != ""; i++ {
			rr, _ := dns.NewRR(fmt.Sprintf("%s. 1 IN CNAME %s.", n, records[n]))
			m.Answer = append(m.Answer, rr)
			n = records[n]
		}
		if len(m.Answer) == 0 {
			m.Rcode = dns.RcodeNameError
		}
		return m, nil
	}
}

func TestResolver(t *testing.T) {
	const a, b = "web-1.aaa.e1.edge.test", "web-1.bbb.e1.edge.test"
	rec := map[string]string{
		"app.captain.test":        "public.captain.test",
		"public.captain.test":     a,
		"shop.tenant.test":        "public.captain.test",
		"evil.test":               b,
		"other-edge.captain.test": "web-1.aaa.e2.edge.test",
		"loop1.captain.test":      "loop2.captain.test",
		"loop2.captain.test":      "loop1.captain.test",
		"cdn.captain.test":        "d1.cdn.test",
		"www.shop.test":           "shared.edge.test",
		"shared.edge.test":        a,
	}
	var fail error
	n := 0
	r := NewResolver(testConfig())
	r.query = fakeDNS(rec, &fail, &n)
	for host, want := range map[string]string{
		"app.captain.test": "", "shop.tenant.test": "", // tenant domains are allowed through the captain's name
		"evil.test": "not allowed", "loop1.captain.test": "does not point",
		"cdn.captain.test": "does not point", "missing.captain.test": "no DNS record", a: "only for CNAME",
	} {
		got := r.Lookup(host)
		if (want == "") != (got.Problem == "") || !strings.Contains(got.Problem, want) {
			t.Errorf("%s: %q, want %q", host, got.Problem, want)
		}
		if want == "" && got.Key() != "web-1.aaa" {
			t.Errorf("%s routed to %s", host, got.Key())
		}
	}
	// Every edge address is inside the zone. If an allowed domain contains the zone, that alone must not let people in.
	if got := r.Lookup("other-edge.captain.test"); got.Problem != "" || got.Edge != "e2" {
		t.Errorf("%+v", got)
	}
	// An alias inside the zone does count: only the edges' operator can create it.
	alias := NewResolver(testConfig())
	alias.cfg.AllowDomains = []string{"shared.edge.test"}
	alias.query = r.query
	if got := alias.Lookup("www.shop.test"); got.Problem != "" || got.Key() != "web-1.aaa" {
		t.Errorf("%+v", got)
	}
	wide := NewResolver(testConfig())
	wide.cfg.AllowDomains = []string{"test"}
	wide.query = fakeDNS(map[string]string{"www.stranger.invalid": b, "app.captain.test": a}, &fail, &n)
	if got := wide.Lookup("www.stranger.invalid"); !strings.Contains(got.Problem, "not allowed") {
		t.Errorf("allowing a parent of the zone let a stranger in: %+v", got)
	}
	if got := wide.Lookup("app.captain.test"); got.Problem != "" {
		t.Error(got.Problem)
	}
	n = 0
	for range 100 {
		r.Lookup("app.captain.test")
	}
	if n != 0 {
		t.Error("cached lookups hit DNS", n)
	}
	time.Sleep(1100 * time.Millisecond)
	fail = errors.New("timeout")
	if got := r.Lookup("app.captain.test"); got.Problem != "" {
		t.Error("known host must survive a DNS outage:", got.Problem)
	}
	if got := r.Lookup("new.captain.test"); got.Problem == "" {
		t.Error("unknown host during an outage must fail")
	}
}

func TestResolverCacheIsBounded(t *testing.T) {
	var fail error
	n := 0
	r := NewResolver(testConfig())
	r.query = fakeDNS(map[string]string{"app.captain.test": "web-1.aaa.e1.edge.test"}, &fail, &n)
	r.Lookup("app.captain.test")
	for i := range maxCached + 100 {
		r.Lookup(fmt.Sprintf("x%d.test", i))
	}
	if len(r.cache) > maxCached {
		t.Fatal("cache grew to", len(r.cache))
	}
	if _, ok := r.cache["app.captain.test"]; !ok {
		t.Error("made-up hostnames evicted a working one")
	}
}
