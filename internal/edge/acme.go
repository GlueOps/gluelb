package edge

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"golang.org/x/crypto/acme"
)

// challenges answers HTTP-01 on port 80 for the edge's own certificate, and passes everything else on.
type challenges struct {
	mu      sync.Mutex
	answers map[string]string // path -> body
	next    http.Handler      // nil until the edge is ready
}

func (c *challenges) set(path, body string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if body == "" {
		delete(c.answers, path)
	} else {
		c.answers[path] = body
	}
}

func (c *challenges) ready(next http.Handler) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.next = next
}

func (c *challenges) ServeHTTP(w http.ResponseWriter, q *http.Request) {
	c.mu.Lock()
	body, next := c.answers[q.URL.Path], c.next
	c.mu.Unlock()
	switch {
	case body != "":
		w.Write([]byte(body))
	case next != nil:
		next.ServeHTTP(w, q)
	default:
		http.Error(w, "gluelb: this edge has no certificate yet, see its logs.", http.StatusServiceUnavailable)
	}
}

// issuer gets and renews the certificate agents check when they connect. Key and chain share one file, so that they are
// always replaced together.
type issuer struct {
	host, file string
	client     *acme.Client
	ch         *challenges
}

func newIssuer(cfg *Config, ch *challenges) (*issuer, error) {
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return nil, fmt.Errorf("dataDir must be a writable directory that survives restarts: %w", err)
	}
	file := filepath.Join(cfg.DataDir, "account.key")
	b, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		if _, b, err = newKey(); err == nil {
			err = replace(file, b)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("dataDir must be a writable directory that survives restarts: %w", err)
	}
	p, _ := pem.Decode(b)
	if p == nil {
		return nil, fmt.Errorf("%s is damaged: delete it to create a new account", file)
	}
	key, err := x509.ParsePKCS8PrivateKey(p.Bytes)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	return &issuer{host: cfg.connectName(), file: cfg.TLSCert, ch: ch,
		client: &acme.Client{Key: key.(crypto.Signer), DirectoryURL: cfg.ACMEDirectory, UserAgent: "gluelb"}}, nil
}

func newKey() (*ecdsa.PrivateKey, []byte, error) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(k)
	return k, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), err
}

func replace(file string, b []byte) error {
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

// left returns how long the certificate on disk is valid, and how long until it should be renewed: with a third of its
// lifetime to go.
func (i *issuer) left() (valid, renew time.Duration) {
	p, err := tls.LoadX509KeyPair(i.file, i.file)
	if err != nil || p.Leaf.VerifyHostname(i.host) != nil {
		return 0, 0
	}
	valid = time.Until(p.Leaf.NotAfter)
	return valid, valid - p.Leaf.NotAfter.Sub(p.Leaf.NotBefore)/3
}

// ensure returns once the certificate is not due for renewal. It keeps trying rather than exit, because Let's Encrypt
// allows 5 failures an hour and a restart loop would use those up.
func (i *issuer) ensure(ctx context.Context) error {
	for wait := 2 * time.Minute; ; wait = min(2*wait, time.Hour) {
		if _, renew := i.left(); renew > 0 {
			return nil
		}
		slog.Info("requesting a certificate", "host", i.host, "from", i.client.DirectoryURL)
		err := i.issue(ctx)
		if err == nil {
			slog.Info("got a certificate", "host", i.host)
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		slog.Error("could not get a certificate. Its DNS must point here and port 80 must be reachable from the internet",
			"host", i.host, "err", err, "retryIn", wait)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
}

// renew keeps the certificate fresh. waitForNewCert notices the new one.
func (i *issuer) renew(ctx context.Context) {
	for ctx.Err() == nil {
		if i.ensure(ctx) == nil {
			select {
			case <-ctx.Done():
			case <-time.After(time.Hour):
			}
		}
	}
}

func (i *issuer) issue(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	if _, err := i.client.Register(ctx, &acme.Account{}, acme.AcceptTOS); err != nil && !errors.Is(err, acme.ErrAccountAlreadyExists) {
		return err
	}
	key, out, err := newKey()
	if err != nil {
		return err
	}
	// Before ordering, because Let's Encrypt also counts certificates that could not be saved.
	if err := os.WriteFile(i.file+".tmp", out, 0o600); err != nil {
		return err
	}
	order, err := i.client.AuthorizeOrder(ctx, acme.DomainIDs(i.host))
	if err != nil {
		return err
	}
	for _, u := range order.AuthzURLs {
		if err := i.authorize(ctx, u); err != nil {
			return err
		}
	}
	if order, err = i.client.WaitOrder(ctx, order.URI); err != nil {
		return err
	}
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{DNSNames: []string{i.host}}, key)
	if err != nil {
		return err
	}
	chain, _, err := i.client.CreateCertFromOrder(ctx, order, csr, true)
	if err != nil {
		return err
	}
	for _, der := range chain {
		out = append(out, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})...)
	}
	return replace(i.file, out)
}

func (i *issuer) authorize(ctx context.Context, url string) error {
	z, err := i.client.GetAuthorization(ctx, url)
	if err != nil || z.Status == acme.StatusValid {
		return err
	}
	for _, c := range z.Challenges {
		if c.Type != "http-01" {
			continue
		}
		body, err := i.client.HTTP01ChallengeResponse(c.Token)
		if err != nil {
			return err
		}
		path := i.client.HTTP01ChallengePath(c.Token)
		i.ch.set(path, body)
		defer i.ch.set(path, "")
		if _, err := i.client.Accept(ctx, c); err != nil {
			return err
		}
		_, err = i.client.WaitAuthorization(ctx, url)
		return err
	}
	return errors.New("the certificate authority does not offer HTTP-01")
}
