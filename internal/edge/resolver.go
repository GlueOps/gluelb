package edge

import (
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/miekg/dns"
	"golang.org/x/sync/singleflight"

	"github.com/glueops/gluelb/internal/names"
)

const (
	maxTTL     = 5 * time.Minute
	maxStale   = time.Hour
	missTTL    = 10 * time.Second
	recheckAge = 5 * time.Second
	maxCached  = 50000
)

// Route is where a hostname's own DNS says it should go. If Problem is set, it cannot be served. Edge may be another
// one: while a load balancer moves, its previous and its next edge both serve it.
type Route struct {
	names.Address
	Problem string
}

type cached struct {
	route             Route
	at, fresh, lastOK time.Time
}

// Resolver finds the owner of a hostname by following its CNAME chain. DNS is the only record of ownership.
type Resolver struct {
	cfg    *Config
	query  func(host string) (*dns.Msg, error)
	mu     sync.Mutex
	cache  map[string]cached
	flight singleflight.Group
}

func NewResolver(cfg *Config) *Resolver {
	r := &Resolver{cfg: cfg, cache: map[string]cached{}}
	r.query = func(host string) (*dns.Msg, error) { return r.ask(host, dns.TypeA) }
	return r
}

// ask always goes through the configured resolver: it discards records a name server returns for domains it does not own,
// which a stranger could otherwise use to forge a way into an allowed domain.
func (r *Resolver) ask(host string, qtype uint16) (*dns.Msg, error) {
	m := new(dns.Msg)
	m.SetQuestion(dns.Fqdn(host), qtype)
	m.SetEdns0(1232, false)
	c := &dns.Client{Timeout: 2 * time.Second}
	a, _, err := c.Exchange(m, r.cfg.Resolver)
	if err == nil && a.Truncated {
		c.Net = "tcp"
		a, _, err = c.Exchange(m, r.cfg.Resolver)
	}
	return a, err
}

func (r *Resolver) Lookup(host string) Route {
	r.mu.Lock()
	c, ok := r.cache[host]
	r.mu.Unlock()
	if ok && time.Now().Before(c.fresh) {
		return c.route
	}
	return r.refresh(host)
}

// Recheck looks again when a cached route led nowhere, for example after a cluster was rebuilt.
func (r *Resolver) Recheck(host string) Route {
	r.mu.Lock()
	c, ok := r.cache[host]
	r.mu.Unlock()
	if ok && time.Since(c.at) < recheckAge {
		return c.route
	}
	return r.refresh(host)
}

func (r *Resolver) refresh(host string) Route {
	v, _, _ := r.flight.Do(host, func() (any, error) {
		now := time.Now()
		route, ttl, err := r.resolve(host)
		if err != nil {
			mDNS.WithLabelValues("error").Inc()
		} else {
			mDNS.WithLabelValues("ok").Inc()
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		old, had := r.cache[host]
		e := cached{route: route, at: now, fresh: now.Add(ttl), lastOK: now}
		if err != nil {
			e = cached{route: Route{Problem: "DNS lookup failed: " + err.Error()}, at: now, fresh: now.Add(recheckAge)}
			if had && old.route.Problem == "" && now.Sub(old.lastOK) < maxStale {
				e.route, e.lastOK = old.route, old.lastOK
			}
		}
		if !had && len(r.cache) >= maxCached {
			r.evictLocked(now)
		}
		r.cache[host] = e
		return e.route, nil
	})
	return v.(Route)
}

// evictLocked drops failed lookups first, so made-up hostnames cannot push out working ones.
func (r *Resolver) evictLocked(now time.Time) {
	for h, c := range r.cache {
		if c.route.Problem != "" {
			delete(r.cache, h)
		}
	}
	for h := range r.cache {
		if len(r.cache) < maxCached*9/10 {
			return
		}
		delete(r.cache, h)
	}
}

func (r *Resolver) resolve(host string) (Route, time.Duration, error) {
	if names.Under(host, r.cfg.Zone) {
		return Route{Problem: "names under " + r.cfg.Zone + " are only for CNAME records"}, maxTTL, nil
	}
	m, err := r.query(host)
	if err != nil {
		return Route{}, 0, err
	}
	if m.Rcode == dns.RcodeNameError {
		return Route{Problem: host + " has no DNS record"}, missTTL, nil
	}
	if m.Rcode != dns.RcodeSuccess {
		return Route{}, 0, errors.New(dns.RcodeToString[m.Rcode])
	}
	ttl := maxTTL
	chain := []string{host}
	for len(chain) <= 10 {
		cur := chain[len(chain)-1]
		if a, ok := names.Parse(cur, r.cfg.Zone); ok {
			return r.check(host, chain, a), max(ttl, r.cfg.DNS.MinTTL.Duration), nil
		}
		next := ""
		for _, rr := range m.Answer {
			if c, ok := rr.(*dns.CNAME); ok && names.Normalize(c.Hdr.Name) == cur {
				next = names.Normalize(c.Target)
				ttl = min(ttl, time.Duration(c.Hdr.Ttl)*time.Second)
			}
		}
		if next == "" || slices.Contains(chain, next) {
			break
		}
		chain = append(chain, next)
	}
	return Route{Problem: host + " does not point to a load balancer here. Create a CNAME to your load balancer's address"}, missTTL, nil
}

func (r *Resolver) check(host string, chain []string, a names.Address) Route {
	// Any name in the chain counts, because only the owner of an allowed domain can put it there. Except the last: that
	// is the edge's own address, which anyone may point at.
	chain = chain[:len(chain)-1]
	for _, d := range r.cfg.AllowDomains {
		if d == "*" || slices.ContainsFunc(chain, func(n string) bool { return names.Under(n, d) }) {
			return Route{Address: a}
		}
	}
	return Route{Address: a, Problem: "DNS is correct, but " + host + " is not allowed on this edge. Ask its operator to allow your domain"}
}
