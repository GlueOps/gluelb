package edge

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	v1 "github.com/fatedier/frp/pkg/config/v1"
	plugin "github.com/fatedier/frp/pkg/plugin/server"
	"github.com/fatedier/frp/pkg/util/util"
	"github.com/fatedier/frp/server"

	"github.com/glueops/gluelb/internal/identity"
	"github.com/glueops/gluelb/internal/kube"
	"github.com/glueops/gluelb/internal/names"
)

const maxProofHosts = 5

// frps answers here at once, before it needs an agent.
var muxTimeout = 5 * time.Second

// Tunnels runs frps in this process. Load balancers are reached by name ("<lb>.<id>"), never by port,
// so one cluster's connections cannot end up on a port that now belongs to another.
type Tunnels struct {
	cfg     *Config
	muxAddr string
	res     *Resolver
	frps    *server.Service
	hookL   net.Listener
	agents  *limiter
	stuck   atomic.Int32
	dead    chan error
	mu      sync.Mutex
	active  map[string]map[string]bool // key -> frp proxy names
}

func freePort() (int, error) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

func NewTunnels(cfg *Config, res *Resolver) (*Tunnels, error) {
	t := &Tunnels{cfg: cfg, res: res, dead: make(chan error, 2), active: map[string]map[string]bool{}}
	hook, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	t.hookL = hook
	go http.Serve(hook, http.HandlerFunc(t.hook))
	port, err := freePort()
	if err != nil {
		return nil, err
	}
	t.muxAddr = fmt.Sprintf("127.0.0.1:%d", port)
	no := false
	c := &v1.ServerConfig{
		BindAddr:              "127.0.0.1",
		ProxyBindAddr:         "127.0.0.1",
		TCPMuxHTTPConnectPort: port,
		UserConnTimeout:       5,
		HTTPPlugins: []v1.HTTPPluginOptions{{
			Name: "ownership", Addr: hook.Addr().String(), Path: "/", Ops: []string{"Login", "NewProxy", "CloseProxy"},
		}},
	}
	c.Transport.TCPMux = &no
	c.Transport.HeartbeatTimeout = 15
	c.Transport.TLS.Force = true
	c.Transport.TLS.CertFile, c.Transport.TLS.KeyFile = cfg.TLSCert, cfg.TLSKey
	if err := c.Complete(); err != nil {
		return nil, err
	}
	// frps has no connection limits, so agents connect to our own listener. The port it insists on is unused.
	c.BindPort = 0
	// Every visitor uses a connection here, and a burst briefly more than one.
	if t.agents, err = listen(cfg.Listen, cfg.TunnelPort, "7000_stranger", 2*cfg.Limits.Conns); err != nil {
		return nil, err
	}
	if t.frps, err = server.NewService(c); err != nil {
		t.agents.Close()
		return nil, err
	}
	return t, nil
}

func (t *Tunnels) Run(ctx context.Context) {
	go func() {
		t.frps.HandleListener(t.agents, false)
		t.dead <- errors.New("stopped accepting clusters")
	}()
	t.frps.Run(ctx)
}

func (t *Tunnels) Connected(key string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.active[key]) > 0
}

// Dial opens a stream to a load balancer. It fails if no agent serves it.
func (t *Tunnels) Dial(key string) (net.Conn, error) {
	c, err := net.DialTimeout("tcp4", t.muxAddr, 2*time.Second)
	if err != nil {
		return nil, err
	}
	c.SetDeadline(time.Now().Add(muxTimeout))
	if _, err = fmt.Fprintf(c, "CONNECT %s:443 HTTP/1.1\r\nHost: %s:443\r\n\r\n", key, key); err == nil {
		// Read byte by byte: anything after the blank line belongs to the stream.
		var resp *http.Response
		if resp, err = http.ReadResponse(bufio.NewReader(oneByte{c}), &http.Request{Method: "CONNECT"}); err == nil && resp.StatusCode != 200 {
			err = fmt.Errorf("no tunnel for %s", key)
		}
	}
	if errors.Is(err, os.ErrDeadlineExceeded) {
		// frps stops accepting here for good after running out of file descriptors, while everything else looks fine.
		if t.stuck.Add(1) == 3 {
			t.dead <- errors.New("tunnel server stopped answering")
		}
	} else {
		t.stuck.Store(0)
	}
	if err != nil {
		c.Close()
		return nil, err
	}
	c.SetDeadline(time.Time{})
	return c, nil
}

type oneByte struct{ r io.Reader }

func (o oneByte) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	return o.r.Read(p[:1])
}

// hook answers frps before it accepts a login or a tunnel.
func (t *Tunnels) hook(w http.ResponseWriter, r *http.Request) {
	var q struct {
		Op      string
		Content json.RawMessage
	}
	err := json.NewDecoder(r.Body).Decode(&q)
	var res *plugin.Response
	if err == nil {
		switch q.Op {
		case "Login":
			res, err = t.login(q.Content)
		case "NewProxy":
			res, err = t.newProxy(q.Content)
		case "CloseProxy":
			res = t.closeProxy(q.Content)
		default:
			err = fmt.Errorf("unexpected operation %q", q.Op)
		}
	}
	if err != nil {
		if q.Op == "Login" {
			mLogins.WithLabelValues("refused").Inc()
		}
		slog.Warn("rejected", "op", q.Op, "reason", err)
		res = &plugin.Response{Reject: true, RejectReason: err.Error()}
	}
	json.NewEncoder(w).Encode(res)
}

func (t *Tunnels) login(raw []byte) (*plugin.Response, error) {
	var c plugin.LoginContent
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, err
	}
	id, err := identity.VerifyLogin(c.Metas, t.cfg.Name+"."+t.cfg.Zone, time.Now())
	if err != nil {
		return nil, fmt.Errorf("login from %s: %w", c.ClientAddress, err)
	}
	if err := t.belongs(id, c.Metas["hosts"]); err != nil {
		return nil, fmt.Errorf("cluster %s from %s: %w", id, c.ClientAddress, err)
	}
	// frps lets a login take over any session whose run ID it names, so keep run IDs inside the cluster's own ID.
	if !strings.HasPrefix(c.RunID, id+"-") {
		rnd, err := util.RandID()
		if err != nil {
			return nil, err
		}
		c.RunID = id + "-" + rnd
	}
	// Later hooks see these metas instead of what the client sent.
	c.Metas = map[string]string{"id": id}
	t.agents.loggedIn(c.ClientAddress)
	mLogins.WithLabelValues("accepted").Inc()
	slog.Info("cluster connected", "id", id, "node", c.User, "from", c.ClientAddress)
	return &plugin.Response{Content: c}, nil
}

// belongs checks that a hostname in an allowed domain points at this cluster, which only that domain's owner can arrange.
// It may name another edge: a load balancer that moves connects to its new edge before DNS changes.
func (t *Tunnels) belongs(id, hosts string) error {
	if slices.Contains(t.cfg.AllowDomains, "*") {
		return nil
	}
	if hosts == "" {
		return errors.New("no hostname to check: set the external-dns or " + kube.HostnameAnnotation + " annotation on the Service")
	}
	list := strings.Split(hosts, ",")
	list = list[:min(len(list), maxProofHosts)]
	why := ""
	for _, h := range list {
		h = names.Normalize(h)
		if len(h) > 253 {
			continue
		}
		r := t.res.Recheck(h)
		if r.Problem == "" && r.ID == id {
			return nil
		}
		if why = r.Problem; why == "" {
			why = h + " points to a different cluster"
		}
	}
	return errors.New("not allowed to connect until DNS shows it belongs here: " + why)
}

func (t *Tunnels) newProxy(raw []byte) (*plugin.Response, error) {
	var c plugin.NewProxyContent
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, err
	}
	id := c.User.Metas["id"]
	if id == "" || c.ProxyType != "tcpmux" {
		return nil, fmt.Errorf("tunnel type %q is not allowed", c.ProxyType)
	}
	// frps proxy names are global, so without the ID two clusters could block each other.
	if !strings.HasPrefix(c.ProxyName, id+".") {
		return nil, fmt.Errorf("tunnel name %q does not start with the cluster ID", c.ProxyName)
	}
	lb := c.Metas["lb"]
	if lb == "" || len(lb) > 63 || strings.ContainsAny(lb, ".*: ") {
		return nil, fmt.Errorf("bad load balancer name %q", lb)
	}
	key := names.Address{LB: lb, ID: id}.Key()
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.active[key] == nil {
		n := 0
		for k := range t.active {
			if strings.HasSuffix(k, "."+id) {
				n++
			}
		}
		if n >= t.cfg.Limits.LBsPerCluster {
			return nil, fmt.Errorf("cluster %s already has %d load balancers on this edge", id, n)
		}
		t.active[key] = map[string]bool{}
	}
	t.active[key][c.ProxyName] = true
	mLBs.Set(float64(len(t.active)))
	// Rebuild the message so nothing else the client asked for gets through.
	p := c.NewProxy
	c.NewProxy = plugin.NewProxyContent{}.NewProxy
	c.ProxyName, c.ProxyType, c.Multiplexer = p.ProxyName, p.ProxyType, string(v1.TCPMultiplexerHTTPConnect)
	c.CustomDomains, c.Group, c.GroupKey = []string{key}, key, key
	return &plugin.Response{Content: c}, nil
}

func (t *Tunnels) closeProxy(raw []byte) *plugin.Response {
	var c plugin.CloseProxyContent
	if json.Unmarshal(raw, &c) == nil {
		t.mu.Lock()
		for k, p := range t.active {
			if delete(p, c.ProxyName); len(p) == 0 {
				delete(t.active, k)
			}
		}
		mLBs.Set(float64(len(t.active)))
		t.mu.Unlock()
	}
	return &plugin.Response{Unchange: true}
}

func (t *Tunnels) Close() error {
	t.hookL.Close()
	t.agents.Close()
	return t.frps.Close()
}
