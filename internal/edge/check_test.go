package edge

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/miekg/dns"
)

func TestStartupCheck(t *testing.T) {
	mine := &challenges{answers: map[string]string{}}
	other := &challenges{answers: map[string]string{}}
	here, there := httptest.NewServer(mine), httptest.NewServer(other)
	defer here.Close()
	defer there.Close()
	ip := "192.0.2.1"
	good := map[string]string{
		"connect.e1.edge.test.": "A " + ip, "startup.check.e1.edge.test.": "A " + ip,
		"_gluelb._tcp.edge.test.": "SRV 0 0 7000 connect.e1.edge.test.",
	}
	without := func(k, v string) map[string]string {
		m := map[string]string{}
		for a, b := range good {
			m[a] = b
		}
		if delete(m, k); v != "" {
			m[k] = v
		}
		return m
	}
	for name, c := range map[string]struct {
		records map[string]string
		at      string
		address bool
		want    string
		allow   []string
	}{
		"all good":                  {good, here.Listener.Addr().String(), true, "", nil},
		"no records":                {nil, "", false, "create the DNS record *.e1.edge.test A", nil},
		"resolver down":             {map[string]string{"connect.e1.edge.test.": "down"}, "", false, "through the resolver at", nil},
		"no wildcard":               {without("startup.check.e1.edge.test.", ""), here.Listener.Addr().String(), true, "would not resolve", nil},
		"not in the pool":           {without("_gluelb._tcp.edge.test.", "SRV 0 0 7000 connect.e2.edge.test."), here.Listener.Addr().String(), true, "clusters will not pick", nil},
		"other machine":             {good, there.Listener.Addr().String(), true, "is another machine", nil},
		"port 80 closed":            {good, "127.0.0.1:1", true, "could not reach port 80", nil},
		"allows the zone":           {good, here.Listener.Addr().String(), true, "inside the edge zone", []string{"captain.test", "edge.test"}},
		"allows a name in the zone": {good, here.Listener.Addr().String(), true, "inside the edge zone", []string{"apps.edge.test"}},
		"allows the zone's parent":  {good, here.Listener.Addr().String(), true, "", []string{"test"}},
		"allows everything":         {good, here.Listener.Addr().String(), true, "", []string{"edge.test", "*"}},
	} {
		k := &checker{cfg: &Config{Name: "e1", Zone: "edge.test", AllowDomains: c.allow}, port80: mine,
			ask: func(host string, _ uint16) (*dns.Msg, error) {
				m := new(dns.Msg)
				v := c.records[dns.Fqdn(host)]
				if v == "down" {
					return nil, errors.New("timeout")
				}
				if v == "" {
					m.Rcode = dns.RcodeNameError
					return m, nil
				}
				rr, err := dns.NewRR(dns.Fqdn(host) + " 60 IN " + v)
				m.Answer = append(m.Answer, rr)
				return m, err
			},
			dial: func(ctx context.Context, got string) (net.Conn, error) {
				if got != ip {
					t.Error("dialled", got)
				}
				return (&net.Dialer{}).DialContext(ctx, "tcp4", c.at)
			}}
		address, problems := k.run(context.Background())
		all := strings.Join(problems, "\n")
		if address != c.address || (c.want == "") != (len(problems) == 0) || len(problems) > 1 || !strings.Contains(all, c.want) {
			t.Errorf("%s: address %v, problems %q", name, address, problems)
		}
	}
	if len(mine.answers) != 0 {
		t.Error("left answers behind", mine.answers)
	}
}

func TestCertificateWaitsForDNS(t *testing.T) {
	up := make(chan struct{})
	k := &checker{cfg: &Config{Name: "e1", Zone: "edge.test"}, ask: func(string, uint16) (*dns.Msg, error) {
		select {
		case <-up:
			return &dns.Msg{Answer: []dns.RR{&dns.A{A: net.IPv4(192, 0, 2, 1)}}}, nil
		default:
			return new(dns.Msg), nil
		}
	}, port80: &challenges{answers: map[string]string{}}, dial: func(context.Context, string) (net.Conn, error) { return nil, errors.New("closed") }}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	ready := make(chan struct{})
	go k.watch(ctx, time.Millisecond, ready)
	select {
	case <-ready:
		t.Fatal("ready without an address")
	case <-time.After(50 * time.Millisecond):
	}
	close(up)
	select {
	case <-ready:
	case <-time.After(2 * time.Second):
		t.Fatal("never became ready")
	}
}

func TestDeadResolverIsReported(t *testing.T) {
	l, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dead := l.LocalAddr().String()
	l.Close()
	var out lockedBuffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&out, nil)))
	defer slog.SetDefault(old)
	cfg := &Config{Name: "e1", Zone: "edge.test", Resolver: dead}
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		newChecker(cfg, NewResolver(cfg), &challenges{answers: map[string]string{}}).watch(ctx, time.Millisecond, nil)
		close(done)
	}()
	time.Sleep(300 * time.Millisecond)
	stop()
	<-done
	if n := strings.Count(out.String(), "through the resolver at "+dead); n != 1 {
		t.Errorf("reported %d times, want once: %s", n, out.String())
	}
}

type lockedBuffer struct {
	sync.Mutex
	strings.Builder
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.Lock()
	defer b.Unlock()
	return b.Builder.Write(p)
}
