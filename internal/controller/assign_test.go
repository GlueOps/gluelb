package controller

import (
	"context"
	"fmt"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/tools/record"

	"github.com/glueops/gluelb/internal/kube"
)

func TestAssign(t *testing.T) {
	pool := []string{"e1", "e2", "e3"}
	for range 50 {
		got, pend := assign([]lbState{{"a", ""}, {"b", ""}, {"c", ""}, {"d", ""}}, pool)
		if len(got) != 3 || len(pend) != 1 || pend["d"] == "" || got["a"] == got["b"] || got["b"] == got["c"] || got["a"] == got["c"] {
			t.Fatal(got, pend)
		}
		// Kept on every later pass.
		again, _ := assign([]lbState{{"a", got["a"]}, {"b", got["b"]}, {"c", got["c"]}, {"d", ""}}, pool)
		if fmt.Sprint(again) != fmt.Sprint(got) {
			t.Fatal("moved without a reason", got, again)
		}
	}
	// Removing an edge from the pool is how an operator moves its load balancers.
	if got, _ := assign([]lbState{{"a", "gone"}, {"b", "e2"}}, []string{"e2", "e3"}); got["a"] != "e3" || got["b"] != "e2" {
		t.Error(got)
	}
	if got, pend := assign([]lbState{{"a", "gone"}, {"b", "e1"}}, []string{"e1"}); got["a"] != "gone" || pend["a"] == "" {
		t.Error("a published address must never be removed", got, pend)
	}
	if got, _ := assign([]lbState{{"a", "e1"}, {"b", "e1"}}, pool); got["a"] != "e1" || got["b"] == "e1" {
		t.Error("two on one edge", got)
	}
}

func svc(ns, name string) *corev1.Service {
	class := kube.Class
	return &corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name}, Spec: corev1.ServiceSpec{
		Type: corev1.ServiceTypeLoadBalancer, LoadBalancerClass: &class, Ports: []corev1.ServicePort{{Port: 443}}}}
}

func TestReconcile(t *testing.T) {
	ctx := context.Background()
	other := svc("x", "not-ours")
	other.Spec.LoadBalancerClass = nil
	svcs := []*corev1.Service{svc("one", "web"), svc("two", "web"), svc("secret", "web"), other}
	kc := fake.NewClientset(svcs[0], svcs[1], svcs[2], svcs[3])
	c := &controller{cfg: Config{Zone: "edge.test", Select: kube.Selector{Namespaces: kube.Namespaces{"one", "two"}}}, kc: kc, id: "aaa", events: record.NewFakeRecorder(20),
		said: map[string]said{}, last: map[string]string{}, pool: []string{"e1", "e2"}}
	list := func() []*corev1.Service {
		l, _ := kc.CoreV1().Services("").List(ctx, metav1.ListOptions{})
		var out []*corev1.Service
		for i := range l.Items {
			out = append(out, &l.Items[i])
		}
		return out
	}
	addrs := func() map[string]string {
		m := map[string]string{}
		for _, s := range list() {
			m[s.Namespace] = kube.Hostname(s)
		}
		return m
	}
	c.reconcile(ctx, list())
	got := addrs()
	if got["one"] == "" || got["two"] == "" || got["one"] == got["two"] || got["secret"] != "" || got["x"] != "" {
		t.Fatal(got)
	}
	// Another controller wiping the status must not change the address.
	s, _ := kc.CoreV1().Services("one").Get(ctx, "web", metav1.GetOptions{})
	s.Status = corev1.ServiceStatus{}
	kc.CoreV1().Services("one").UpdateStatus(ctx, s, metav1.UpdateOptions{})
	c.reconcile(ctx, list())
	if addrs()["one"] != got["one"] {
		t.Error("address changed after being wiped", got["one"], addrs()["one"])
	}
}

func TestPendingReasonIsRepeated(t *testing.T) {
	rec := record.NewFakeRecorder(20)
	c := &controller{cfg: Config{Zone: "edge.test", Select: kube.Selector{Namespaces: kube.Namespaces{"*"}}}, kc: fake.NewClientset(), id: "aaa", events: rec, said: map[string]said{}, last: map[string]string{}}
	s := []*corev1.Service{svc("one", "web")}
	c.reconcile(context.Background(), s)
	c.reconcile(context.Background(), s)
	if n := len(rec.Events); n != 1 {
		t.Fatal(n, "events")
	}
	v := c.said["one/web"]
	v.at = v.at.Add(-2 * repeatAfter)
	c.said["one/web"] = v
	c.reconcile(context.Background(), s)
	if n := len(rec.Events); n != 2 {
		t.Error("the reason would disappear when Kubernetes deletes the first Event")
	}
}

func TestEnsureKey(t *testing.T) {
	kc := fake.NewClientset()
	ctx := context.Background()
	if _, err := EnsureKey(ctx, kc, "ns", "k", false); err == nil {
		t.Error("a missing existing key must be an error")
	}
	a, err := EnsureKey(ctx, kc, "ns", "k", true)
	b, err2 := EnsureKey(ctx, kc, "ns", "k", true)
	if err != nil || err2 != nil || a == "" || a != b {
		t.Fatal(a, b, err, err2)
	}
}
