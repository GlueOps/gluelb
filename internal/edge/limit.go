package edge

import (
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"time"
)

const (
	strangersPerSource = 100
	strangersTotal     = 10000
	// By now a connection to either port has been answered, dropped or logged in. What is left is a visitor's stream from a
	// cluster that logs in from another address.
	strangerAge = time.Minute
)

// limiter bounds connections from addresses that have no cluster logged in. A connection stays in the group it was
// accepted in: visitors' streams outlive a lost login, and must not keep their cluster from logging in again.
type limiter struct {
	*net.TCPListener
	at         string // for strangers in metrics and logs
	perSource  int
	total      int
	perCluster int // connections from an address with a cluster logged in
	age        time.Duration

	mu        sync.Mutex
	strangers int
	sources   map[netip.Addr]*source
	open      map[netip.AddrPort]*limited
	warned    map[string]time.Time
}

type source struct{ conns, strangers, logins int }

type limited struct {
	*net.TCPConn
	l        *limiter
	from     netip.AddrPort
	stranger bool
	login    bool
	aged     *time.Timer
	once     sync.Once
}

func listen(addr string, port int, at string, perCluster int) (*limiter, error) {
	l, err := net.Listen("tcp4", net.JoinHostPort(addr, strconv.Itoa(port)))
	if err != nil {
		return nil, err
	}
	return &limiter{TCPListener: l.(*net.TCPListener), at: at, perSource: strangersPerSource, total: strangersTotal, perCluster: perCluster, age: strangerAge,
		sources: map[netip.Addr]*source{}, open: map[netip.AddrPort]*limited{}, warned: map[string]time.Time{}}, nil
}

// Accept fails only once the listener is closed: frps gives up on any error.
func (l *limiter) Accept() (net.Conn, error) {
	for {
		c, err := l.AcceptTCP()
		if errors.Is(err, net.ErrClosed) {
			return nil, err
		}
		if err != nil {
			slog.Error("accept", "at", l.at, "err", err)
			time.Sleep(50 * time.Millisecond) // usually out of file descriptors
			continue
		}
		if w := l.admit(c); w != nil {
			return w, nil
		}
		c.Close()
	}
}

func (l *limiter) admit(c *net.TCPConn) *limited {
	a := c.RemoteAddr().(*net.TCPAddr).AddrPort()
	w := &limited{TCPConn: c, l: l, from: netip.AddrPortFrom(a.Addr().Unmap(), a.Port())}
	l.mu.Lock()
	defer l.mu.Unlock()
	s := l.sources[w.from.Addr()]
	if s == nil {
		s = &source{}
	}
	if s.logins > 0 {
		if s.conns >= l.perCluster {
			l.refused("7000_cluster", w.from.Addr(), s.conns)
			return nil
		}
	} else {
		if s.strangers >= l.perSource || l.strangers >= l.total {
			l.refused(l.at, w.from.Addr(), s.strangers)
			return nil
		}
		w.stranger = true
		s.strangers++
		l.strangers++
		w.aged = time.AfterFunc(l.age, func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			l.settle(w)
		})
	}
	s.conns++
	l.sources[w.from.Addr()] = s
	l.open[w.from] = w
	return w
}

func (l *limiter) refused(at string, src netip.Addr, n int) {
	mRefused.WithLabelValues(at).Inc()
	if time.Since(l.warned[at]) > 10*time.Second {
		l.warned[at] = time.Now()
		slog.Warn("connection limit reached, refusing", "at", at, "src", src, "fromSource", n, "strangers", l.strangers)
	}
}

// settle stops counting a connection as a stranger's.
func (l *limiter) settle(w *limited) {
	if w.stranger {
		w.stranger = false
		w.aged.Stop()
		l.sources[w.from.Addr()].strangers--
		l.strangers--
	}
}

// loggedIn records that a cluster logged in over the connection from this address.
func (l *limiter) loggedIn(from string) {
	a, err := netip.ParseAddrPort(from)
	if err != nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if w := l.open[netip.AddrPortFrom(a.Addr().Unmap(), a.Port())]; w != nil && !w.login {
		l.settle(w)
		w.login = true
		l.sources[w.from.Addr()].logins++
	}
}

func (w *limited) Close() error {
	w.once.Do(func() {
		l := w.l
		l.mu.Lock()
		defer l.mu.Unlock()
		l.settle(w)
		s := l.sources[w.from.Addr()]
		if w.login {
			s.logins--
		}
		if s.conns--; s.conns == 0 {
			delete(l.sources, w.from.Addr())
		}
		if l.open[w.from] == w { // the client may already have reused its port
			delete(l.open, w.from)
		}
	})
	return w.TCPConn.Close()
}
