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
		if strings.Contains(n, "cdn.") { // websites elsewhere
			rr, _ := dns.NewRR(n + ". 1 IN A 198.51.100.7")
			m.Answer = append(m.Answer, rr)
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
		"evil.test": "not allowed", "loop1.captain.test": "does not lead to any address",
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

func TestRoutingRecord(t *testing.T) {
	const cdn, a, b = "d1.cdn.invalid", "web-1.aaa.e1.edge.test", "web-1.bbb.e1.edge.test"
	var fail error
	n := 0
	r := NewResolver(testConfig())
	r.query = fakeDNS(map[string]string{
		"public.captain.test": a, "other.captain.test": b, "moved.captain.test": "web-1.aaa.e2.edge.test",
		"shop.one.test": cdn, "deep.shop.one.test": cdn, "own.one.test": cdn, "one.test": cdn, "direct.one.test": "other.captain.test",
		"_gluelb.one.test": "public.captain.test", "_gluelb.own.one.test": "other.captain.test", "_gluelb.direct.one.test": "public.captain.test",
		"www.wild.test": cdn, "_gluelb.www.wild.test": cdn, "_gluelb.wild.test": "public.captain.test",
		"www.lost.test": cdn, "_gluelb.www.lost.test": "d2.cdn.invalid", "_gluelb.lost.test": "public.captain.test",
		"www.address.test": cdn, "_gluelb.address.test": a,
		"www.moved.test": cdn, "_gluelb.moved.test": "moved.captain.test",
		"www.signed.test": cdn, "www.typo.test": cdn, "_gluelb.www.typo.test": "publik.captain.test", "_gluelb.typo.test": "public.captain.test",
		"www.broken.test": "gone.captain.test", "_gluelb.broken.test": "public.captain.test",
		"www.tld": cdn, "_gluelb.tld": "public.captain.test",
	}, &fail, &n)
	for host, want := range map[string]string{
		"shop.one.test": "aaa", "deep.shop.one.test": "aaa", "one.test": "aaa",
		"own.one.test":    "bbb", // the closest record wins
		"direct.one.test": "bbb", // and the hostname's own DNS always does
		"www.wild.test":   "aaa", // a wildcard for websites also answers for the record
	} {
		if got := r.Lookup(host); got.Problem != "" || got.ID != want || got.Edge != "e1" {
			t.Errorf("%s: %+v, want %s", host, got, want)
		}
	}
	if got := r.Lookup("www.moved.test"); got.Problem != "" || got.Edge != "e2" {
		t.Errorf("%+v", got)
	}
	for host, want := range map[string]string{
		"missing.one.test": "missing.one.test has no DNS record",
		"www.broken.test":  "does not lead to any address", // not to its parent's cluster
		"www.lost.test":    "_gluelb.www.lost.test exists, but does not lead to a load balancer",
		"www.address.test": "_gluelb.address.test is not allowed on this edge",
		"www.tld":          "does not point", // a whole top-level domain cannot be claimed
	} {
		if got := r.Lookup(host); !strings.Contains(got.Problem, want) {
			t.Errorf("%s: %q, want %q", host, got.Problem, want)
		}
	}
	ask := r.query
	r.query = func(h string) (*dns.Msg, error) {
		m, err := ask(h)
		switch h {
		case "_gluelb.www.signed.test":
			m.Rcode = dns.RcodeSuccess // and no records
		case "_gluelb.www.typo.test":
			m.Rcode = dns.RcodeNameError // but with the CNAME that leads there
		}
		return m, err
	}
	if got := r.Lookup("www.signed.test"); strings.Contains(got.Problem, "exists, but") {
		t.Error("claims that a record exists:", got.Problem)
	}
	if got := r.Lookup("www.typo.test"); !strings.Contains(got.Problem, "_gluelb.www.typo.test exists, but") {
		t.Errorf("a broken record handed the hostname to its parent's cluster: %+v", got)
	}
	// A record that cannot be looked up must not be taken for one that does not exist: a parent's may say something else.
	r.query = func(h string) (*dns.Msg, error) {
		if h == "_gluelb.new.one.test" {
			return nil, errors.New("timeout")
		}
		if h == "new.one.test" {
			h = "shop.one.test"
		}
		return ask(h)
	}
	if got := r.Lookup("new.one.test"); !strings.Contains(got.Problem, "_gluelb.new.one.test: timeout") {
		t.Errorf("%+v", got)
	}
	n = 0
	r.query = ask
	r.Lookup("direct.captain.test")
	if n != 1 {
		t.Error("a hostname without DNS caused", n, "lookups")
	}
	many := NewResolver(testConfig())
	asked := 0
	many.query = func(string) (*dns.Msg, error) {
		asked++
		return &dns.Msg{Answer: []dns.RR{&dns.A{}}}, nil
	}
	many.Lookup(strings.Repeat("a.", 100) + "test")
	if asked != 1+maxRecords {
		t.Error("one made-up hostname caused", asked, "lookups")
	}
}
