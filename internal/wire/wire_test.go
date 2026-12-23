package wire

import (
	"bytes"
	"io"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestHeader(t *testing.T) {
	h := Header{Src: netip.MustParseAddrPort("203.0.113.7:4242"), Target: "web-1.abc"}
	b, err := h.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	got, err := Read(bytes.NewReader(b))
	if err != nil || got != h {
		t.Fatal(got, err)
	}
	for i := range b {
		if _, err := Read(bytes.NewReader(b[:i])); err == nil {
			t.Fatal("accepted a truncated header", i)
		}
	}
}

func TestHeaderLimits(t *testing.T) {
	v4 := netip.MustParseAddrPort("203.0.113.7:1")
	for name, h := range map[string]Header{"IPv6": {Src: netip.MustParseAddrPort("[2001:db8::1]:1"), Target: "a"}, "long target": {Src: v4, Target: strings.Repeat("a", 256)}} {
		if _, err := h.Bytes(); err == nil {
			t.Error("accepted", name)
		}
	}
	b, _ := Header{Src: v4, Target: "a.b"}.Bytes()
	b[0]++
	if _, err := Read(bytes.NewReader(b)); err == nil {
		t.Error("accepted another version")
	}
}

func FuzzRead(f *testing.F) {
	b, _ := Header{Src: netip.MustParseAddrPort("1.2.3.4:5"), Target: "a.b"}.Bytes()
	f.Add(b)
	f.Fuzz(func(t *testing.T, b []byte) { Read(bytes.NewReader(b)) })
}

func tcpPair(t *testing.T) (net.Conn, net.Conn) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	a, err := net.Dial("tcp4", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	b, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	return a, b
}

func TestPipe(t *testing.T) {
	c1, c2 := tcpPair(t)
	s1, s2 := tcpPair(t)
	done := make(chan struct{})
	go func() { Pipe(c2, s1, 300*time.Millisecond, nil); close(done) }()
	// One direction stays busy for longer than idle; the quiet direction must not end the connection.
	go func() {
		for range 8 {
			s2.Write([]byte("x"))
			time.Sleep(100 * time.Millisecond)
		}
	}()
	c1.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := io.ReadFull(c1, make([]byte, 8)); err != nil {
		t.Fatal("cut while busy: ", err)
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("idle connection was not closed")
	}
}
