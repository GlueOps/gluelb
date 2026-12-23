// Package agent runs on every node: it keeps tunnels to the edges and connects visitors to ingress pods on its own node.
package agent

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/kubernetes"
	corelisters "k8s.io/client-go/listers/core/v1"
	discoverylisters "k8s.io/client-go/listers/discovery/v1"

	"github.com/glueops/gluelb/internal/identity"
	"github.com/glueops/gluelb/internal/kube"
	"github.com/glueops/gluelb/internal/metrics"
	"github.com/glueops/gluelb/internal/names"
	"github.com/glueops/gluelb/internal/wire"
)

const (
	idleTimeout = 15 * time.Minute
	drain       = 25 * time.Second  // must stay below the pod's termination grace period, or cleanup never runs
	readyAddr   = "127.0.0.1:27071" // below the ephemeral and NodePort ranges
	// checkEvery bounds how long visitors on this node fail after something removes the network rules.
	checkEvery = 10 * time.Second
	// moveGrace keeps a load balancer reachable on its previous edge while DNS changes.
	moveGrace = 10 * time.Minute
)

type Config struct {
	Zone, Node, NodeIP, CAFile, KeyFile string
	MetricsAddr                         string
	Select                              kube.Selector
}

type Agent struct {
	cfg      Config
	id       string
	tcfg     tunnelConfig
	services corelisters.ServiceLister
	slices   discoverylisters.EndpointSliceLister
	tunnels  map[string]*tunnel
	history  map[string]map[string]time.Time // lb -> edge -> when it was last its edge
	proofs   map[string]string               // proof hostname -> address its DNS should lead to
	active   atomic.Int64
	ready    atomic.Bool
	warned   map[string]bool

	mu   sync.RWMutex
	pods map[string][]string // lb -> ready pods on this node
}

func Run(ctx context.Context, cfg Config, kc kubernetes.Interface) error {
	raw, err := os.ReadFile(cfg.KeyFile)
	if err != nil {
		return err
	}
	key, err := identity.ParseSeed(string(raw))
	if err != nil {
		return err
	}
	if _, err := os.Stat(cfg.CAFile); err != nil {
		return fmt.Errorf("CA file: %w", err)
	}
	if err := metrics.Serve(cfg.MetricsAddr, collectors...); err != nil {
		return err
	}
	teardownNetwork()
	defer teardownNetwork()
	if _, err := ensureNetwork(); err != nil {
		return err
	}

	f := informers.NewSharedInformerFactory(kc, 10*time.Minute)
	a := &Agent{
		cfg:      cfg,
		id:       identity.ID(key.Public().(ed25519.PublicKey)),
		services: f.Core().V1().Services().Lister(),
		slices:   f.Discovery().V1().EndpointSlices().Lister(),
		tunnels:  map[string]*tunnel{},
		history:  map[string]map[string]time.Time{},
		warned:   map[string]bool{},
	}
	a.tcfg = tunnelConfig{zone: cfg.Zone, node: cfg.Node, caFile: cfg.CAFile, port: names.TunnelPort, key: key, handle: a.handle, resolve: net.DefaultResolver.LookupHost}
	changed, err := kube.Watch(ctx, f, f.Core().V1().Services().Informer(), f.Discovery().V1().EndpointSlices().Informer())
	if err != nil {
		return err
	}
	l, err := net.Listen("tcp4", readyAddr)
	if err != nil {
		return err
	}
	defer l.Close()
	go http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if !a.ready.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	slog.Info("agent started", "id", a.id, "node", cfg.Node)
	check := time.NewTicker(checkEvery)
	defer check.Stop()
	status := time.NewTicker(time.Second)
	defer status.Stop()
	networkOK, connected := true, false
	for {
		if networkOK {
			a.reconcile(time.Now())
		} else {
			a.syncTunnels(nil, nil) // visitors would only time out here, so leave them to other nodes
		}
	wait:
		// Only a new agent has to prove itself. If an edge outage made running agents unready, Kubernetes would replace all
		// of them at once in the next upgrade. Without network rules there are no tunnels, which would count as success.
		connected = connected || networkOK && a.anyRunning()
		a.report(networkOK)
		a.ready.Store(networkOK && (connected || a.waitingForDNS(ctx)))
		select {
		case <-ctx.Done():
			a.shutdown()
			return nil
		case <-status.C:
			goto wait
		case <-check.C:
			repaired, err := ensureNetwork()
			if networkOK = err == nil; err != nil {
				slog.Error("cannot restore network rules, withdrawing this node", "err", err)
			} else if repaired {
				mRepairs.Inc()
				slog.Warn("network rules had been removed by something else and are restored")
			}
		case <-changed:
			time.Sleep(200 * time.Millisecond) // batch bursts of events
		}
	}
}

// report publishes this node's state.
func (a *Agent) report(networkOK bool) {
	ok := 0.0
	if networkOK {
		ok = 1
	}
	mNetwork.Set(ok)
	for edge, t := range a.tunnels {
		up := 0.0
		if t.running() {
			up = 1
		}
		mTunnel.WithLabelValues(edge).Set(up)
	}
}

// anyRunning is enough to show that this version can connect; one edge being down must not block an upgrade.
func (a *Agent) anyRunning() bool {
	for _, t := range a.tunnels {
		if t.running() {
			return true
		}
	}
	return len(a.tunnels) == 0
}

// waitingForDNS reports whether edges refuse this cluster only because its records do not exist yet. That must not hold
// up a rollout, since external-dns may itself be waiting for it. A lookup that fails in any other way does.
func (a *Agent) waitingForDNS(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	for host, addr := range a.proofs {
		got, err := net.DefaultResolver.LookupCNAME(ctx, host+".")
		var dnsErr *net.DNSError
		if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
			continue
		}
		if err != nil || names.Normalize(got) == addr {
			return false
		}
	}
	return true
}

func (a *Agent) reconcile(now time.Time) {
	svcs, err := a.services.List(labels.Everything())
	if err != nil {
		slog.Error("list services", "err", err)
		return
	}
	a.syncTunnels(a.plan(svcs, now))
}

// plan works out which load balancers this node serves on which edges, and the hostnames that prove it may.
func (a *Agent) plan(svcs []*corev1.Service, now time.Time) (want, hosts map[string][]string) {
	want, hosts = map[string][]string{}, map[string][]string{}
	pods := map[string][]string{}
	proofs := map[string]string{}
	seen := map[string]bool{}
	for _, s := range svcs {
		ours, allowed := a.cfg.Select.Claims(s)
		port, ok := kube.HTTPS(s)
		if !ours || !allowed || !ok || s.DeletionTimestamp != nil {
			continue
		}
		// The controller chooses the edge by writing the Service's address.
		host := kube.Hostname(s)
		addr, ok := names.Parse(host, a.cfg.Zone)
		lb := names.LB(s.Namespace, s.Name)
		if !ok || addr.ID != a.id || addr.LB != lb {
			continue
		}
		seen[lb] = true
		edges := a.edgesFor(lb, addr.Edge, now)
		p := a.localPods(s, port)
		if len(p) == 0 {
			continue
		}
		pods[lb] = p
		for _, e := range edges {
			want[e] = append(want[e], lb)
			hosts[e] = append(hosts[e], kube.ProofHosts(s)...)
		}
		for _, h := range kube.ProofHosts(s) {
			proofs[names.Normalize(h)] = names.Normalize(host)
		}
	}
	for lb := range a.history {
		if !seen[lb] {
			delete(a.history, lb)
		}
	}
	a.proofs = proofs
	a.mu.Lock()
	a.pods = pods
	a.mu.Unlock()
	return want, hosts
}

// edgesFor returns the current edge and any the load balancer left less than moveGrace ago.
func (a *Agent) edgesFor(lb, cur string, now time.Time) []string {
	if a.history[lb] == nil {
		a.history[lb] = map[string]time.Time{}
	}
	a.history[lb][cur] = now
	maps.DeleteFunc(a.history[lb], func(_ string, last time.Time) bool { return now.Sub(last) > moveGrace })
	return slices.Sorted(maps.Keys(a.history[lb]))
}

func (a *Agent) localPods(s *corev1.Service, port corev1.ServicePort) []string {
	list, err := a.slices.EndpointSlices(s.Namespace).List(labels.Set{discoveryv1.LabelServiceName: s.Name}.AsSelector())
	if err != nil {
		slog.Error("list endpoints", "service", s.Name, "err", err)
	}
	var out []string
	for _, es := range list {
		if es.AddressType != discoveryv1.AddressTypeIPv4 {
			continue
		}
		for _, p := range es.Ports {
			if p.Port == nil || p.Name == nil || *p.Name != port.Name {
				continue
			}
			for _, e := range es.Endpoints {
				if e.NodeName == nil || *e.NodeName != a.cfg.Node || len(e.Addresses) == 0 || (e.Conditions.Ready != nil && !*e.Conditions.Ready) {
					continue
				}
				if e.Addresses[0] == a.cfg.NodeIP {
					if k := s.Namespace + "/" + s.Name; !a.warned[k] {
						a.warned[k] = true
						slog.Error("ingress pods with hostNetwork are not supported, skipping them", "service", k)
					}
					continue
				}
				out = append(out, net.JoinHostPort(e.Addresses[0], fmt.Sprint(*p.Port)))
			}
		}
	}
	slices.Sort(out)
	return out
}

// handle serves one visitor connection that arrived through a tunnel.
func (a *Agent) handle(lb string, c net.Conn) {
	defer c.Close()
	a.active.Add(1)
	mActive.Inc()
	defer func() {
		a.active.Add(-1)
		mActive.Dec()
	}()
	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	h, err := wire.Read(c)
	if err != nil {
		if errors.Is(err, wire.ErrVersion) {
			slog.Error("connection dropped", "err", err)
		}
		return
	}
	c.SetReadDeadline(time.Time{})
	// Second check, independent of the edge's routing: never accept another cluster's connection.
	if h.Target != lb+"."+a.id {
		mConns.WithLabelValues("misrouted").Inc()
		slog.Error("MISROUTED connection dropped", "target", h.Target, "want", lb+"."+a.id)
		return
	}
	src := h.Src.Addr()
	if src.IsLoopback() || src.IsUnspecified() || src.IsMulticast() {
		slog.Warn("bad visitor address", "src", src)
		return
	}
	a.mu.RLock()
	pods := a.pods[lb]
	a.mu.RUnlock()
	for _, i := range rand.Perm(len(pods)) {
		pod, err := dialAs(src, pods[i])
		if err != nil {
			slog.Warn("connect to pod", "pod", pods[i], "err", err)
			continue
		}
		mConns.WithLabelValues("served").Inc()
		wire.Pipe(c, pod, idleTimeout, nil)
		return
	}
	mConns.WithLabelValues("no_pod").Inc()
	slog.Warn("no reachable pod on this node", "lb", lb)
}

// shutdown stops taking new connections, then gives open ones time to finish.
func (a *Agent) shutdown() {
	a.syncTunnels(nil, nil)
	for end := time.Now().Add(drain); a.active.Load() > 0 && time.Now().Before(end); {
		time.Sleep(200 * time.Millisecond)
	}
}
