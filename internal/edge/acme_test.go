package edge

import (
	"crypto"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPort80AnswersOnlyItsOwnChallenges(t *testing.T) {
	c := &challenges{answers: map[string]string{}}
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		c.ServeHTTP(w, httptest.NewRequest("GET", "http://app.example.com"+path, nil))
		return w
	}
	if w := get("/"); w.Code != http.StatusServiceUnavailable {
		t.Error("before the edge is ready:", w.Code)
	}
	c.ready(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusFound) }))
	const ours, theirs = "/.well-known/acme-challenge/ours", "/.well-known/acme-challenge/theirs"
	c.set(ours, "answer")
	if w := get(ours); w.Code != 200 || w.Body.String() != "answer" {
		t.Error("own challenge:", w.Code, w.Body)
	}
	// Clusters prove their own hostnames through the same port.
	if w := get(theirs); w.Code != http.StatusFound {
		t.Error("a cluster's challenge was not passed on:", w.Code)
	}
	c.set(ours, "")
	if w := get(ours); w.Code != http.StatusFound {
		t.Error("answered a finished challenge:", w.Code)
	}
}

func TestWhenToRenew(t *testing.T) {
	d := t.TempDir()
	cfg := &Config{Name: "e1", Zone: "edge.test", DataDir: d, TLSCert: filepath.Join(d, "tls.pem")}
	i, err := newIssuer(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	write := func(host string, age, left time.Duration) {
		k, out, _ := newKey()
		now := time.Now()
		tpl := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{host}, NotBefore: now.Add(-age), NotAfter: now.Add(left)}
		der, _ := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
		if err := replace(i.file, append(out, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})...)); err != nil {
			t.Fatal(err)
		}
	}
	const day = 24 * time.Hour
	if valid, _ := i.left(); valid > 0 {
		t.Error("no file counts as valid")
	}
	for name, c := range map[string]struct {
		host         string
		age, left    time.Duration
		valid, renew bool
	}{
		"new":           {"connect.e1.edge.test", day, 89 * day, true, false},
		"last third":    {"connect.e1.edge.test", 61 * day, 29 * day, true, true},
		"expired":       {"connect.e1.edge.test", 91 * day, -day, false, true},
		"other edge":    {"connect.e2.edge.test", day, 89 * day, false, true},
		"short, new":    {"connect.e1.edge.test", day, 5 * day, true, false},
		"short, ending": {"connect.e1.edge.test", 5 * day, day, true, true},
	} {
		write(c.host, c.age, c.left)
		if valid, renew := i.left(); (valid > 0) != c.valid || (renew <= 0) != c.renew {
			t.Errorf("%s: valid for %v, renew in %v", name, valid, renew)
		}
	}

	again, err := newIssuer(cfg, nil)
	if err != nil || !i.client.Key.Public().(interface{ Equal(crypto.PublicKey) bool }).Equal(again.client.Key.Public()) {
		t.Error("the account was not reused", err)
	}
	os.WriteFile(filepath.Join(d, "account.key"), []byte("junk"), 0o600)
	if _, err := newIssuer(cfg, nil); err == nil {
		t.Error("accepted a damaged account key")
	}
}
