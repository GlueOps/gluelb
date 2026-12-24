package edge

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
	"time"

	"golang.org/x/crypto/acme"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/yaml"

	"github.com/glueops/gluelb/internal/names"
)

type Config struct {
	Zone          string   `json:"zone"`         // shared by all edges, e.g. edge.example.com
	Name          string   `json:"name"`         // this edge, e.g. e1
	AllowDomains  []string `json:"allowDomains"` // served if a hostname's DNS passes through one of these; "*" allows any
	Resolver      string   `json:"resolver"`     // ip:port of a recursive resolver, by default the one in deploy/edge
	Listen        string   `json:"listen"`       // address for ports 80 and 443
	TunnelPort    int      `json:"-"`
	TLSCert       string   `json:"tlsCert"` // with tlsKey: your own certificate, instead of an automatic one
	TLSKey        string   `json:"tlsKey"`
	DataDir       string   `json:"dataDir"` // where the automatic certificate is kept
	ACMEDirectory string   `json:"acmeDirectory"`
	Metrics       string   `json:"metrics"` // ip:port for Prometheus metrics, off if empty
	OTLP          struct {
		URL     string            `json:"url"` // where to push metrics, e.g. https://otel.example.com/v1/metrics; off if empty
		Headers map[string]string `json:"headers"`
	} `json:"otlp"`
	DNS struct {
		MinTTL metav1.Duration `json:"minTTL"`
	} `json:"dns"`
	Limits struct {
		Conns           int             `json:"conns"`
		ConnsPerSource  int             `json:"connsPerSource"`
		ConnsPerCluster int             `json:"connsPerCluster"`
		LBsPerCluster   int             `json:"lbsPerCluster"`
		Idle            metav1.Duration `json:"idle"`
	} `json:"limits"`
}

func LoadConfig(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	c := &Config{Listen: "0.0.0.0", TunnelPort: names.TunnelPort, DataDir: "/var/lib/gluelb", ACMEDirectory: acme.LetsEncryptURL, Resolver: "127.0.0.1:5335"}
	c.DNS.MinTTL.Duration = 30 * time.Second
	c.Limits.Conns = 20000
	c.Limits.ConnsPerSource = 500
	c.Limits.ConnsPerCluster = 5000
	c.Limits.LBsPerCluster = 16
	c.Limits.Idle.Duration = 15 * time.Minute
	if err := yaml.UnmarshalStrict(b, c); err != nil {
		return nil, err
	}
	if c.Zone == "" || c.Name == "" {
		return nil, errors.New("zone and name are required")
	}
	if (c.TLSCert == "") != (c.TLSKey == "") {
		return nil, errors.New("set both tlsCert and tlsKey, or neither to get a certificate automatically")
	}
	if len(c.AllowDomains) == 0 {
		return nil, errors.New(`allowDomains is empty, so nothing would be served; use "*" to allow any domain`)
	}
	if _, _, err := net.SplitHostPort(c.Resolver); err != nil {
		return nil, fmt.Errorf("resolver must be ip:port: %w", err)
	}
	if u, err := url.Parse(c.OTLP.URL); c.OTLP.URL != "" && (err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" || strings.Trim(u.Path, "/") == "" || u.User != nil || u.RawQuery != "") {
		return nil, errors.New("otlp.url must be the full URL, like https://otel.example.com/v1/metrics; a user or token goes in otlp.headers")
	}
	c.Zone, c.Name = names.Normalize(c.Zone), names.Normalize(c.Name)
	if errs := validation.IsDNS1123Label(c.Name); len(errs) > 0 {
		return nil, fmt.Errorf("name %q: %s", c.Name, errs[0])
	}
	for i, d := range c.AllowDomains {
		if d != "*" {
			d = strings.TrimPrefix(names.Normalize(d), "*.") // subdomains are always included
			if errs := validation.IsDNS1123Subdomain(d); len(errs) > 0 {
				return nil, fmt.Errorf("allowDomains %q: %s", d, errs[0])
			}
		}
		c.AllowDomains[i] = d
	}
	return c, nil
}

// connectName is where agents connect, and the name on the certificate.
func (c *Config) connectName() string { return "connect." + c.Name + "." + c.Zone }
