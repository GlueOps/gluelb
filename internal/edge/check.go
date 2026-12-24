package edge

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"time"

	"github.com/miekg/dns"

	"github.com/glueops/gluelb/internal/names"
)

// checker looks for setup mistakes that would otherwise only show as edges or hostnames that do not work.
type checker struct {
	cfg    *Config
	ask    func(host string, qtype uint16) (*dns.Msg, error)
	port80 *challenges
	dial   func(ctx context.Context, ip string) (net.Conn, error)
}

func newChecker(cfg *Config, res *Resolver, port80 *challenges) *checker {
	return &checker{cfg: cfg, ask: res.ask, port80: port80, dial: func(ctx context.Context, ip string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp4", net.JoinHostPort(ip, "80"))
	}}
}

// watch reports problems until there are none, and closes dnsReady once the edge's own name has an address. A problem is
// logged when seen twice in a row, because the resolver may still be starting.
func (c *checker) watch(ctx context.Context, every time.Duration, dnsReady chan<- struct{}) {
	var last, logged []string
	for {
		hasAddress, problems := c.run(ctx)
		if hasAddress && dnsReady != nil {
			close(dnsReady)
			dnsReady = nil
		}
		if len(problems) == 0 {
			slog.Info("startup check passed")
			return
		}
		if slices.Equal(problems, last) && !slices.Equal(problems, logged) {
			for _, p := range problems {
				slog.Warn("startup check: " + p)
			}
			logged = problems
		}
		last = problems
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

func (c *checker) run(ctx context.Context) (hasAddress bool, problems []string) {
	me := c.cfg.connectName()
	ip, err := c.address(me)
	if err != nil {
		return false, []string{fmt.Sprintf("DNS lookup of %s through the resolver at %s failed: %v", me, c.cfg.Resolver, plain(err))}
	}
	wildcard := fmt.Sprintf("create the DNS record *.%s.%s A <this machine's public IP>", c.cfg.Name, c.cfg.Zone)
	if ip == "" {
		return false, []string{me + " has no address: " + wildcard}
	}
	// Load balancer addresses have two labels more than the edge's name.
	if other, err := c.address("startup.check." + c.cfg.Name + "." + c.cfg.Zone); err == nil && other == "" {
		problems = append(problems, "load balancer addresses on this edge would not resolve: "+wildcard)
	}
	srv := "_gluelb._tcp." + c.cfg.Zone
	if m, err := c.ask(srv, dns.TypeSRV); err != nil {
		problems = append(problems, fmt.Sprintf("DNS lookup of %s failed: %v", srv, plain(err)))
	} else if !slices.ContainsFunc(m.Answer, func(rr dns.RR) bool {
		s, ok := rr.(*dns.SRV)
		return ok && names.Normalize(s.Target) == me && int(s.Port) == names.TunnelPort
	}) {
		problems = append(problems, fmt.Sprintf("clusters will not pick this edge: create the DNS record %s SRV 0 0 %d %s. (ignore this if you are retiring it)", srv, names.TunnelPort, me))
	}
	if p := c.reachesMe(ctx, me, ip); p != "" {
		problems = append(problems, p)
	}
	if !slices.Contains(c.cfg.AllowDomains, "*") {
		for _, d := range c.cfg.AllowDomains {
			if names.Under(d, c.cfg.Zone) {
				problems = append(problems, fmt.Sprintf("allowDomains has %q, which is inside the edge zone. Load balancer addresses there do not count, so this entry alone lets no cluster in. Use the domain of your clusters' hostnames, e.g. captain.example.com (ignore this if you point hostnames at an alias there)", d))
			}
		}
	}
	return true, problems
}

// plain drops the addresses from a network error: they include a port that differs every time.
func plain(err error) error {
	var op *net.OpError
	if errors.As(err, &op) {
		return op.Err
	}
	return err
}

func (c *checker) address(host string) (string, error) {
	m, err := c.ask(host, dns.TypeA)
	if err != nil {
		return "", err
	}
	if m.Rcode != dns.RcodeSuccess && m.Rcode != dns.RcodeNameError {
		return "", fmt.Errorf("%s", dns.RcodeToString[m.Rcode])
	}
	for _, rr := range m.Answer {
		if a, ok := rr.(*dns.A); ok {
			return a.A.String(), nil
		}
	}
	return "", nil
}

// reachesMe asks for something only this process knows, at the address the world is told.
func (c *checker) reachesMe(ctx context.Context, me, ip string) string {
	secret := rand.Text()
	path := "/.well-known/acme-challenge/check-" + rand.Text()
	c.port80.set(path, secret)
	defer c.port80.set(path, "")
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	q, err := http.NewRequestWithContext(ctx, "GET", "http://"+me+path, nil)
	if err != nil {
		return err.Error()
	}
	h := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport:     &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return c.dial(ctx, ip) }},
	}
	resp, err := h.Do(q)
	if err != nil {
		return fmt.Sprintf("could not reach port 80 of %s (%s) from here. Check the firewall, or ignore this if the provider's NAT does not let a machine reach its own public IP", me, ip)
	}
	defer resp.Body.Close()
	if b, _ := io.ReadAll(io.LimitReader(resp.Body, 100)); string(b) != secret {
		return fmt.Sprintf("%s points to %s, which is another machine", me, ip)
	}
	return ""
}
