package metrics

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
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
