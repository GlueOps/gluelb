// Package kube holds what the agent and the controller share about Kubernetes.
package kube

import (
	"context"
	"errors"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/cache"
)

const (
	// Class is the loadBalancerClass that opts a Service in.
	Class = "gluelb.glueops.dev/edge"
	// SeedKey is the Secret entry holding the cluster's private key.
	SeedKey = "seed"
	// HostnameAnnotation names a hostname that points at the Service, for users without external-dns.
	HostnameAnnotation = "gluelb.glueops.dev/hostname"
	// external-dns renamed its annotations in v0.22 and reads only one of the two.
	externalDNSAnnotation    = "external-dns.kubernetes.io/hostname"
	oldExternalDNSAnnotation = "external-dns.alpha.kubernetes.io/hostname"
)

func Client() (kubernetes.Interface, error) {
	c, err := rest.InClusterConfig()
	if err != nil {
		return nil, err
	}
	return kubernetes.NewForConfig(c)
}

// Selector decides which Services are ours.
type Selector struct {
	Namespaces Namespaces
	Default    bool // also take LoadBalancer Services that name no class
}

// Claims reports whether a Service asks for us. One that names our class but is in a namespace that may not publish is
// ours to refuse; without a class it was simply not meant for us.
func (sel Selector) Claims(s *corev1.Service) (ours, allowed bool) {
	allowed = sel.Namespaces.Allow(s.Namespace)
	if s.Spec.Type != corev1.ServiceTypeLoadBalancer {
		return false, allowed
	}
	if c := s.Spec.LoadBalancerClass; c != nil {
		return *c == Class, allowed
	}
	return sel.Default && allowed, allowed
}

// HTTPS returns the Service's port 443.
func HTTPS(s *corev1.Service) (corev1.ServicePort, bool) {
	for _, p := range s.Spec.Ports {
		if p.Port == 443 && (p.Protocol == "" || p.Protocol == corev1.ProtocolTCP) {
			return p, true
		}
	}
	return corev1.ServicePort{}, false
}

// ProofHosts lists hostnames whose DNS should point at the Service. The edge looks them up to decide whether to let
// this cluster connect.
func ProofHosts(s *corev1.Service) []string {
	var out []string
	for _, a := range []string{HostnameAnnotation, externalDNSAnnotation, oldExternalDNSAnnotation} {
		for h := range strings.SplitSeq(s.Annotations[a], ",") {
			h = strings.Replace(strings.TrimSpace(h), "*", "gluelb-check", 1) // any name under a wildcard proves it
			if h != "" && !slices.Contains(out, h) {
				out = append(out, h)
			}
		}
	}
	return out
}

// Hostname is the address published in a Service's status.
func Hostname(s *corev1.Service) string {
	if in := s.Status.LoadBalancer.Ingress; len(in) == 1 {
		return in[0].Hostname
	}
	return ""
}

// Namespaces lists whose Services may be published; "*" allows all.
type Namespaces []string

func (n Namespaces) Allow(ns string) bool { return slices.Contains(n, "*") || slices.Contains(n, ns) }

// ParseNamespaces refuses an empty list, so a restriction that was left blank does not silently allow everyone.
func ParseNamespaces(s string) (Namespaces, error) {
	var out Namespaces
	for n := range strings.SplitSeq(s, ",") {
		if n = strings.TrimSpace(n); n != "" {
			out = append(out, n)
		}
	}
	if len(out) == 0 {
		return nil, errors.New(`no namespaces are allowed; use "*" to allow all`)
	}
	return out, nil
}

// Watch starts the informers and returns a channel that signals, without queueing up, that something changed.
func Watch(ctx context.Context, f informers.SharedInformerFactory, inf ...cache.SharedIndexInformer) (chan struct{}, error) {
	changed := make(chan struct{}, 1)
	h := cache.ResourceEventHandlerFuncs{
		AddFunc:    func(any) { Poke(changed) },
		UpdateFunc: func(any, any) { Poke(changed) },
		DeleteFunc: func(any) { Poke(changed) },
	}
	for _, i := range inf {
		if _, err := i.AddEventHandler(h); err != nil {
			return nil, err
		}
	}
	f.Start(ctx.Done())
	for t, ok := range f.WaitForCacheSync(ctx.Done()) {
		if !ok {
			return nil, errors.New("could not read " + t.String())
		}
	}
	return changed, nil
}

func Poke(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}
