package edge

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRenewedCertificateRestartsTheEdge(t *testing.T) {
	d := t.TempDir()
	cfg := &Config{TLSCert: filepath.Join(d, "c"), TLSKey: filepath.Join(d, "k")}
	issue := func(serial int64) (cert, key []byte) {
		k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		tpl := &x509.Certificate{SerialNumber: big.NewInt(serial), NotAfter: time.Now().Add(time.Hour)}
		der, _ := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
		kb, _ := x509.MarshalECPrivateKey(k)
		return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb})
	}
	c, k := issue(1)
	os.WriteFile(cfg.TLSCert, c, 0o600)
	os.WriteFile(cfg.TLSKey, k, 0o600)
	done := make(chan error, 1)
	go func() { done <- waitForNewCert(context.Background(), cfg, 10*time.Millisecond) }()
	quiet := func(why string) {
		t.Helper()
		select {
		case err := <-done:
			t.Fatal(why, err)
		case <-time.After(100 * time.Millisecond):
		}
	}
	quiet("nothing changed: ")
	c, k = issue(2)
	os.WriteFile(cfg.TLSCert, c, 0o600)
	quiet("restarted on a half-written pair: ")
	os.WriteFile(cfg.TLSKey, k, 0o600)
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "renewed") {
			t.Error(err)
		}
	case <-time.After(2 * time.Second):
		t.Error("renewal not noticed")
	}
}
