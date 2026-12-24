package edge

import (
	"errors"
	"fmt"
	"slices"
	"strings"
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

	recordPrefix = "_gluelb."
	maxRecords   = 6 // lookups per hostname, because strangers can ask for any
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
	own, err := r.follow(host)
	if err != nil {
		return Route{}, 0, err
	}
	if !own.exists {
		return Route{Problem: host + " has no DNS record"}, missTTL, nil
	}
	if own.to != nil {
		return r.check(host, own.chain, *own.to), max(own.ttl, r.cfg.DNS.MinTTL.Duration), nil
	}
	if !own.address { // its CNAME is broken: in a signed zone that does not look like a name that does not exist
		return Route{Problem: host + " does not lead to any address"}, missTTL, nil
	}
	// Its DNS leads elsewhere, such as to a CDN. The owner of the domain can say where it belongs with a routing record,
	// for this hostname or for everything below a parent.
	for name, n := host, 0; strings.Contains(name, ".") && n < maxRecords; n++ {
		record := recordPrefix + name
		rec, err := r.follow(record)
		if err != nil {
			return Route{}, 0, fmt.Errorf("%s: %w", record, err)
		}
		if rec.to != nil {
			return r.check(record, rec.chain, *rec.to), max(min(own.ttl, rec.ttl), r.cfg.DNS.MinTTL.Duration), nil
		}
		// A broken record must not hand the hostname to whoever its parent belongs to. But a CNAME to the same place as the
		// hostname's own is only a wildcard that was meant for websites.
		if len(rec.chain) > 1 && (len(own.chain) < 2 || rec.chain[1] != own.chain[1]) {
			return Route{Problem: record + " exists, but does not lead to a load balancer"}, missTTL, nil
		}
		_, name, _ = strings.Cut(name, ".")
	}
	return Route{Problem: host + " does not point to a load balancer here. Point it to your Service's hostname with a CNAME. Behind a CDN or proxy, or for a domain without www, create " +
		recordPrefix + host + " CNAME <your Service's hostname> instead"}, missTTL, nil
}

// answer is where a name's CNAMEs lead: to is nil if that is not a load balancer.
type answer struct {
	exists  bool
	address bool // it has one
	chain   []string
	to      *names.Address
	ttl     time.Duration
}

func (r *Resolver) follow(host string) (answer, error) {
	m, err := r.query(host)
	if err != nil {
		return answer{}, err
	}
	if m.Rcode != dns.RcodeSuccess && m.Rcode != dns.RcodeNameError {
		return answer{}, errors.New(dns.RcodeToString[m.Rcode])
	}
	// Also follow CNAMEs that end at a name that does not exist.
	a := answer{exists: m.Rcode == dns.RcodeSuccess, ttl: maxTTL, chain: []string{host}}
	for _, rr := range m.Answer {
		if _, ok := rr.(*dns.A); ok {
			a.address = true
		}
	}
	for len(a.chain) <= 10 {
		cur := a.chain[len(a.chain)-1]
		if to, ok := names.Parse(cur, r.cfg.Zone); ok {
			a.to = &to
			break
		}
		next := ""
		for _, rr := range m.Answer {
			if c, ok := rr.(*dns.CNAME); ok && names.Normalize(c.Hdr.Name) == cur {
				next = names.Normalize(c.Target)
				a.ttl = min(a.ttl, time.Duration(c.Hdr.Ttl)*time.Second)
			}
		}
		if next == "" || slices.Contains(a.chain, next) {
			break
		}
		a.chain = append(a.chain, next)
	}
	return a, nil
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
	return Route{Address: a, Problem: host + " is not allowed on this edge: it leads to a load balancer, but not through an allowed domain. Point it to your Service's hostname, not to the load balancer's own address"}
}
