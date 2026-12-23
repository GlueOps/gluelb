// Package controller gives each opted-in Service an edge and publishes its address.
package controller

import (
	"context"
	"crypto/ed25519"
	"log/slog"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	typedcorev1 "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/tools/record"

	"github.com/glueops/gluelb/internal/identity"
	"github.com/glueops/gluelb/internal/kube"
	"github.com/glueops/gluelb/internal/metrics"
	"github.com/glueops/gluelb/internal/names"
)

type Config struct {
	Zone, Namespace, Secret string
	MetricsAddr             string
	CreateKey               bool
	Select                  kube.Selector
	Interval                time.Duration
}

type controller struct {
	cfg    Config
	kc     kubernetes.Interface
	id     string
	events record.EventRecorder
	said   map[string]said   // last event per Service
	last   map[string]string // last address per Service, in case something else clears the status
	pool   []string
}

type said struct {
	text string
	at   time.Time
}

// repeatAfter keeps the reason for a pending Service visible: Kubernetes deletes Events after an hour by default.
const repeatAfter = 30 * time.Minute

func Run(ctx context.Context, cfg Config, kc kubernetes.Interface) error {
	if err := metrics.Serve(cfg.MetricsAddr, collectors...); err != nil {
		return err
	}
	seed, err := EnsureKey(ctx, kc, cfg.Namespace, cfg.Secret, cfg.CreateKey)
	if err != nil {
		return err
	}
	key, err := identity.ParseSeed(seed)
	if err != nil {
		return err
	}
	b := record.NewBroadcaster()
	b.StartRecordingToSink(&typedcorev1.EventSinkImpl{Interface: kc.CoreV1().Events("")})
	defer b.Shutdown()
	c := &controller{
		cfg: cfg, kc: kc, id: identity.ID(key.Public().(ed25519.PublicKey)),
		events: b.NewRecorder(scheme.Scheme, corev1.EventSource{Component: "gluelb"}),
		said:   map[string]said{}, last: map[string]string{},
	}
	f := informers.NewSharedInformerFactory(kc, 10*time.Minute)
	lister := f.Core().V1().Services().Lister()
	changed, err := kube.Watch(ctx, f, f.Core().V1().Services().Informer())
	if err != nil {
		return err
	}
	slog.Info("controller ready", "id", c.id, "zone", cfg.Zone)
	c.refreshPool(ctx)
	t := time.NewTicker(cfg.Interval)
	defer t.Stop()
	for {
		svcs, err := lister.List(labels.Everything())
		if err != nil {
			return err
		}
		c.reconcile(ctx, svcs)
		select {
		case <-ctx.Done():
			return nil
		case <-changed:
		case <-t.C:
			c.refreshPool(ctx)
		}
	}
}

func (c *controller) refreshPool(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	edges, err := discover(ctx, c.cfg.Zone)
	if err != nil {
		slog.Warn("cannot list edges, keeping the last known pool", "known", len(c.pool), "err", err)
	} else if !slices.Equal(edges, c.pool) {
		slog.Info("edge pool", "edges", edges)
		c.pool = edges
	}
	mEdges.Set(float64(len(c.pool)))
}

func (c *controller) say(s *corev1.Service, kind, reason, text string) {
	k := s.Namespace + "/" + s.Name
	if last := c.said[k]; last.text == reason+text && (kind == corev1.EventTypeNormal || time.Since(last.at) < repeatAfter) {
		return
	}
	c.said[k] = said{reason + text, time.Now()}
	slog.Info(reason, "service", k, "message", text)
	c.events.Event(s, kind, reason, text)
}

func (c *controller) reconcile(ctx context.Context, svcs []*corev1.Service) {
	var lbs []lbState
	byName := map[string]*corev1.Service{}
	seen := map[string]bool{}
	for _, s := range svcs {
		ours, allowed := c.cfg.Select.Claims(s)
		if !ours || s.DeletionTimestamp != nil {
			continue
		}
		seen[s.Namespace+"/"+s.Name] = true
		if _, ok := kube.HTTPS(s); !ok {
			c.say(s, corev1.EventTypeWarning, "UnsupportedPorts", "gluelb only serves TCP port 443 (port 80 is redirected), and this Service has no port 443")
			continue
		}
		if !allowed {
			c.say(s, corev1.EventTypeWarning, "NamespaceNotAllowed", "namespace "+s.Namespace+" is not in gluelb's allowed namespaces")
			continue
		}
		lb := names.LB(s.Namespace, s.Name)
		st := lbState{Name: lb}
		for _, h := range []string{kube.Hostname(s), c.last[lb]} {
			if a, ok := names.Parse(h, c.cfg.Zone); ok && a.ID == c.id && a.LB == lb {
				st.Edge = a.Edge
				break
			}
		}
		lbs = append(lbs, st)
		byName[lb] = s
	}
	for k := range c.said {
		if !seen[k] {
			delete(c.said, k)
		}
	}
	for k := range c.last {
		if byName[k] == nil {
			delete(c.last, k)
		}
	}
	if len(c.pool) == 0 {
		mLBs.WithLabelValues("assigned").Set(0)
		mLBs.WithLabelValues("pending").Set(float64(len(lbs)))
		for _, s := range byName {
			c.say(s, corev1.EventTypeWarning, "NoEdges", "no edges found in DNS at _gluelb._tcp."+c.cfg.Zone)
		}
		return
	}
	// Those with an address first, then oldest first, so a new load balancer never displaces an existing one.
	slices.SortFunc(lbs, func(a, b lbState) int {
		if (a.Edge == "") != (b.Edge == "") {
			if a.Edge != "" {
				return -1
			}
			return 1
		}
		sa, sb := byName[a.Name], byName[b.Name]
		if d := sa.CreationTimestamp.Compare(sb.CreationTimestamp.Time); d != 0 {
			return d
		}
		return strings.Compare(a.Name, b.Name)
	})
	edges, pending := assign(lbs, c.pool)
	mLBs.WithLabelValues("assigned").Set(float64(len(lbs) - len(pending)))
	mLBs.WithLabelValues("pending").Set(float64(len(pending)))
	for _, lb := range lbs {
		s := byName[lb.Name]
		if why := pending[lb.Name]; why != "" {
			c.say(s, corev1.EventTypeWarning, "Pending", why)
		}
		e := edges[lb.Name]
		if e == "" {
			continue
		}
		host := names.Address{LB: lb.Name, ID: c.id, Edge: e}.Host(c.cfg.Zone)
		c.last[lb.Name] = host
		if kube.Hostname(s) == host {
			continue
		}
		s = s.DeepCopy()
		s.Status.LoadBalancer.Ingress = []corev1.LoadBalancerIngress{{Hostname: host}}
		if _, err := c.kc.CoreV1().Services(s.Namespace).UpdateStatus(ctx, s, metav1.UpdateOptions{}); err != nil {
			slog.Warn("publish address", "service", s.Namespace+"/"+s.Name, "err", err)
			continue
		}
		text := "published " + host
		if lb.Edge != "" && lb.Edge != e {
			text = "moved from edge " + lb.Edge + ": " + text
		}
		c.say(s, corev1.EventTypeNormal, "Published", text)
	}
}
