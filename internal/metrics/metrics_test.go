package metrics

import (
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
)

func TestServe(t *testing.T) {
	if err := Serve(""); err != nil {
		t.Error("off must not fail", err)
	}
	l, _ := net.Listen("tcp4", "127.0.0.1:0")
	addr := l.Addr().String()
	l.Close()
	c := Counter("test_total", "Test.", "result", "ok", "bad")
	c.WithLabelValues("ok").Add(3)
	if err := Serve(addr, c); err != nil {
		t.Fatal(err)
	}
	r, err := http.Get("http://" + addr + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	for _, want := range []string{`gluelb_test_total{result="ok"} 3`, `gluelb_test_total{result="bad"} 0`, "process_open_fds", "go_goroutines"} {
		if !strings.Contains(string(b), want) {
			t.Error("missing", want)
		}
	}
	if err := Serve(addr); err == nil {
		t.Error("a port in use must be an error")
	}
}
