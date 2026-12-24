package edge

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/glueops/gluelb/internal/metrics"
	"github.com/glueops/gluelb/internal/names"
	"github.com/glueops/gluelb/internal/wire"
)

const (
	alertInternalError    = 80
	alertUnrecognizedName = 112
	maxHello              = 32 << 10
)

type tunnels interface {
	Dial(key string) (net.Conn, error)
	Connected(key string) bool
}

type Router struct {
	cfg *Config
	res *Resolver
	tun tunnels

	mu      sync.Mutex
	total   int
	sources map[netip.Addr]int
	ids     map[string]int
	warned  time.Time
}

func NewRouter(cfg *Config, res *Resolver, tun tunnels) *Router {
	return &Router{cfg: cfg, res: res, tun: tun, sources: map[netip.Addr]int{}, ids: map[string]int{}}
}

func acquire[K comparable](m map[K]int, k K, limit int) bool {
	if m[k] >= limit {
		return false
	}
	m[k]++
	return true
}

func release[K comparable](m map[K]int, k K) {
	if m[k]--; m[k] <= 0 {
		delete(m, k)
	}
}

// Serve accepts TLS connections until the listener closes.
func (r *Router) Serve(l net.Listener) error {
	for {
		c, err := l.Accept()
		if errors.Is(err, net.ErrClosed) {
			return nil
		}
		if err != nil {
			slog.Error("accept", "err", err)
			time.Sleep(50 * time.Millisecond) // usually out of file descriptors
			continue
		}
		src := c.RemoteAddr().(*net.TCPAddr).AddrPort().Addr().Unmap()
		r.mu.Lock()
		ok := r.total < r.cfg.Limits.Conns && acquire(r.sources, src, r.cfg.Limits.ConnsPerSource)
		if ok {
			r.total++
		} else if time.Since(r.warned) > 10*time.Second {
			r.warned = time.Now()
			slog.Warn("connection limit reached, refusing", "src", src, "fromSource", r.sources[src], "total", r.total)
		}
		r.mu.Unlock()
		if !ok {
			mConns.WithLabelValues("limit").Inc()
			c.Close()
			continue
		}
		go func() {
			defer func() {
				c.Close()
				r.mu.Lock()
				r.total--
				release(r.sources, src)
				r.mu.Unlock()
			}()
			if host, alert, err := r.handle(c); err != nil {
				c.SetWriteDeadline(time.Now().Add(time.Second))
				c.Write([]byte{21, 3, 3, 0, 2, 2, alert})
				slog.Info("refused", "host", host, "src", src, "reason", err)
			}
		}()
	}
}

func (r *Router) handle(c net.Conn) (host string, alert byte, err error) {
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	host, hello := peek(c)
	if len(hello) == 0 {
		return "", 0, nil // a health check
	}
	if host == "" {
		mConns.WithLabelValues("no_server_name").Inc()
		return "", alertUnrecognizedName, errors.New("no server name")
	}
	c.SetReadDeadline(time.Time{})
	route, up, err := r.connect(host)
	if err != nil {
		if route.Problem != "" {
			mConns.WithLabelValues("dns").Inc()
			return host, alertUnrecognizedName, err
		}
		mConns.WithLabelValues("no_tunnel").Inc()
		return host, alertInternalError, err
	}
	defer up.Close()
	r.mu.Lock()
	ok := acquire(r.ids, route.ID, r.cfg.Limits.ConnsPerCluster)
	r.mu.Unlock()
	if !ok {
		mConns.WithLabelValues("limit").Inc()
		return host, alertInternalError, errors.New("cluster connection limit reached")
	}
	defer func() {
		r.mu.Lock()
		release(r.ids, route.ID)
		r.mu.Unlock()
	}()
	h := wire.Header{Src: c.RemoteAddr().(*net.TCPAddr).AddrPort(), Target: route.Key()}
	b, err := h.Bytes()
	if err != nil {
		return host, alertInternalError, err
	}
	if _, err := up.Write(append(b, hello...)); err != nil {
		return host, alertInternalError, err
	}
	mConns.WithLabelValues("served").Inc()
	mActive.Inc()
	defer mActive.Dec()
	in, out := mBytes.WithLabelValues("in"), mBytes.WithLabelValues("out")
	in.Add(float64(len(hello)))
	wire.Pipe(c, up, r.cfg.Limits.Idle.Duration, func(toVisitor bool, n int) {
		if toVisitor {
			out.Add(float64(n))
		} else {
			in.Add(float64(n))
		}
	})
	return host, 0, nil
}

func (r *Router) connect(host string) (Route, net.Conn, error) {
	route := r.res.Lookup(host)
	var err error
	if route.Problem == "" {
		var up net.Conn
		if up, err = r.tun.Dial(route.Key()); err == nil {
			return route, up, nil
		}
	}
	// DNS may have changed since it was cached, for example after a rebuild or a move to this edge.
	if again := r.res.Recheck(host); again != route {
		if route = again; route.Problem == "" {
			var up net.Conn
			if up, err = r.tun.Dial(route.Key()); err == nil {
				return route, up, nil
			}
		}
	}
	if route = r.explain(host, route); route.Problem != "" {
		err = errors.New(route.Problem)
	}
	return route, nil, err
}

// explain says why a hostname without a tunnel here is not this edge's to serve.
func (r *Router) explain(host string, route Route) Route {
	if route.Problem == "" && route.Edge != r.cfg.Name {
		route.Problem = fmt.Sprintf("%s points to edge %s, but this is %s", host, route.Edge, r.cfg.Name)
	}
	return route
}

type readOnly struct {
	net.Conn
	r io.Reader
}

func (p readOnly) Read(b []byte) (int, error) { return p.r.Read(b) }
func (readOnly) Write([]byte) (int, error)    { return 0, io.ErrClosedPipe }

// peek returns the requested server name and the bytes read to find it.
func peek(c net.Conn) (string, []byte) {
	var buf bytes.Buffer
	host := ""
	tls.Server(readOnly{c, io.TeeReader(io.LimitReader(c, maxHello), &buf)}, &tls.Config{
		GetConfigForClient: func(h *tls.ClientHelloInfo) (*tls.Config, error) {
			if len(h.ServerName) <= 253 {
				host = names.Normalize(h.ServerName)
			}
			return nil, errors.New("peeked")
		},
	}).Handshake()
	return host, buf.Bytes()
}

// ServeHTTP redirects port 80 to HTTPS, or explains why a hostname does not work.
func (r *Router) ServeHTTP(w http.ResponseWriter, q *http.Request) {
	host := q.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = names.Normalize(host)
	if host == "" || len(host) > 253 || net.ParseIP(host) != nil {
		http.Error(w, "gluelb: this address serves hostnames, not IPs", http.StatusNotFound)
		return
	}
	route := r.res.Lookup(host)
	if route.Problem != "" || !r.tun.Connected(route.Key()) {
		if route = r.res.Recheck(host); !r.tun.Connected(route.Key()) {
			route = r.explain(host, route)
		}
	}
	switch {
	case route.Problem != "":
		http.Error(w, "gluelb: "+route.Problem+".", http.StatusNotFound)
	case !r.tun.Connected(route.Key()):
		http.Error(w, fmt.Sprintf("gluelb: DNS for %s is correct, but its cluster is not connected or has no ready pods.", host), http.StatusBadGateway)
	default:
		w.Header().Set("Location", "https://"+host+q.URL.RequestURI())
		w.WriteHeader(http.StatusFound)
	}
}

func Run(ctx context.Context, cfg *Config) error {
	if err := metrics.Serve(cfg.Metrics, collectors...); err != nil {
		return err
	}
	if cfg.OTLP.URL != "" {
		if err := metrics.Push(ctx, cfg.OTLP.URL, cfg.OTLP.Headers, "gluelb-edge", cfg.Name+"."+cfg.Zone, time.Minute, collectors...); err != nil {
			return err
		}
	}
	errc := make(chan error, 4)
	port80 := &challenges{answers: map[string]string{}}
	web := &http.Server{Handler: port80, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second, MaxHeaderBytes: 16 << 10}
	web.SetKeepAlivesEnabled(false) // a redirect needs one request, and idle connections would use up the limit
	defer web.Close()
	l80, err := listen(cfg.Listen, 80, "80", 0)
	if err != nil {
		return err
	}
	go func() { errc <- web.Serve(l80) }()
	var iss *issuer
	res := NewResolver(cfg)
	dnsReady := make(chan struct{})
	go newChecker(cfg, res, port80).watch(ctx, 5*time.Second, dnsReady)
	if cfg.TLSCert == "" {
		cfg.TLSCert = filepath.Join(cfg.DataDir, "tls.pem")
		cfg.TLSKey = cfg.TLSCert
		var err error
		if iss, err = newIssuer(cfg, port80); err != nil {
			return err
		}
		if valid, _ := iss.left(); valid <= 0 {
			got := make(chan error, 1)
			go func() {
				// Without an address every attempt would fail and count towards the limits.
				select {
				case <-dnsReady:
				case <-ctx.Done():
				}
				got <- iss.ensure(ctx)
			}()
			select {
			case err := <-errc:
				return err
			case err := <-got:
				if ctx.Err() != nil {
					return nil
				}
				if err != nil {
					return err
				}
			}
		}
	}
	exp, err := certExpiry(cfg)
	if err != nil {
		return err
	}
	mCert.Set(float64(exp.Unix()))
	tun, err := NewTunnels(cfg, res)
	if err != nil {
		return err
	}
	r := NewRouter(cfg, res, tun)
	l, err := net.Listen("tcp4", net.JoinHostPort(cfg.Listen, "443"))
	if err != nil {
		return err
	}
	// One lifecycle: if any part stops, the whole process does, so tunnels and routing never disagree.
	port80.ready(r)
	go func() { errc <- r.Serve(l) }()
	go func() { tun.Run(ctx); errc <- errors.New("tunnel server stopped") }()
	go func() { errc <- waitForNewCert(ctx, cfg, 10*time.Second) }()
	if iss != nil {
		go iss.renew(ctx)
	}
	var fds syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &fds); err == nil && fds.Cur < uint64(4*cfg.Limits.Conns+2*strangersTotal) {
		slog.Warn("file descriptor limit is too low for limits.conns", "limit", fds.Cur, "need", 4*cfg.Limits.Conns+2*strangersTotal)
	}
	slog.Info("edge ready", "name", cfg.Name, "zone", cfg.Zone)
	select {
	case err := <-errc:
		return err
	case err := <-tun.dead:
		return err
	case <-ctx.Done():
		l.Close()
		return nil
	}
}
