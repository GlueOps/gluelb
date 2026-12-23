package edge

import (
	"context"
	"crypto/tls"
	"errors"
	"slices"
	"time"
)

func certExpiry(cfg *Config) (time.Time, error) {
	p, err := tls.LoadX509KeyPair(cfg.TLSCert, cfg.TLSKey)
	if err != nil {
		return time.Time{}, err
	}
	return p.Leaf.NotAfter, nil
}

// waitForNewCert returns once a different, valid certificate is on disk. frps reads it only at startup, so the process
// exits and its supervisor starts it with the new one.
func waitForNewCert(ctx context.Context, cfg *Config, every time.Duration) error {
	load := func() ([]byte, error) {
		p, err := tls.LoadX509KeyPair(cfg.TLSCert, cfg.TLSKey)
		if err != nil {
			return nil, err
		}
		return slices.Concat(p.Certificate...), nil
	}
	old, err := load()
	if err != nil {
		return err
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
			// An unreadable pair is usually a renewal in progress.
			if now, err := load(); err == nil && !slices.Equal(now, old) {
				return errors.New("the TLS certificate was renewed, restarting to use it")
			}
		}
	}
}
