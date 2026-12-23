package wire

import (
	"bytes"
	"io"
	"net"
	"net/netip"
	"testing"
	"time"
)

func TestHeader(t *testing.T) {
	h := Header{Src: netip.MustParseAddrPort("203.0.113.7:4242"), Dst: netip.MustParseAddrPort("198.51.100.1:443"), Target: "web-1.abc"}
	b, err := h.Append(nil)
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

func FuzzRead(f *testing.F) {
	b, _ := Header{Src: netip.MustParseAddrPort("1.2.3.4:5"), Dst: netip.MustParseAddrPort("6.7.8.9:10"), Target: "a.b"}.Append(nil)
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
