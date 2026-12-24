package agent

import (
	"crypto/ed25519"
	"fmt"
	"io"
	"net"
	"testing"
	"time"

	"github.com/glueops/gluelb/internal/identity"
)

// A cluster's visitors all come from its one address, so they must not count as strangers once its login is lost.
func TestBusyClusterLogsInAgain(t *testing.T) {
	e := newEdge(t)
	key := ed25519.NewKeyFromSeed(make([]byte, 32))
	lb := "web-1." + identity.ID(key.Public().(ed25519.PublicKey))
	login := func() *tunnel {
		tun, err := startTunnel("e1", []string{"web-1"}, nil, tunnelConfig{zone: zone, node: "n", caFile: e.cfg.TLSCert, port: e.cfg.TunnelPort, key: key, resolve: local,
			handle: func(_ string, c net.Conn) { io.Copy(c, c); c.Close() }})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(tun.svc.Close)
		return tun
	}
	echo := func(c net.Conn) bool {
		b := make([]byte, 2)
		c.SetDeadline(time.Now().Add(3 * time.Second))
		c.Write([]byte("hi"))
		_, err := io.ReadFull(c, b)
		return err == nil && string(b) == "hi"
	}
	dial := func(within time.Duration) net.Conn {
		t.Helper()
		for end := time.Now().Add(within); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			if c, err := e.tun.Dial(lb); err == nil {
				if echo(c) { // the agent has it, so it outlives the login
					t.Cleanup(func() { c.Close() })
					return c
				}
				c.Close()
			}
		}
		t.Fatal("no tunnel")
		return nil
	}
	first := login()
	var visitors []net.Conn
	for range 120 { // more than a stranger may have
		visitors = append(visitors, dial(5*time.Second))
	}
	for i := range 100 { // a stranger holding all it can
		d := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 2)}}
		c, err := d.Dial("tcp4", fmt.Sprintf("127.0.0.1:%d", e.cfg.TunnelPort))
		if err != nil {
			t.Fatal(i, err)
		}
		defer c.Close()
	}
	first.svc.Close()
	for end := time.Now().Add(5 * time.Second); e.tun.Connected(lb); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("still logged in")
		}
	}
	login()
	dial(5 * time.Second)
	for i, c := range visitors {
		if !echo(c) {
			t.Fatal("lost visitor", i)
		}
	}
}
