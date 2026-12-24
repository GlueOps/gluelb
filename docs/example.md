# Complete example
One cluster with two load balancers: `public` for your apps and `platform` for tools like Grafana. Each load balancer in a
cluster needs its own edge, so this takes two edges. Other clusters can use the same two, once
their domains are in `allowDomains` on both.

| | Name used here |
|---|---|
| Domain of the edges | `edge.example.com` |
| Domain of the cluster | `captain.example.com` |
| Edges | `e1` on 203.0.113.11, `e2` on 203.0.113.12 |

## 1. Edges
Follow [Run an edge](run-an-edge.md) for both, on two VMs or on one VM with two IPs. The DNS records, of
which the SRV records come last, once both edges are ready:
```
*.e1.edge.example.com          A    203.0.113.11
*.e2.edge.example.com          A    203.0.113.12
_gluelb._tcp.edge.example.com  SRV  0 0 7000 connect.e1.edge.example.com.
_gluelb._tcp.edge.example.com  SRV  0 0 7000 connect.e2.edge.example.com.
```
The first edge's `edge.yaml`. The second has `name: e2`:
```yaml
zone: edge.example.com
name: e1
allowDomains: [captain.example.com]
```

## 2. GlueLB in the cluster
On k3s, first turn off its own load balancer with `--disable=servicelb`, or it may wipe the addresses. The
[README](../README.md#use-it-in-a-cluster) lists others that conflict.
```bash
helm upgrade --install gluelb oci://ghcr.io/glueops/charts/gluelb -n gluelb --create-namespace --set zone=edge.example.com \
  --version 0.4.0  # x-release-please-version
```

## 3. Two ingress controllers
This uses Traefik. Any ingress controller works, as long as its Service gets the same annotation and `loadBalancerClass`.
Save as `public.yaml`:
```yaml
ingressClass: {name: public, isDefaultClass: false}
providers:
  kubernetesIngress: {ingressClass: public, publishedService: {enabled: true}}
  kubernetesCRD: {ingressClass: public}
deployment: {replicas: 2}
service:
  annotations:
    external-dns.kubernetes.io/hostname: public.captain.example.com # before external-dns v0.22: external-dns.alpha.kubernetes.io/hostname
  spec:
    type: LoadBalancer
    loadBalancerClass: gluelb.glueops.dev/edge
```
```bash
sed 's/public/platform/g' public.yaml > platform.yaml
helm install public traefik --repo https://traefik.github.io/charts -n public --create-namespace -f public.yaml
helm install platform traefik --repo https://traefik.github.io/charts -n platform --create-namespace -f platform.yaml --skip-crds
```
Each Service gets an address on a different edge. If one stays `<pending>`, `kubectl describe` on it says why:
```console
$ kubectl get svc -A | grep edge.example.com
platform   platform-traefik   LoadBalancer   10.43.7.21    platform-traefik-<hash>.<cluster id>.e1.edge.example.com   ...
public     public-traefik     LoadBalancer   10.43.88.140  public-traefik-<hash>.<cluster id>.e2.edge.example.com     ...
```

## 4. DNS for the cluster
**With external-dns**, there is nothing to do: it creates these records, and one for every Ingress.

**Without it**, create one record per load balancer, then point each app at one of the two names:
```
public.captain.example.com    CNAME  public-traefik-<hash>.<cluster id>.e2.edge.example.com.
platform.captain.example.com  CNAME  platform-traefik-<hash>.<cluster id>.e1.edge.example.com.
app.captain.example.com       CNAME  public.captain.example.com.
grafana.captain.example.com   CNAME  platform.captain.example.com.
```

## 5. An app on each
The ingress class decides which load balancer an app uses:
```yaml
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata: {name: app}
spec:
  ingressClassName: public # or platform
  tls: [{hosts: [app.captain.example.com], secretName: app-tls}]
  rules:
    - host: app.captain.example.com
      http:
        paths: [{path: /, pathType: Prefix, backend: {service: {name: app, port: {number: 80}}}}]
```
Certificates work as usual, for example from cert-manager with HTTP-01 or DNS-01. With HTTP-01, the solver must use the
same ingress class as the app. GlueLB never sees the certificates.

## 6. Check that it works
```console
$ curl -s -o /dev/null -w '%{http_code} %{redirect_url}\n' http://app.captain.example.com
302 https://app.captain.example.com/
```
A redirect means that DNS is right and the cluster is connected. Without `-o /dev/null`, anything else comes with the reason,
such as a missing DNS record. Then open `https://app.captain.example.com`: your app sees your real IP in `X-Forwarded-For`.
