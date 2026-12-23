package controller

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"log/slog"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/glueops/gluelb/internal/kube"
)

// EnsureKey returns the cluster's key, creating it once. Helm must not own this Secret: a new key means a new
// cluster ID, and Argo CD renders charts repeatedly.
func EnsureKey(ctx context.Context, kc kubernetes.Interface, ns, name string, create bool) (string, error) {
	api := kc.CoreV1().Secrets(ns)
	s, err := api.Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) && create {
		seed := make([]byte, 32)
		rand.Read(seed)
		_, err = api.Create(ctx, &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: name, Labels: map[string]string{"app.kubernetes.io/part-of": "gluelb"}},
			Data:       map[string][]byte{kube.SeedKey: []byte(base64.StdEncoding.EncodeToString(seed))},
		}, metav1.CreateOptions{})
		if err == nil {
			slog.Info("created cluster key", "secret", ns+"/"+name)
		} else if !apierrors.IsAlreadyExists(err) {
			return "", err
		}
		s, err = api.Get(ctx, name, metav1.GetOptions{})
	}
	if err != nil {
		return "", fmt.Errorf("cluster key %s/%s: %w", ns, name, err)
	}
	return string(s.Data[kube.SeedKey]), nil
}
