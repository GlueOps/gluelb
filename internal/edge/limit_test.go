package edge

import (
	"errors"
	"io"
	"net"
	"testing"
	"time"
)

type limitTest struct {
	*testing.T
	l   *limiter
	got chan net.Conn
}

func newLimitTest(t *testing.T) *limitTest {
	l, err := listen("127.0.0.1", 0, "7000_stranger", 5)
	if err != nil {
		t.Fatal(err)
	}
	l.perSource, l.total = 2, 3
	x := &limitTest{t, l, make(chan net.Conn, 100)}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				close(x.got)
				return
			}
			x.got <- c
		}
	}()
	t.Cleanup(func() { l.Close() })
	return x
}

func (x *limitTest) set(f func()) {
	x.l.mu.Lock()
	defer x.l.mu.Unlock()
	f()
}

// open returns the edge's side of a new connection, or nil if it was refused.
func (x *limitTest) open(ip string) net.Conn {
	x.Helper()
	d := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(ip)}}
	c, err := d.Dial("tcp4", x.l.Addr().String())
	if err != nil {
		x.Fatal(err)
	}
	x.Cleanup(func() { c.Close() })
	closed := make(chan struct{})
	go func() { io.Copy(io.Discard, c); close(closed) }()
	select {
	case s := <-x.got:
		return s
	case <-closed:
		return nil
	case <-time.After(5 * time.Second):
		x.Fatal("neither accepted nor refused")
		return nil
	}
}

func (x *limitTest) expect(ip string, ok bool, why string) net.Conn {
	x.Helper()
	c := x.open(ip)
	if (c != nil) != ok {
		x.Fatalf("%s: accepted=%v", why, c != nil)
	}
	return c
}

func TestStrangerLimits(t *testing.T) {
	x := newLimitTest(t)
	a := x.expect("127.0.0.1", true, "first")
	b := x.expect("127.0.0.1", true, "second")
	x.expect("127.0.0.1", false, "over the limit per source")
	c := x.expect("127.0.0.2", true, "another source")
	x.expect("127.0.0.3", false, "over the total")
	a.Close()
	a.Close() // connections are closed more than once
	a = x.expect("127.0.0.3", true, "a closed connection still counts")
	x.expect("127.0.0.1", false, "closing twice freed two")
	for _, c := range []net.Conn{a, b, c} {
		c.Close()
	}
	x.set(func() {
		if x.l.strangers != 0 || len(x.l.sources) != 0 || len(x.l.open) != 0 {
			t.Error("left behind", x.l.strangers, x.l.sources, x.l.open)
		}
	})
	x.l.Close()
	if _, err := x.l.Accept(); !errors.Is(err, net.ErrClosed) {
		t.Error(err)
	}
}

func TestLoggedInSourceKeepsWorking(t *testing.T) {
	x := newLimitTest(t)
	login := x.expect("127.0.0.1", true, "login")
	x.l.loggedIn(login.RemoteAddr().String())
	x.l.loggedIn(login.RemoteAddr().String()) // counts once
	x.expect("127.0.0.2", true, "stranger")
	x.expect("127.0.0.2", true, "stranger")
	x.expect("127.0.0.3", true, "stranger")
	x.expect("127.0.0.4", false, "strangers are full")
	for range 4 {
		x.expect("127.0.0.1", true, "a visitor's stream while strangers are full")
	}
	x.expect("127.0.0.1", false, "over the limit per cluster address")
	login.Close()
	x.expect("127.0.0.1", false, "strangers are still full")
	x.set(func() { x.l.total = 100 })
	x.expect("127.0.0.1", true, "visitors' open streams must not block the next login")
	x.l.loggedIn("127.0.0.9:1") // already gone
	x.l.loggedIn("nonsense")
}

func TestOldConnectionsAreNotStrangers(t *testing.T) {
	x := newLimitTest(t)
	x.set(func() { x.l.age = 100 * time.Millisecond })
	x.expect("127.0.0.1", true, "first")
	x.expect("127.0.0.1", true, "second")
	x.expect("127.0.0.1", false, "over the limit")
	time.Sleep(300 * time.Millisecond)
	x.expect("127.0.0.1", true, "old connections still count")
}
