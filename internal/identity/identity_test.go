package identity

import (
	"crypto/ed25519"
	"testing"
	"time"
)

// Published in users' DNS: this must not change.
func TestIDIsStable(t *testing.T) {
	if got := ID(ed25519.NewKeyFromSeed(make([]byte, 32)).Public().(ed25519.PublicKey)); got != "copdsqhgjnkjc4rardm2bv2bmk" {
		t.Error(got)
	}
}

func TestLogin(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(nil)
	now := time.Now()
	id, err := VerifyLogin(SignLogin(key, "e1.zone", now), "e1.zone", now)
	if err != nil || id != ID(pub) {
		t.Fatal(id, err)
	}
	for name, f := range map[string]func() (map[string]string, string, time.Time){
		"replayed to another edge": func() (map[string]string, string, time.Time) { return SignLogin(key, "e1.zone", now), "e2.zone", now },
		"expired": func() (map[string]string, string, time.Time) {
			return SignLogin(key, "e1.zone", now), "e1.zone", now.Add(LoginTTL + 2*time.Second)
		},
		"valid for too long": func() (map[string]string, string, time.Time) {
			return SignLogin(key, "e1.zone", now.Add(time.Hour)), "e1.zone", now
		},
		"someone else's public key": func() (map[string]string, string, time.Time) {
			m := SignLogin(key, "e1.zone", now)
			m["pub"] = SignLogin(ed25519.NewKeyFromSeed(make([]byte, 32)), "e1.zone", now)["pub"]
			return m, "e1.zone", now
		},
		"old protocol": func() (map[string]string, string, time.Time) {
			m := SignLogin(key, "e1.zone", now)
			m["proto"] = "0"
			return m, "e1.zone", now
		},
		"empty": func() (map[string]string, string, time.Time) { return nil, "e1.zone", now },
	} {
		if id, err := VerifyLogin(f()); err == nil {
			t.Errorf("%s: accepted as %s", name, id)
		}
	}
}
