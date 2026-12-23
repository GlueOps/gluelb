package agent

import (
	"slices"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	discoverylisters "k8s.io/client-go/listers/discovery/v1"
	"k8s.io/client-go/tools/cache"

	"github.com/glueops/gluelb/internal/kube"
	"github.com/glueops/gluelb/internal/names"
)

func TestEdgesFor(t *testing.T) {
	a := &Agent{history: map[string]map[string]time.Time{}}
	now := time.Now()
	for i, step := range []struct {
		cur   string
		after time.Duration
		want  []string
	}{
		{"e1", 0, []string{"e1"}},
		{"e2", time.Minute, []string{"e1", "e2"}}, // still answers on e1 while DNS changes
		{"e2", moveGrace, []string{"e1", "e2"}},
		{"e2", moveGrace + time.Minute, []string{"e2"}},
		{"e1", moveGrace + 2*time.Minute, []string{"e1", "e2"}},
	} {
		if got := a.edgesFor("lb", step.cur, now.Add(step.after)); !slices.Equal(got, step.want) {
			t.Errorf("step %d: %v, want %v", i, got, step.want)
		}
	}
}

func TestPlan(t *testing.T) {
	port, name, node := int32(8443), "websecure", "n1"
	ix := cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{cache.NamespaceIndex: cache.MetaNamespaceIndexFunc})
	class := kube.Class
	svc := func(ns, svcName, id, edge string) *corev1.Service {
		ix.Add(&discoveryv1.EndpointSlice{
			ObjectMeta:  metav1.ObjectMeta{Namespace: ns, Name: svcName + "-x", Labels: map[string]string{discoveryv1.LabelServiceName: svcName}},
			AddressType: discoveryv1.AddressTypeIPv4, Ports: []discoveryv1.EndpointPort{{Name: &name, Port: &port}},
			Endpoints: []discoveryv1.Endpoint{{Addresses: []string{"10.0.0.1"}, NodeName: &node}},
		})
		s := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: svcName, Annotations: map[string]string{kube.HostnameAnnotation: ns + ".test"}},
			Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeLoadBalancer, LoadBalancerClass: &class, Ports: []corev1.ServicePort{{Name: name, Port: 443}}}}
		s.Status.LoadBalancer.Ingress = []corev1.LoadBalancerIngress{{Hostname: names.Address{LB: names.LB(ns, svcName), ID: id, Edge: edge}.Host("edge.test")}}
		return s
	}
	a := &Agent{id: "mine", cfg: Config{Zone: "edge.test", Node: "n1", Select: kube.Selector{Namespaces: kube.Namespaces{"ok", "other-id"}}}, slices: discoverylisters.NewEndpointSliceLister(ix), history: map[string]map[string]time.Time{}, warned: map[string]bool{}}
	now := time.Now()
	ok, lb := svc("ok", "web", "mine", "e1"), names.LB("ok", "web")
	// Published before its namespace was removed from the list: it must stop being served even though it keeps its address.
	tenant := svc("tenant", "web", "mine", "e2")
	want, hosts := a.plan([]*corev1.Service{ok, tenant, svc("other-id", "web", "someone-else", "e3")}, now)
	if len(want) != 1 || !slices.Equal(want["e1"], []string{lb}) || !slices.Equal(hosts["e1"], []string{"ok.test"}) || len(a.pods) != 1 {
		t.Fatal(want, hosts, a.pods)
	}
	want, _ = a.plan([]*corev1.Service{svc("ok", "web", "mine", "e4")}, now.Add(time.Minute))
	if len(want) != 2 || len(want["e1"]) != 1 || len(want["e4"]) != 1 {
		t.Error("a moved load balancer must be served on both edges for a while:", want)
	}
}

func TestLocalPods(t *testing.T) {
	no, port, name, here, there := false, int32(8443), "websecure", "n1", "n2"
	ep := func(ip string, node *string, ready *bool) discoveryv1.Endpoint {
		return discoveryv1.Endpoint{Addresses: []string{ip}, NodeName: node, Conditions: discoveryv1.EndpointConditions{Ready: ready}}
	}
	ix := cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{cache.NamespaceIndex: cache.MetaNamespaceIndexFunc})
	ix.Add(&discoveryv1.EndpointSlice{
		ObjectMeta:  metav1.ObjectMeta{Namespace: "ns", Name: "web-x", Labels: map[string]string{discoveryv1.LabelServiceName: "web"}},
		AddressType: discoveryv1.AddressTypeIPv4,
		Ports:       []discoveryv1.EndpointPort{{Name: &name, Port: &port}},
		Endpoints:   []discoveryv1.Endpoint{ep("10.0.0.1", &here, nil), ep("10.0.0.2", &there, nil), ep("10.0.0.3", &here, &no), ep("192.0.2.9", &here, nil)},
	})
	a := &Agent{cfg: Config{Node: "n1", NodeIP: "192.0.2.9"}, slices: discoverylisters.NewEndpointSliceLister(ix), warned: map[string]bool{}}
	s := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: "web"}}
	if got := a.localPods(s, corev1.ServicePort{Name: name}); !slices.Equal(got, []string{"10.0.0.1:8443"}) {
		t.Error(got) // not another node's, not unready, not hostNetwork
	}
}
