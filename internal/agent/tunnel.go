package agent

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fatedier/frp/client"
	"github.com/fatedier/frp/pkg/config/source"
	v1 "github.com/fatedier/frp/pkg/config/v1"
	"github.com/fatedier/frp/pkg/msg"

	"github.com/glueops/gluelb/internal/identity"
	"github.com/glueops/gluelb/internal/names"
)

// tunnel is this node's connection to one edge.
type tunnel struct {
	svc   *client.Service
	lbs   []string
	hosts atomic.Pointer[string]
}

// connector ends the login connection with the tunnel. frp misses it if the tunnel is closed during a login, which would
// leave a session that attracts visitors but cannot serve them.
type connector struct {
	client.Connector
	ctx   context.Context
	login sync.Once
	stop  func() bool
}

func (c *connector) Connect() (net.Conn, error) {
	conn, err := c.Connector.Connect()
	if err == nil {
		c.login.Do(func() { c.stop = context.AfterFunc(c.ctx, func() { conn.Close() }) }) // the first connection is the login
	}
	return conn, err
}

// Close is called after every login attempt that fails or ends. Without letting go here, each one would stay in memory
// for as long as the tunnel exists, and a refused cluster retries every 10 seconds.
func (c *connector) Close() error {
	if c.stop != nil {
		c.stop()
	}
	return c.Connector.Close()
}

type tunnelConfig struct {
	zone, node, caFile string
	port               int
	resolve            func(ctx context.Context, host string) ([]string, error)
	key                ed25519.PrivateKey
	handle             func(lb string, c net.Conn)
}

func proxies(lbs []string) []v1.ProxyConfigurer {
	var out []v1.ProxyConfigurer
	for _, lb := range lbs {
		p := &v1.TCPMuxProxyConfig{}
		p.Name, p.Type, p.Multiplexer = lb, "tcpmux", string(v1.TCPMultiplexerHTTPConnect)
		p.Metadatas = map[string]string{"lb": lb}
		p.CustomDomains = []string{lb} // required by frp; the edge replaces it
		p.LocalPort = 1                // unused: connections go to handle
		out = append(out, p)
	}
	return out
}

func startTunnel(edge string, lbs, hosts []string, c tunnelConfig) (*tunnel, error) {
	t := &tunnel{lbs: lbs}
	t.setHosts(hosts)
	yes, no := true, false
	addr := names.Connect(edge, c.zone)
	common := &v1.ClientCommonConfig{
		ServerAddr:    addr,
		ServerPort:    c.port,
		User:          identity.ID(c.key.Public().(ed25519.PublicKey)) + "." + c.node,
		LoginFailExit: &no,
	}
	common.Transport.TCPMux = &no
	common.Transport.PoolCount = 2
	common.Transport.HeartbeatInterval = 5
	common.Transport.HeartbeatTimeout = 15
	common.Transport.DialServerKeepAlive = 30
	common.Transport.TLS.Enable = &yes
	common.Transport.TLS.ServerName = addr
	common.Transport.TLS.TrustedCaFile = c.caFile // without a CA file frp skips certificate verification
	ip := addr
	if err := common.Complete(); err != nil {
		return nil, err
	}
	src := source.NewConfigSource()
	if err := src.ReplaceAll(proxies(lbs), nil); err != nil {
		return nil, err
	}
	svc, err := client.NewService(client.ServiceOptions{
		Common:                 common,
		ConfigSourceAggregator: source.NewAggregator(src),
		// frp calls this right before building each login, so every (re)connect gets a fresh signature.
		ConnectorCreator: func(ctx context.Context, cc *v1.ClientCommonConfig) client.Connector {
			cc.Metadatas = identity.SignLogin(c.key, edge+"."+c.zone, time.Now())
			cc.Metadatas["hosts"] = *t.hosts.Load()
			// Every visitor needs a new connection to the edge, so look the edge up once per login instead of each time:
			// otherwise a slow or failing cluster DNS breaks visitors while the tunnel looks healthy.
			rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			if ips, err := c.resolve(rctx, addr+"."); err == nil && len(ips) > 0 {
				ip = ips[0]
			} else {
				slog.Warn("cannot look up edge, using its last address", "edge", edge, "address", ip, "err", err)
			}
			own := *cc // the previous login's connector may still be reading its copy
			own.ServerAddr = ip
			return &connector{Connector: client.NewConnector(ctx, &own), ctx: ctx}
		},
		HandleWorkConnCb: func(p *v1.ProxyBaseConfig, conn net.Conn, _ *msg.StartWorkConn) bool {
			c.handle(p.Metadatas["lb"], conn)
			return false
		},
	})
	if err != nil {
		return nil, err
	}
	go func() {
		if err := svc.Run(context.Background()); err != nil {
			slog.Error("tunnel stopped", "edge", edge, "err", err)
		}
	}()
	t.svc = svc
	return t, nil
}

// setHosts changes the hostnames offered as proof from the next login on.
func (t *tunnel) setHosts(hosts []string) {
	h := strings.Join(hosts, ",")
	t.hosts.Store(&h)
}

func (t *tunnel) update(lbs []string) error {
	if err := t.svc.UpdateAllConfigurer(proxies(lbs), nil); err != nil {
		return err
	}
	t.lbs = lbs
	return nil
}

func (t *tunnel) running() bool {
	for _, lb := range t.lbs {
		if st, ok := t.svc.StatusExporter().GetProxyStatus(lb); !ok || st.Phase != "running" {
			return false
		}
	}
	return true
}

// syncTunnels makes the running tunnels match want (edge -> load balancers this node can serve). Closing a tunnel stops
// new visitors; open connections have their own sockets and carry on.
func (a *Agent) syncTunnels(want, hosts map[string][]string) {
	for edge, t := range a.tunnels {
		if len(want[edge]) == 0 {
			slog.Info("withdrawn", "edge", edge)
			t.svc.Close()
			delete(a.tunnels, edge)
			mTunnel.DeleteLabelValues(edge)
		}
	}
	for _, edge := range slices.Sorted(maps.Keys(want)) {
		lbs := want[edge]
		slices.Sort(lbs)
		t := a.tunnels[edge]
		var err error
		if t == nil {
			if t, err = startTunnel(edge, lbs, hosts[edge], a.tcfg); err == nil {
				a.tunnels[edge] = t
			}
		} else if t.setHosts(hosts[edge]); slices.Equal(t.lbs, lbs) {
			continue
		} else {
			err = t.update(lbs)
		}
		if err != nil {
			slog.Error("update tunnel", "edge", edge, "err", err)
			continue // the next regular pass retries
		}
		slog.Info("serving", "edge", edge, "loadBalancers", fmt.Sprint(lbs))
	}
}
