package agent

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/miekg/dns"

	"github.com/glueops/gluelb/internal/edge"
	"github.com/glueops/gluelb/internal/identity"
	"github.com/glueops/gluelb/internal/names"
	"github.com/glueops/gluelb/internal/wire"
)

const zone = "edge.test"

func certs(t *testing.T) (cert, key string) {
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "t"}, NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, DNSNames: []string{names.Connect("e1", zone)}}
	der, _ := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	kb, _ := x509.MarshalECPrivateKey(k)
	d := t.TempDir()
	cert, key = filepath.Join(d, "c.pem"), filepath.Join(d, "k.pem")
	os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600)
	os.WriteFile(key, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}), 0o600)
	return
}

func local(context.Context, string) ([]string, error) { return []string{"127.0.0.1"}, nil }

type testEdge struct {
	cfg    *edge.Config
	tun    *edge.Tunnels
	cancel func()
}

func (e *testEdge) start(t *testing.T) {
	var err error
	for range 50 {
		if e.tun, err = edge.NewTunnels(e.cfg, edge.NewResolver(e.cfg)); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	var ctx context.Context
	ctx, e.cancel = context.WithCancel(context.Background())
	go e.tun.Run(ctx)
}

func (e *testEdge) restart(t *testing.T) {
	if raceEnabled {
		t.Skip("frps has a data race in its own shutdown; in production the process exits instead")
	}
	e.cancel()
	e.tun.Close()
	e.start(t)
}

func newEdge(t *testing.T) *testEdge {
	l, _ := net.Listen("tcp4", "127.0.0.1:0")
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	c := &edge.Config{Zone: zone, Name: "e1", AllowDomains: []string{"*"}, Listen: "127.0.0.1", TunnelPort: port}
	c.TLSCert, c.TLSKey = certs(t)
	c.Limits.Conns, c.Limits.ConnsPerSource, c.Limits.ConnsPerCluster, c.Limits.LBsPerCluster = 1000, 1000, 1000, 4
	c.Limits.Idle.Duration = time.Minute
	e := &testEdge{cfg: c}
	e.start(t)
	t.Cleanup(func() {
		if !raceEnabled { // see restart
			e.cancel()
			e.tun.Close()
		}
	})
	return e
}

// cluster connects a node that answers every stream with its own name.
func (e *testEdge) cluster(t *testing.T, name, node string, seed byte, lbs ...string) (id string, tun *tunnel) {
	key := ed25519.NewKeyFromSeed(append(make([]byte, 31), seed))
	tun, err := startTunnel("e1", lbs, nil, tunnelConfig{zone: zone, node: node, caFile: e.cfg.TLSCert, port: e.cfg.TunnelPort, key: key, resolve: local,
		handle: func(lb string, c net.Conn) {
			io.WriteString(c, name+"/"+lb)
			c.Close()
		}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tun.svc.Close)
	return identity.ID(key.Public().(ed25519.PublicKey)), tun
}

func (e *testEdge) ask(key string) string {
	c, err := e.tun.Dial(key)
	if err != nil {
		return ""
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(3 * time.Second))
	b, _ := io.ReadAll(c)
	return string(b)
}

func (e *testEdge) expect(t *testing.T, key, want string, within time.Duration) {
	t.Helper()
	got := ""
	for end := time.Now().Add(within); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if got = e.ask(key); got == want {
			return
		}
	}
	t.Fatalf("%s answered %q, want %q", key, got, want)
}

func TestClustersWithTheSameNamesDoNotClash(t *testing.T) {
	e := newEdge(t)
	a, _ := e.cluster(t, "A", "same-node", 1, "web-1")
	b, _ := e.cluster(t, "B", "same-node", 2, "web-1")
	e.expect(t, "web-1."+a, "A/web-1", 5*time.Second)
	e.expect(t, "web-1."+b, "B/web-1", 5*time.Second)
}

func TestAddingALoadBalancerKeepsConnections(t *testing.T) {
	e := newEdge(t)
	key := ed25519.NewKeyFromSeed(make([]byte, 32))
	id := identity.ID(key.Public().(ed25519.PublicKey))
	tun, err := startTunnel("e1", []string{"web-1"}, nil, tunnelConfig{zone: zone, node: "n", caFile: e.cfg.TLSCert, port: e.cfg.TunnelPort, key: key, resolve: local,
		handle: func(lb string, c net.Conn) { io.Copy(c, c); c.Close() }})
	if err != nil {
		t.Fatal(err)
	}
	defer tun.svc.Close()
	var c net.Conn
	for end := time.Now().Add(5 * time.Second); c == nil && time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		c, _ = e.tun.Dial("web-1." + id)
	}
	if c == nil {
		t.Fatal("no tunnel")
	}
	echo := func() {
		t.Helper()
		c.SetDeadline(time.Now().Add(2 * time.Second))
		c.Write([]byte("hi"))
		if _, err := io.ReadFull(c, make([]byte, 2)); err != nil {
			t.Fatal("connection dropped: ", err)
		}
	}
	echo()
	tun.update([]string{"web-1", "web-2"})
	time.Sleep(time.Second)
	echo()
	tun.svc.Close()
	time.Sleep(500 * time.Millisecond)
	echo() // withdrawn: no new connections, existing ones continue
	if e.ask("web-1."+id) != "" {
		t.Error("withdrawn load balancer still accepts connections")
	}
}

// The prototype signed one login and could never reconnect once it expired.
func TestReconnectAfterLoginExpires(t *testing.T) {
	old := identity.LoginTTL
	identity.LoginTTL = time.Second
	defer func() { identity.LoginTTL = old }()
	e := newEdge(t)
	a, tun := e.cluster(t, "A", "n", 1, "web-1")
	e.expect(t, "web-1."+a, "A/web-1", 5*time.Second)
	time.Sleep(3 * time.Second)
	tun.update([]string{"web-1", "web-2"}) // new tunnels on an old session
	e.expect(t, "web-2."+a, "A/web-2", 5*time.Second)
	e.restart(t)
	e.expect(t, "web-1."+a, "A/web-1", 25*time.Second)
}

func TestRestartsNeverMixClusters(t *testing.T) {
	e := newEdge(t)
	ids := map[string]string{}
	for i, n := range []string{"A", "B", "C"} {
		id, _ := e.cluster(t, n, "n", byte(i+1), "web-1")
		ids[n] = "web-1." + id
		e.expect(t, ids[n], n+"/web-1", 5*time.Second)
	}
	var ok atomic.Int64
	for range 3 {
		e.restart(t)
		for end := time.Now().Add(4 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			for n, k := range ids {
				if got := e.ask(k); got != "" && got != n+"/web-1" {
					t.Fatalf("asked for %s, got %s", n, got)
				} else if got != "" {
					ok.Add(1)
				}
			}
		}
	}
	t.Log("answers checked:", ok.Load())
	if ok.Load() < 50 {
		t.Error("too few answers to mean anything")
	}
}

func TestAgentDropsMisroutedConnections(t *testing.T) {
	a := &Agent{id: "mine", pods: map[string][]string{"web-1": {"127.0.0.1:1"}}}
	x, y := net.Pipe()
	go func() {
		b, _ := wire.Header{Src: netip.MustParseAddrPort("203.0.113.1:1"), Dst: netip.MustParseAddrPort("203.0.113.2:443"), Target: "web-1.theirs"}.Append(nil)
		x.Write(b)
	}()
	done := make(chan struct{})
	go func() { a.handle("web-1", y); close(done) }()
	x.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := x.Read(make([]byte, 1)); err != io.EOF {
		t.Error("not dropped at once:", err)
	}
	<-done
}

// The whole path: real DNS messages, real TLS, real tunnel.
func TestVisitorToPod(t *testing.T) {
	e := newEdge(t)
	backend, _ := tls.LoadX509KeyPair(e.cfg.TLSCert, e.cfg.TLSKey)
	got := make(chan wire.Header, 10)
	key := ed25519.NewKeyFromSeed(make([]byte, 32))
	id := identity.ID(key.Public().(ed25519.PublicKey))
	tun, err := startTunnel("e1", []string{"web-1"}, nil, tunnelConfig{zone: zone, node: "n", caFile: e.cfg.TLSCert, port: e.cfg.TunnelPort, key: key, resolve: local,
		handle: func(lb string, c net.Conn) {
			defer c.Close()
			h, err := wire.Read(c)
			if err != nil {
				return
			}
			got <- h
			s := tls.Server(c, &tls.Config{Certificates: []tls.Certificate{backend}})
			fmt.Fprint(s, "hello")
			s.Close()
		}})
	if err != nil {
		t.Fatal(err)
	}
	defer tun.svc.Close()
	pc, _ := net.ListenPacket("udp4", "127.0.0.1:0")
	srv := &dns.Server{PacketConn: pc, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, q *dns.Msg) {
		m := new(dns.Msg).SetReply(q)
		if q.Question[0].Name == "app.captain.test." {
			rr, _ := dns.NewRR("app.captain.test. 60 IN CNAME web-1." + id + ".e1." + zone + ".")
			m.Answer = append(m.Answer, rr)
		} else {
			m.Rcode = dns.RcodeNameError
		}
		w.WriteMsg(m)
	})}
	go srv.ActivateAndServe()
	defer srv.Shutdown()
	e.cfg.Resolver = pc.LocalAddr().String()
	l, _ := net.Listen("tcp4", "127.0.0.1:0")
	defer l.Close()
	go edge.NewRouter(e.cfg, edge.NewResolver(e.cfg), e.tun).Serve(l)
	visit := func(host string) (string, string, error) {
		c, err := tls.Dial("tcp4", l.Addr().String(), &tls.Config{ServerName: host, InsecureSkipVerify: true})
		if err != nil {
			return "", "", err
		}
		defer c.Close()
		b, err := io.ReadAll(c)
		return string(b), c.LocalAddr().String(), err
	}
	var body, me string
	for end := time.Now().Add(8 * time.Second); body == "" && time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		body, me, err = visit("app.captain.test")
	}
	if body != "hello" {
		t.Fatal(body, err)
	}
	if h := <-got; h.Src.String() != me || h.Target != "web-1."+id {
		t.Error("wrong visitor address or target", h, me)
	}
	if _, _, err := visit("nope.captain.test"); err == nil || err.Error() != "remote error: tls: unrecognized name" {
		t.Error("unknown host:", err)
	}
}

// Every visitor uses up a connection to the edge, so opening one must not depend on cluster DNS.
func TestVisitorsSurviveClusterDNSFailure(t *testing.T) {
	e := newEdge(t)
	var broken atomic.Bool
	key := ed25519.NewKeyFromSeed(make([]byte, 32))
	tun, err := startTunnel("e1", []string{"web-1"}, nil, tunnelConfig{zone: zone, node: "n", caFile: e.cfg.TLSCert, port: e.cfg.TunnelPort, key: key,
		resolve: func(context.Context, string) ([]string, error) {
			if broken.Load() {
				return nil, errors.New("dns is down")
			}
			return []string{"127.0.0.1"}, nil
		},
		handle: func(lb string, c net.Conn) { io.WriteString(c, "ok"); c.Close() }})
	if err != nil {
		t.Fatal(err)
	}
	defer tun.svc.Close()
	k := "web-1." + identity.ID(key.Public().(ed25519.PublicKey))
	e.expect(t, k, "ok", 5*time.Second)
	if !tun.running() {
		t.Error("not reported as running")
	}
	broken.Store(true)
	for i := range 20 {
		if got := e.ask(k); got != "ok" {
			t.Fatalf("visitor %d failed: %q", i, got)
		}
	}
}

// slowProxy forwards to the edge but delays everything it says. cut drops all its connections, like an edge restart.
func slowProxy(t *testing.T, port int, delay time.Duration) (addr int, cut func()) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	var mu sync.Mutex
	var conns []net.Conn
	serve := func(c net.Conn) {
		defer c.Close()
		mu.Lock()
		conns = append(conns, c)
		mu.Unlock()
		up, err := net.Dial("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
		if err != nil {
			return
		}
		go func() { io.Copy(up, c); up.Close() }()
		b := make([]byte, 32<<10)
		for {
			n, err := up.Read(b)
			if n > 0 {
				time.Sleep(delay)
				c.Write(b[:n])
			}
			if err != nil {
				return
			}
		}
	}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go serve(c)
		}
	}()
	return l.Addr().(*net.TCPAddr).Port, func() {
		mu.Lock()
		defer mu.Unlock()
		for _, c := range conns {
			c.Close()
		}
		conns = nil
	}
}

// A tunnel closed while it logs in again, after its edge restarted, must not leave a session behind that takes visitors
// and cannot serve them.
func TestClosingDuringLoginLeavesNothingBehind(t *testing.T) {
	e := newEdge(t)
	port, cut := slowProxy(t, e.cfg.TunnelPort, 150*time.Millisecond)
	tuns := map[string]*tunnel{}
	for i := range 30 {
		key := ed25519.NewKeyFromSeed(append(make([]byte, 31), byte(100+i)))
		tun, err := startTunnel("e1", []string{"web-1"}, nil, tunnelConfig{zone: zone, node: "n", caFile: e.cfg.TLSCert, port: port, key: key, resolve: local,
			handle: func(lb string, c net.Conn) { c.Close() }})
		if err != nil {
			t.Fatal(err)
		}
		tuns["web-1."+identity.ID(key.Public().(ed25519.PublicKey))] = tun
	}
	for k, tun := range tuns {
		for end := time.Now().Add(10 * time.Second); !(e.tun.Connected(k) && tun.running()); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("never connected")
			}
		}
	}
	cut()
	i := 0
	for _, tun := range tuns {
		time.AfterFunc(time.Duration(i)*50*time.Millisecond, tun.svc.Close) // covers every stage of the new login
		i++
	}
	time.Sleep(5 * time.Second)
	left := 0
	for k := range tuns {
		if e.tun.Connected(k) {
			left++
		}
	}
	if left > 0 {
		t.Errorf("%d of %d closed tunnels are still connected", left, len(tuns))
	}
}

type fakeConnector struct{ conn net.Conn }

func (fakeConnector) Open() error                  { return nil }
func (f fakeConnector) Connect() (net.Conn, error) { return f.conn, nil }
func (fakeConnector) Close() error                 { return nil }

// A refused cluster logs in every 10 seconds for as long as its tunnel exists, so a finished login must be let go.
func TestFinishedLoginIsReleased(t *testing.T) {
	stillOpen := func(c net.Conn) bool {
		c.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
		_, err := c.Read(make([]byte, 1))
		return errors.Is(err, os.ErrDeadlineExceeded)
	}
	for _, finished := range []bool{true, false} {
		ctx, cancel := context.WithCancel(context.Background())
		near, far := net.Pipe()
		c := &connector{Connector: fakeConnector{near}, ctx: ctx}
		c.Connect()
		if finished {
			c.Close()
		}
		cancel()
		if got := stillOpen(far); got != finished {
			t.Errorf("finished=%v: still open=%v", finished, got) // still tied to the tunnel's lifetime only while in use
		}
	}
}
