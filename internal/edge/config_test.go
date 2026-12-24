package edge

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestLoadConfig(t *testing.T) {
	const base = "zone: Edge.Example.com\nresolver: 192.0.2.1:53\ntlsCert: c\ntlsKey: k\n"
	load := func(s string) (*Config, error) {
		p := filepath.Join(t.TempDir(), "edge.yaml")
		os.WriteFile(p, []byte(s), 0o600)
		return LoadConfig(p)
	}
	c, err := load(base + "name: E1\nallowDomains: ['*.Example.org', example.net, '*']\n")
	if err != nil {
		t.Fatal(err)
	}
	if c.Name != "e1" || c.Zone != "edge.example.com" || !slices.Equal(c.AllowDomains, []string{"example.org", "example.net", "*"}) {
		t.Errorf("%+v", c)
	}
	for in, want := range map[string]string{
		"name: e1\n":                            "allowDomains is empty",
		"name: a.b\nallowDomains: ['*']\n":      "name",
		"name: e1\nallowDomains: ['a.*.com']\n": "allowDomains",
		"name: e1\nallowDomains: ['*']\notlp: {url: otel.example.com/v1/metrics}\n":                   "otlp.url",
		"name: e1\nallowDomains: ['*']\notlp: {url: 'https://u:p@otel.example.com/v1/metrics'}\n":     "otlp.headers",
		"name: e1\nallowDomains: ['*']\notlp: {url: 'https://otel.example.com/v1/metrics?token=x'}\n": "otlp.headers",
		"name: e1\nallowDomains: ['*']\notlp: {url: 'https://otel.example.com'}\n":                    "otlp.url",
		"name: e1\nallowDomains: ['*']\nallowDomain: x\n":                                             "unknown field",
	} {
		if _, err := load(base + in); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", in, err)
		}
	}
	if _, err := load(strings.Replace(base, "tlsKey: k\n", "", 1) + "name: e1\nallowDomains: ['*']\n"); err == nil {
		t.Error("a certificate without its key was accepted")
	}
	if _, err := load(strings.Replace(base, "tlsCert: c\ntlsKey: k\n", "", 1) + "name: e1\nallowDomains: ['*']\n"); err != nil {
		t.Error("a certificate should be optional:", err)
	}
	if _, err := load(strings.Replace(base, ":53", "", 1) + "name: e1\nallowDomains: ['*']\n"); err == nil {
		t.Error("a resolver without a port was accepted")
	}
}
