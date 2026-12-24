package kube

import (
	"slices"
	"testing"

	corev1 "k8s.io/api/core/v1"
)

func TestNamespaces(t *testing.T) {
	for _, s := range []string{"", ",", " "} {
		if _, err := ParseNamespaces(s); err == nil {
			t.Errorf("%q must not allow everything", s)
		}
	}
	n, err := ParseNamespaces("a, b")
	if err != nil || !n.Allow("a") || !n.Allow("b") || n.Allow("c") {
		t.Error(n, err)
	}
	if n, _ := ParseNamespaces("*"); !n.Allow("anything") {
		t.Error("* must allow all")
	}
}

func TestProofHosts(t *testing.T) {
	s := &corev1.Service{}
	if ProofHosts(s) != nil {
		t.Error("no annotation, no hosts")
	}
	s.Annotations = map[string]string{oldExternalDNSAnnotation: "a.test, *.b.test", externalDNSAnnotation: "a.test,d.test", HostnameAnnotation: "c.test"}
	if got := ProofHosts(s); !slices.Equal(got, []string{"c.test", "a.test", "d.test", "gluelb-check.b.test"}) {
		t.Error(got)
	}
}

func TestClaims(t *testing.T) {
	mine, other := Class, "tunnel.example/other"
	svc := func(ns string, class *string) *corev1.Service {
		s := &corev1.Service{Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeLoadBalancer, LoadBalancerClass: class}}
		s.Namespace = ns
		return s
	}
	for _, c := range []struct {
		name          string
		s             *corev1.Service
		def           bool
		ours, allowed bool
	}{
		{"our class", svc("ok", &mine), false, true, true},
		{"our class in a refused namespace is reported", svc("tenant", &mine), true, true, false},
		{"no class, not the default", svc("ok", nil), false, false, true},
		{"no class, the default", svc("ok", nil), true, true, true},
		{"no class in an unlisted namespace, such as an internal ingress", svc("internal", nil), true, false, false},
		{"another controller's class", svc("ok", &other), true, false, true},
		{"not a load balancer", &corev1.Service{}, true, false, false},
	} {
		if ours, allowed := (Selector{Namespaces: Namespaces{"ok"}, Default: c.def}).Claims(c.s); ours != c.ours || allowed != c.allowed {
			t.Errorf("%s: ours=%v allowed=%v", c.name, ours, allowed)
		}
	}
}
