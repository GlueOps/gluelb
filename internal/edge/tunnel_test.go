package edge

import (
	"crypto/ed25519"
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/fatedier/frp/pkg/msg"
	plugin "github.com/fatedier/frp/pkg/plugin/server"

	"github.com/glueops/gluelb/internal/identity"
)

func TestHookIgnoresWhatTheClientClaims(t *testing.T) {
	cfg := testConfig()
	cfg.AllowDomains = []string{"*"}
	tun := &Tunnels{cfg: cfg, active: map[string]map[string]bool{}}
	pub, key, _ := ed25519.GenerateKey(nil)
	id := identity.ID(pub)
	js := func(v any) []byte { b, _ := json.Marshal(v); return b }

	l := plugin.LoginContent{Login: msg.Login{RunID: "victim-session", Metas: identity.SignLogin(key, "e1.edge.test", time.Now())}}
	l.Metas["id"] = "victim"
	res, err := tun.login(js(l))
	if err != nil {
		t.Fatal(err)
	}
	got := res.Content.(plugin.LoginContent)
	if got.Metas["id"] != id || got.RunID == "victim-session" {
		t.Fatal("took over another session or ID", got.RunID, got.Metas)
	}

	user := plugin.UserInfo{Metas: got.Metas}
	mk := func(typ, name, lb string) plugin.NewProxyContent {
		return plugin.NewProxyContent{User: user, NewProxy: msg.NewProxy{ProxyName: name, ProxyType: typ, Metas: map[string]string{"lb": lb},
			CustomDomains: []string{"web.victim"}, Group: "web.victim", GroupKey: "web.victim", RemotePort: 20000}}
	}
	res, err = tun.newProxy(js(mk("tcpmux", id+".n.web", "web")))
	if err != nil {
		t.Fatal(err)
	}
	p := res.Content.(plugin.NewProxyContent)
	if len(p.CustomDomains) != 1 || p.CustomDomains[0] != "web."+id || p.Group != "web."+id || p.RemotePort != 0 {
		t.Error("client chose its own route", p.NewProxy)
	}
	for name, c := range map[string]plugin.NewProxyContent{
		"other tunnel types": mk("tcp", id+".n.web", "web"), "https": mk("https", id+".n.web", "web"),
		"another cluster's name": mk("tcpmux", "victim.n.web", "web"), "dots in the name": mk("tcpmux", id+".n.x", "web.victim"),
		"wildcard": mk("tcpmux", id+".n.x", "*"), "no name": mk("tcpmux", id+".n.x", ""),
	} {
		if _, err := tun.newProxy(js(c)); err == nil {
			t.Error("accepted", name)
		}
	}
	tun.newProxy(js(mk("tcpmux", id+".n.web2", "web2")))
	if _, err := tun.newProxy(js(mk("tcpmux", id+".n.web3", "web3"))); err == nil {
		t.Error("load balancer limit not enforced")
	}
	tun.closeProxy(js(plugin.CloseProxyContent{CloseProxy: msg.CloseProxy{ProxyName: id + ".n.web2"}}))
	if _, err := tun.newProxy(js(mk("tcpmux", id+".n.web3", "web3"))); err != nil {
		t.Error("closed load balancer still counts:", err)
	}
}

func TestOnlyClustersInAllowedDomainsConnect(t *testing.T) {
	_, key, _ := ed25519.GenerateKey(nil)
	id := identity.ID(key.Public().(ed25519.PublicKey))
	rec := map[string]string{
		"public.captain.test":       "web-1." + id + ".e1.edge.test",
		"other.captain.test":        "web-1.someoneelse.e1.edge.test",
		"www.stranger.test":         "web-1." + id + ".e1.edge.test",
		"elsewhere.captain.test":    "web-1." + id + ".e2.edge.test",
		"gluelb-check.captain.test": "public.captain.test",
	}
	var fail error
	n := 0
	res := NewResolver(testConfig())
	res.query = fakeDNS(rec, &fail, &n)
	tun := &Tunnels{cfg: testConfig(), res: res, active: map[string]map[string]bool{}}
	for hosts, want := range map[string]string{
		"public.captain.test":                      "",
		"missing.captain.test,public.captain.test": "",
		"gluelb-check.captain.test":                "",
		"":                                         "no hostname to check",
		"missing.captain.test":                     "no DNS record",
		"other.captain.test":                       "different cluster",
		"www.stranger.test":                        "not allowed on this edge",
		"elsewhere.captain.test":                   "",              // moving here: DNS still names its previous edge
		"a.x,b.x,c.x,d.x,e.x,public.captain.test":  "no DNS record", // only the first few are looked up
		"web-1." + id + ".e1.edge.test":            "only for CNAME",
	} {
		m := identity.SignLogin(key, "e1.edge.test", time.Now())
		m["hosts"] = hosts
		b, _ := json.Marshal(plugin.LoginContent{Login: msg.Login{Metas: m}})
		_, err := tun.login(b)
		if (want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), want)) {
			t.Errorf("%q: got %v, want %q", hosts, err, want)
		}
	}
}

func TestStuckTunnelServerIsReported(t *testing.T) {
	old := muxTimeout
	muxTimeout = 50 * time.Millisecond
	defer func() { muxTimeout = old }()
	l, _ := net.Listen("tcp4", "127.0.0.1:0") // accepts in the kernel but never answers, like frps after its listener quit
	defer l.Close()
	tun := &Tunnels{muxAddr: l.Addr().String(), dead: make(chan error, 1)}
	for i := range 3 {
		if len(tun.dead) != 0 {
			t.Fatal("gave up after", i)
		}
		if _, err := tun.Dial("a.b"); err == nil {
			t.Fatal("dial succeeded")
		}
	}
	if len(tun.dead) != 1 {
		t.Error("a dead tunnel server went unnoticed")
	}
}
