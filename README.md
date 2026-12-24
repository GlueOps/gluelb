# GlueLB

Gives Kubernetes `LoadBalancer` Services public HTTPS through a small, shared pool of edge VMs. It works from behind NAT,
keeps TLS encrypted all the way to your ingress, and your ingress sees the visitor's real IP without PROXY protocol.

**Status: early.** Tested end to end on small servers at one provider, with public DNS, Let's Encrypt and a k3s cluster behind NAT.
Not yet run in production or under heavy load over the internet. See [Limits](#limits) for what is untested.

## How it works
- Each load balancer gets its own edge, chosen at random and then kept. Clusters share edges; two load balancers in one
  cluster never do, because browsers reuse connections between sites on the same IP. So you need as many edges as your
  busiest cluster has load balancers. Extra ones stay pending until you add an edge.
- A Service's address looks like `<service>-<hash>.<cluster id>.<edge>.<zone>`. Your DNS points hostnames at it, and that
  DNS is the only record of who owns a hostname. The cluster ID is a hash of the cluster's key, so nobody can fake it.
- GlueLB does not check edges itself. If one dies, its load balancers are down until it returns, or until its SRV record is
  removed, which moves them to free edges. [Route53 health checks can do that for you](docs/failover.md).

## Quick start
1. **Create the edges:** one small VM per load balancer in your busiest cluster, plus a spare if you want failover. Paste the
   [script](docs/run-an-edge.md#quick-start) into each VM's user data, and open ports 80, 443 and 7000.
2. **Point DNS at them,** with the [OpenTofu module](modules/route53-edges) on Route53, or by hand:
   [step 1](docs/run-an-edge.md#step-by-step), and step 4 once the edge has its certificate and logs `edge ready`.
3. **Install the chart** in each cluster, as below. It finds the edges through DNS.
4. **Give your ingress controller's Service** a hostname, as below, and a class unless you set `default=true`.

## Use it in a cluster
You need at least one running edge first. `zone` is the edges' DNS zone.

```bash
helm upgrade --install gluelb oci://ghcr.io/glueops/charts/gluelb -n gluelb --create-namespace --set zone=edge.example.com \
  --version 0.5.1  # x-release-please-version
```
To upgrade, upgrade the edges first, then run the same command with the new [release](https://github.com/GlueOps/gluelb/releases).

Then give your ingress controller's Service a class and a hostname, usually in its Helm values:
```yaml
apiVersion: v1
kind: Service
metadata:
  name: ingress
  annotations:
    external-dns.kubernetes.io/hostname: public.captain.example.com # before external-dns v0.22: external-dns.alpha.kubernetes.io/hostname
spec:
  type: LoadBalancer
  loadBalancerClass: gluelb.glueops.dev/edge # cannot be added to an existing LoadBalancer Service
  selector: {app: ingress}
  ports: [{name: https, port: 443}]
```
The [complete example](docs/example.md) shows the whole setup with two load balancers, from DNS to a working site.

Or set `default=true` to take every LoadBalancer Service that names no class, including existing ones. **That makes them
public**, so list the namespaces if some must stay internal.

**Other load balancer controllers** can fight over the same Services:
- k3s's ServiceLB ignores the class and may wipe the address. Disable it with `--disable=servicelb`.
- GlueKube's CCM takes any Service with a `use-as-loadbalancer` label. Remove that label.
- With `default=true`, remove chisel-operator and the like first. If one leaves its finalizer on a Service
  (`metadata.finalizers`), delete that too, or the Service cannot be deleted later.

**Leaving:** turning `default` off, unlisting a namespace or uninstalling stops the traffic, but the Services keep their
address, and external-dns keeps publishing it. Move them to another load balancer first.

An edge lets a cluster connect only once a hostname in an allowed domain points at it. The agent takes that hostname from
the **Service's** external-dns `hostname` annotation, under its old or new name, or from `gluelb.glueops.dev/hostname`. One
of them must be on the Service; hostnames that are only on Ingresses are not checked.

- **With external-dns**, records are created for you.
- **Without it**, create one record: `*.captain.example.com CNAME <address>`. Back up the key Secret `gluelb-key`: a rebuilt
  cluster with a new key gets a new address, and so does a load balancer whose edge is removed from the pool.

**Custom domains** need no change on the edges. Point them at your Service's hostname, or another name in an allowed domain:
`shop.example.net CNAME public.captain.example.com`. Certificates over HTTP-01 work. A CNAME straight to the load balancer's own
address does not. external-dns creates that for a hostname on an Ingress, so add the annotation
`external-dns.kubernetes.io/target: public.captain.example.com` there (`external-dns.alpha.kubernetes.io/target` before v0.22).

**Behind a CDN or proxy, and for bare domains** such as `example.net`, DNS leads elsewhere. The domain's owner then says where it
belongs with one routing record, for that name and everything below it:
```
_gluelb.example.net  CNAME  public.captain.example.com
```
It only counts for hostnames whose own DNS does not lead to a load balancer. The closest one wins. Visitors who know the record can
connect to your ingress directly, so if you rely on the CDN's firewall, let only the CDN in there.
- **CloudFront:** use a hostname of your cluster as the origin, and the origin request policy `AllViewer`, so that your app sees the
  visitor's hostname. CloudFront needs a trusted certificate for the origin's hostname or the visitor's. Ingress controllers choose it by
  the visitor's, so either issue one for that, or make one for the origin's the default certificate. With `AllViewerExceptHostHeader` you
  need neither that nor the routing record, but your app sees the origin's hostname.
- **Cloudflare:** use the SSL mode "Full (strict)", and make the routing record itself "DNS only" and not flattened. The site needs its own certificate,
  over DNS-01 or issued before you turn the proxy on.
- **Bare domains:** point them at your Service's hostname with your DNS provider's ALIAS, ANAME or flattened CNAME. A fixed IP stops
  working when the load balancer moves to another edge. Route53 cannot do this: redirect to `www` there, or put CloudFront in front.

If tenants can create Services, list the namespaces that may publish: `--set 'namespaces={ingress}'`.

If a hostname does not work, `curl http://<hostname>` says why, or behind a CDN
`curl -H 'Host: <hostname>' http://<your Service's hostname>`. If it says the cluster is not connected, look at
`kubectl -n gluelb logs -l app.kubernetes.io/name=gluelb-agent --prefix --tail=50`.

## More
- [Complete example](docs/example.md): two edges, two load balancers and an app on each
- [Run an edge](docs/run-an-edge.md): quick start, setup, sizing, upgrades and retiring one
- [Automatic failover](docs/failover.md): with Route53 health checks
- [Chart values](chart/README.md)
- [OpenTofu module](modules/route53-edges): the edges' DNS records and health checks on Route53
- [Metrics](docs/metrics.md): what is exported and what to alert on

## Limits
- HTTPS on port 443 only. Port 80 redirects. No raw TCP, UDP or IPv6.
- Ingress pods with `hostNetwork` are not supported.
- Works with flannel (k3s), Calico (iptables and eBPF mode) and Cilium. EKS is untested.
- If Cilium replaces kube-proxy and has `bpf.masquerade: true`, also set `bpf.hostLegacyRouting: true` in Cilium's Helm values, then
  run `kubectl -n kube-system rollout restart ds/cilium`. Without it, sites do not load: Cilium sends the ingress's replies out of the
  node instead of back through GlueLB. `bpf.datapathMode: netkit` and `netkit-l2` cannot use this setting, so they are not supported.
- NetworkPolicies on ingress pods apply to visitors on k3s, Cilium and Calico in eBPF mode, so they must allow visitor IPs. On Calico
  in iptables mode they do not apply.
- Whoever runs an edge could obtain certificates for hostnames pointed at it.
- The agent's namespace needs `pod-security.kubernetes.io/enforce: privileged` if your cluster enforces Pod Security.

## License
[Apache 2.0](LICENSE). Report security problems privately through the repository's **Security** tab.
