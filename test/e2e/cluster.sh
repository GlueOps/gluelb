#!/bin/bash
# cluster.sh <a|b>: a throwaway captain with the platform chart's ingress, DNS and certificate settings. b uses Calico like gluekube.
set -euo pipefail; cd "$(dirname "$0")"; mkdir -p run; c=$1; n=gluelb-$c; D=captain-$c.example.com; T0=$SECONDS
say(){ echo "[$(date +%T) +$((SECONDS-T0))s] $*"; }
say "TASK: create cluster $n and install gluelb, Traefiks, external-dns, cert-manager and test apps"
export KUBECONFIG=$PWD/run/$c.kubeconfig HELM_REPOSITORY_CONFIG=$PWD/run/hr-$c.yaml HELM_REPOSITORY_CACHE=$PWD/run/hc-$c
# a takes Services without a class, like chisel-operator did; b opts them in one by one
def=true class=; [ $c = b ] && { def=false; class=', loadBalancerClass: gluelb.glueops.dev/edge'; }
x=(); [ $c = b ] && x=(--k3s-arg '--flannel-backend=none@server:*' --k3s-arg '--disable-network-policy@server:*')
KUBECONFIG=/dev/null k3d cluster create $n --network gluelb-nodes --servers 1 --agents 2 --no-lb --image "$(cat k3s-image)" --registry-config registries.yaml --kubeconfig-update-default=false --kubeconfig-switch-context=false --wait=false --k3s-arg '--disable=traefik@server:*' --k3s-arg '--disable=servicelb@server:*' "${x[@]}" >/dev/null
for h in server-0 agent-0 agent-1; do docker exec k3d-$n-$h sh -c 'head -c16 /dev/urandom | od -An -tx1 | tr -d " \n" > /etc/machine-id'; done
(umask 077; k3d kubeconfig get $n > $KUBECONFIG)
for i in $(seq 40); do kubectl get ns kube-system >/dev/null 2>&1 && break; sleep 1; done
k3d image import gluelb:test -c $n >/dev/null & imp=$!
kubectl apply -f - >/dev/null <<Z
apiVersion: v1
kind: ConfigMap
metadata: {name: coredns-custom, namespace: kube-system}
data:
  test.server: |
    example.com:53 {
      forward . 10.80.0.250
      cache 5
    }
    example.net:53 {
      forward . 10.80.0.250
      cache 5
    }
Z
if [ $c = b ]; then helm upgrade --install calico tigera-operator --repo https://repo.gpkg.io/repository/helm-tigera --version v3.31.4 -n tigera-operator --create-namespace -f calico-values.yaml >/dev/null; fi
for i in $(seq 12); do kubectl wait --for=condition=Ready node --all --timeout=8s >/dev/null 2>&1 && break; say "waiting for nodes"; done
say "nodes ready"
# CoreDNS may have started before its settings above arrived, and its own reload does not always pick them up.
kubectl -n kube-system rollout restart deploy/coredns >/dev/null; kubectl -n kube-system rollout status deploy/coredns --timeout=60s >/dev/null
dns=$(kubectl -n kube-system get svc kube-dns -o jsonpath='{.spec.clusterIP}')
for i in $(seq 30); do docker exec k3d-$n-server-0 nslookup connect.e1.edge.example.com $dns 2>/dev/null | grep -q 10.80.0.11 && break; [ $i = 30 ] && { say "the cluster's DNS does not know the test zones"; kubectl -n kube-system logs deploy/coredns --tail=20; exit 1; }; sleep 1; done
say "cluster DNS ready"
wait $imp
kubectl create ns gluelb >/dev/null; kubectl -n gluelb create configmap edge-ca --from-file=ca.crt=run/ca.crt.all >/dev/null
cat > run/edge-$c.yaml <<Z
zone: edge.example.com
caConfigMap: edge-ca
namespaces: [glueops-core-public-traefik, glueops-core-platform-traefik, glueops-core-public-ingress-nginx, default]
default: $def
image: {repository: docker.io/library/gluelb, tag: test, pullPolicy: Never}
env: {POLL_INTERVAL: 3s}
metrics: {enabled: true}
Z
helm upgrade --install gluelb ../../chart -n gluelb -f run/edge-$c.yaml >/dev/null
tv(){ cat <<Z
image: {registry: dockerhub.repo.gpkg.io, repository: library/traefik}
ingressClass: {enabled: true, isDefaultClass: false, name: $1}
providers:
  kubernetesIngress: {enabled: true, ingressClass: $1, publishedService: {enabled: true}}
  kubernetesCRD: {enabled: true, ingressClass: $1}
service:
  annotations: {external-dns.kubernetes.io/hostname: $2.$D}
  spec: {type: LoadBalancer, externalTrafficPolicy: Local$class}
deployment: {replicas: 2}
affinity: {podAntiAffinity: {requiredDuringSchedulingIgnoredDuringExecution: [{topologyKey: kubernetes.io/hostname, labelSelector: {matchLabels: {app.kubernetes.io/name: traefik}}}]}}
Z
}
tr_(){ tv $2 $3 > run/tv-$c-$2.yaml; helm upgrade --install $1 traefik --repo https://traefik.github.io/charts --version 43.3.1 -n $1 --create-namespace -f run/tv-$c-$2.yaml "${@:4}" >/dev/null; }
cm(){ helm upgrade --install cert-manager cert-manager --repo https://charts.jetstack.io --version v1.21.3 -n cert-manager --create-namespace --set crds.enabled=true --set "extraArgs={--dns01-recursive-nameservers-only=false}" >/dev/null; }
ed(){ cat > run/ed-$c.yaml <<Z
provider: {name: rfc2136}
domainFilters: [$D]
policy: sync
txtPrefix: extdns-
interval: 5s
sources: [traefik-proxy, ingress, service]
extraArgs: [--rfc2136-host=10.80.0.250, --rfc2136-port=53, --rfc2136-zone=$D, "--rfc2136-tsig-secret=$(cat run/tsig-$c)", --rfc2136-tsig-secret-alg=hmac-sha256, --rfc2136-tsig-keyname=captain-$c, --rfc2136-tsig-axfr, --rfc2136-min-ttl=5s]
Z
helm upgrade --install external-dns external-dns --repo https://kubernetes-sigs.github.io/external-dns --version 1.23.0 -n external-dns --create-namespace -f run/ed-$c.yaml >/dev/null; }
tr_ glueops-core-public-traefik public-traefik public-v2 # installs the CRDs the others need
tr_ glueops-core-platform-traefik platform-traefik platform-v2 --skip-crds & p1=$!
tr_ glueops-core-public-ingress-nginx public ingress --skip-crds & p2=$! # a third ingress; Traefik stands in for nginx
cm & p3=$!; ed & p4=$!
wait $p1; wait $p2; wait $p3; wait $p4
ing(){ printf 'apiVersion: networking.k8s.io/v1\nkind: Ingress\nmetadata: {name: %s}\nspec:\n  ingressClassName: %s\n  tls: [{hosts: [%s]}]\n  rules: [{host: %s, http: {paths: [{path: /, pathType: Prefix, backend: {service: {name: whoami, port: {number: 80}}}}]}}]\n---\n' $1 $2 $3 $3; }
{ printf 'apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: whoami}\nspec:\n  replicas: 2\n  selector: {matchLabels: {app: whoami}}\n  template:\n    metadata: {labels: {app: whoami}}\n    spec: {containers: [{name: w, image: "dockerhub.repo.gpkg.io/traefik/whoami:v1.11.0", env: [{name: WHOAMI_NAME, value: cluster-%s}]}]}\n---\napiVersion: v1\nkind: Service\nmetadata: {name: whoami}\nspec: {selector: {app: whoami}, ports: [{port: 80}]}\n---\n' $c
printf 'apiVersion: v1\nkind: Namespace\nmetadata: {name: internal}\n---\napiVersion: v1\nkind: Service\nmetadata: {name: internal, namespace: internal}\nspec: {type: LoadBalancer, selector: {app: whoami}, ports: [{port: 443}]}\n---\n'
ing app public-traefik app.$D; ing grafana platform-traefik grafana.$D; ing legacy public legacy.$D; ing shop public-traefik shop.tenant.example.net; ing cdn public-traefik cdn.tenant.example.net; ing bare public-traefik tenant.example.net
if [ $c = b ]; then ing steal public-traefik app.captain-a.example.com; fi; } | kubectl apply -f - >/dev/null
for r in "gluelb deploy/gluelb-controller" "gluelb ds/gluelb-agent" "glueops-core-public-traefik deploy/glueops-core-public-traefik" "glueops-core-platform-traefik deploy/glueops-core-platform-traefik" "glueops-core-public-ingress-nginx deploy/glueops-core-public-ingress-nginx-traefik" "external-dns deploy/external-dns" "default deploy/whoami"; do set -- $r; kubectl -n $1 rollout status $2 --timeout=60s | tail -1; done
kubectl get svc -A | grep LoadBalancer; say "DONE"
