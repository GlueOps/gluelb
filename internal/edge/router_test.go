package edge

import (
	"errors"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type fakeTunnels map[string]bool

func (f fakeTunnels) Connected(k string) bool       { return f[k] }
func (f fakeTunnels) Dial(string) (net.Conn, error) { return nil, errors.New("no tunnel") }

func TestPort80(t *testing.T) {
	var fail error
	n := 0
	res := NewResolver(testConfig())
	res.query = fakeDNS(map[string]string{"up.captain.test": "a.id.e1.edge.test", "down.captain.test": "b.id.e1.edge.test", "x.other.test": "a.id.e1.edge.test", "leaving.captain.test": "a.id.e2.edge.test", "elsewhere.captain.test": "z.id.e2.edge.test"}, &fail, &n)
	r := NewRouter(testConfig(), res, fakeTunnels{"a.id": true})
	for host, want := range map[string][2]string{
		"up.captain.test":      {"302", "https://up.captain.test/p?q=1"},
		"up.captain.test:80":   {"302", "https://up.captain.test/p?q=1"},
		"down.captain.test":    {"502", "not connected"},
		"missing.captain.test": {"404", "has no DNS record"},
		"x.other.test":         {"404", "not allowed on this edge"},
		"192.0.2.1":            {"404", "not IPs"},
		// Moved to another edge: still served here while the cluster keeps its tunnel, for visitors with old DNS.
		"leaving.captain.test":   {"302", "https://leaving.captain.test"},
		"elsewhere.captain.test": {"404", "points to edge e2, but this is e1"},
	} {
		w := httptest.NewRecorder()
		q := httptest.NewRequest("GET", "/p?q=1", nil)
		q.Host = host
		r.ServeHTTP(w, q)
		if got := w.Body.String() + w.Header().Get("Location"); w.Result().Status[:3] != want[0] || !strings.Contains(got, want[1]) {
			t.Errorf("%s: %d %s", host, w.Code, got)
		}
	}
}

func TestConnectionLimits(t *testing.T) {
	cfg := testConfig()
	cfg.Limits.ConnsPerSource = 2
	l, _ := net.Listen("tcp4", "127.0.0.1:0")
	defer l.Close()
	go NewRouter(cfg, NewResolver(cfg), fakeTunnels{}).Serve(l)
	open := func() (net.Conn, bool) {
		c, err := net.Dial("tcp4", l.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		c.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		_, err = c.Read(make([]byte, 1))
		var ne net.Error
		return c, errors.As(err, &ne) && ne.Timeout() // still open
	}
	a, ok1 := open()
	_, ok2 := open()
	_, ok3 := open()
	if !ok1 || !ok2 || ok3 {
		t.Fatal(ok1, ok2, ok3)
	}
	a.Close()
	time.Sleep(200 * time.Millisecond)
	if _, ok := open(); !ok {
		t.Error("a closed connection still counts")
	}
}

func TestHealthChecksAreNotVisitors(t *testing.T) {
	visitor, edge := net.Pipe()
	visitor.Close()
	if host, _, err := NewRouter(testConfig(), nil, nil).handle(edge); host != "" || err != nil {
		t.Error(host, err)
	}
}

type dialTunnels struct{ key string }

func (d dialTunnels) Connected(k string) bool { return k == d.key }
func (d dialTunnels) Dial(k string) (net.Conn, error) {
	if k != d.key {
		return nil, errors.New("no tunnel")
	}
	a, _ := net.Pipe()
	return a, nil
}

func TestPreviousEdgeKeepsServing(t *testing.T) {
	var fail error
	n := 0
	res := NewResolver(testConfig())
	res.query = fakeDNS(map[string]string{"app.captain.test": "a.id.e2.edge.test", "www.stranger.test": "a.id.e2.edge.test"}, &fail, &n)
	if _, up, err := NewRouter(testConfig(), res, dialTunnels{"a.id"}).connect("app.captain.test"); err != nil || up == nil {
		t.Error("refused although its tunnel is up:", err)
	}
	if _, _, err := NewRouter(testConfig(), res, dialTunnels{"a.id"}).connect("www.stranger.test"); err == nil {
		t.Error("the allowed domains must still apply")
	}
	if _, _, err := NewRouter(testConfig(), res, dialTunnels{}).connect("app.captain.test"); err == nil || !strings.Contains(err.Error(), "points to edge e2") {
		t.Error(err)
	}
}
