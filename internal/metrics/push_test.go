package metrics

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestPush(t *testing.T) {
	type push struct {
		path, tenant string
		body         []byte
	}
	got := make(chan push, 100)
	var n atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if n.Add(1) == 1 {
			w.WriteHeader(http.StatusForbidden) // must not stop later pushes
			return
		}
		z, err := gzip.NewReader(q.Body)
		if err != nil {
			t.Error(err)
			return
		}
		b, _ := io.ReadAll(z)
		got <- push{q.URL.Path, q.Header.Get("X-Scope-OrgID"), b}
	}))
	defer s.Close()
	c := Counter("test_total", "For the test.", "result", "ok")
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	if err := Push(ctx, s.URL+"/v1/metrics", map[string]string{"X-Scope-OrgID": "acme"}, "gluelb-edge", "e1.edge.test", 50*time.Millisecond, c); err != nil {
		t.Fatal(err)
	}
	select {
	case p := <-got:
		if p.path != "/v1/metrics" || p.tenant != "acme" {
			t.Error(p.path, p.tenant)
		}
		for _, want := range []string{"service.name", "gluelb-edge", "service.instance.id", "e1.edge.test", "gluelb_test_total", "result", "go_goroutines"} {
			if !bytes.Contains(p.body, []byte(want)) {
				t.Error("missing", want)
			}
		}
	case <-time.After(5 * time.Second):
		t.Fatal("nothing arrived after a refused push")
	}
}

func TestPushDoesNotFollowRedirects(t *testing.T) {
	var out bytes.Buffer
	var mu sync.Mutex
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(writer(func(b []byte) (int, error) { mu.Lock(); defer mu.Unlock(); return out.Write(b) }), nil)))
	defer slog.SetDefault(old)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.URL.Path == "/login" {
			t.Error("followed the redirect")
			return
		}
		w.Header().Set("Location", "/login")
		w.WriteHeader(http.StatusFound)
		w.Write(bytes.Repeat([]byte("x"), 40000))
	}))
	defer s.Close()
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	if err := Push(ctx, s.URL+"/v1/metrics", nil, "gluelb-edge", "e1", 50*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		mu.Lock()
		line, _, found := strings.Cut(out.String(), "\n")
		if found && !strings.Contains(line, s.URL) { // the end of another test
			out.Reset()
			found = false
		}
		mu.Unlock()
		if found {
			if !strings.Contains(line, "302") || len(line) > 1000 {
				t.Errorf("%d bytes: %.300s", len(line), line)
			}
			return
		}
		if time.Now().After(end) {
			t.Fatal("no warning")
		}
	}
}

type writer func([]byte) (int, error)

func (w writer) Write(b []byte) (int, error) { return w(b) }
