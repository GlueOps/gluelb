// Package identity ties a cluster's ID to its private key and signs tunnel logins.
package identity

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Protocol is raised when an agent and an edge can no longer work together.
const Protocol = "1"

// LoginTTL is how long a signed login is accepted. Agents sign a new one for every connection.
var LoginTTL = 5 * time.Minute

const clockSkew = time.Minute

// ID is a hash of the public key, so using an ID requires its private key.
func ID(pub ed25519.PublicKey) string {
	h := sha256.Sum256(pub)
	return strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(h[:])[:26])
}

func ParseSeed(s string) (ed25519.PrivateKey, error) {
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil || len(b) != ed25519.SeedSize {
		return nil, errors.New("cluster key is not a base64 ed25519 seed")
	}
	return ed25519.NewKeyFromSeed(b), nil
}

// The edge name is signed so that one edge cannot replay a login to another.
func payload(edge, exp string) []byte {
	return []byte("gluelb-login\n" + Protocol + "\n" + edge + "\n" + exp)
}

func SignLogin(key ed25519.PrivateKey, edge string, now time.Time) map[string]string {
	exp := strconv.FormatInt(now.Add(LoginTTL).Unix(), 10)
	b64 := base64.StdEncoding.EncodeToString
	return map[string]string{
		"proto": Protocol,
		"pub":   b64(key.Public().(ed25519.PublicKey)),
		"exp":   exp,
		"sig":   b64(ed25519.Sign(key, payload(edge, exp))),
	}
}

func VerifyLogin(m map[string]string, edge string, now time.Time) (string, error) {
	if m["proto"] != Protocol {
		return "", fmt.Errorf("agent protocol %q is not supported, this edge needs %q: upgrade the gluelb chart", m["proto"], Protocol)
	}
	pub, err := base64.StdEncoding.DecodeString(m["pub"])
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return "", errors.New("bad public key")
	}
	sig, err := base64.StdEncoding.DecodeString(m["sig"])
	if err != nil || !ed25519.Verify(pub, payload(edge, m["exp"]), sig) {
		return "", errors.New("bad signature")
	}
	exp, err := strconv.ParseInt(m["exp"], 10, 64)
	if err != nil || now.Unix() > exp || exp > now.Add(LoginTTL+clockSkew).Unix() {
		return "", errors.New("login expired or clock is wrong")
	}
	return ID(pub), nil
}
