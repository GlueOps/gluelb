# GlueLB

Gives Kubernetes `LoadBalancer` Services public HTTPS through a small, shared pool of edge VMs. It works from behind NAT,
keeps TLS encrypted all the way to your ingress, and your ingress sees the visitor's real IP without PROXY protocol.

**Status: early. Tested only with local containers and fake DNS, not on real infrastructure.**

## How it works
- Each load balancer gets its own edge, chosen at random and then kept. Clusters share edges; two load balancers in one
  cluster never do, because browsers reuse connections between sites on the same IP. So you need as many edges as your
  busiest cluster has load balancers. Extra ones stay pending until you add an edge.
- A Service's address looks like `<service>-<hash>.<cluster id>.<edge>.<zone>`. Your DNS points hostnames at it, and that
  DNS is the only record of who owns a hostname. The cluster ID is a hash of the cluster's key, so nobody can fake it.
- There is no automatic failover. If an edge dies, its load balancers are down until it returns, or until you remove its
  SRV record, which moves them to free edges.

## Use it in a cluster
You need at least one running edge first: see [Run an edge](#run-an-edge). `zone` is its DNS zone.

```bash
helm install gluelb oci://ghcr.io/glueops/charts/gluelb -n gluelb --create-namespace --set zone=edge.example.com
```
This installs the latest [release](https://github.com/GlueOps/gluelb/releases). If there is none yet, build the image, push it
to a registry your cluster can pull from, and install `./chart` with `image.repository` and `image.tag` set.

Create your ingress Service with `loadBalancerClass: gluelb.glueops.dev/edge`. The class cannot be added to an existing
LoadBalancer Service.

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
the **Service's** `external-dns.alpha.kubernetes.io/hostname` annotation, or from `gluelb.glueops.dev/hostname`. One of
the two must be on the Service; hostnames that are only on Ingresses are not checked.

- **With external-dns**, records are created for you.
- **Without it**, create one record: `*.captain.example.com CNAME <address>`. Back up the key Secret `gluelb-key`: a rebuilt
  cluster with a new key gets a new address, and so does a load balancer whose edge is removed from the pool.

If tenants can create Services, list the namespaces that may publish: `--set 'namespaces={ingress}'`.

If a hostname does not work, `curl http://<hostname>` says why. If it says the cluster is not connected, look at
`kubectl -n gluelb logs -l app.kubernetes.io/name=gluelb-agent --prefix --tail=50`.

## Run an edge
One VM per edge, with ports 80, 443 and 7000 open.

1. **DNS.** Agents find the pool through the SRV records, so adding an edge needs no change in any cluster:
   ```
   connect.e1.edge.example.com    A    <ip>
   *.e1.edge.example.com          A    <ip>
   _gluelb._tcp.edge.example.com SRV  0 0 7000 connect.e1.edge.example.com.
   ```
2. **Resolver.** Run a recursive resolver on the VM. Security depends on it: it throws away forged records, which would
   otherwise let strangers past `allowDomains`, so never point the edge straight at an authoritative server. Keep its
   cache short. Without that, a new hostname can fail for up
   to 15 minutes, because the edge usually asks for it before the record exists. For Unbound:
   ```
   server:
     cache-max-negative-ttl: 10
     cache-max-ttl: 60
   ```
3. **Certificate** for `connect.e1.edge.example.com`, publicly trusted. Use a DNS-01 challenge, because the edge itself
   uses port 80. Copy the full chain into
   `/etc/gluelb`; symlinks out of it do not work in the container. When the files change, the edge restarts and open
   connections drop.
4. **Config** in `/etc/gluelb/edge.yaml`:
   ```yaml
   zone: edge.example.com
   name: e1
   allowDomains: [captain.example.com]  # and everything below; "*" lets anyone in
   resolver: 127.0.0.1:53
   tlsCert: /etc/gluelb/tls.crt
   tlsKey: /etc/gluelb/tls.key
   # Optional, with their defaults:
   # metrics: ""  # e.g. 10.0.0.5:9180, a private address your Prometheus can reach
   dns: {minTTL: 30s}
   limits: {conns: 20000, connsPerSource: 500, connsPerCluster: 5000, lbsPerCluster: 16, idle: 15m}
   ```
   Hostnames outside `allowDomains` also work if they CNAME through a name inside it, so tenants can use their own domains.
5. **Run it.** A restart policy is required: the edge exits when it cannot continue properly. Files must be owned by root.
   ```bash
   docker run -d --name gluelb --network host --restart unless-stopped --read-only --cap-drop ALL \
     --cap-add NET_BIND_SERVICE -v /etc/gluelb:/etc/gluelb:ro ghcr.io/glueops/gluelb:VERSION edge
   ```

Upgrade edges before clusters. While an edge is down, a cluster upgrade waits on nodes that serve only through that edge.

**To retire an edge:**
1. Add a replacement first. A load balancer moves only if there is an edge its cluster does not use yet.
2. Remove the edge's SRV record. Load balancers connect to their new edge, then external-dns updates the records.
3. Check that no Service address in any cluster, and no record you made by hand, still names the edge.
4. Wait 10 minutes for old DNS answers to expire, then delete the VM. Don't upgrade the agents or put the edge back in the pool
   in this time.

**Size:** plan for 4 file handles and about 200 KB of memory per open visitor connection, so 4 GB for the default limit of
20,000. One edge cannot go much beyond 28,000, because each visitor uses a local port. In a local test one edge held 19,500
connections and passed about 11 Gbit/s on 4 cores of a server CPU.

## Metrics
Prometheus metrics are off by default. On an edge, set `metrics`; in a cluster, set `metrics.enabled=true`, and
`metrics.podMonitor.enabled=true` with the Prometheus Operator. They have no authentication. Agents use the node's network, so
theirs are on every node's IP at port 27072: allow only your Prometheus to reach it.

| Metric (`gluelb_...`) | Worth an alert when |
|---|---|
| `agent_tunnel_up` | 0 for minutes: this node cannot reach that edge |
| `agent_network_ok` | 0: something keeps removing this node's network rules |
| `controller_load_balancers{state="pending"}` | above 0 for minutes: add an edge, or check `controller_edges` if that is 0 |
| `edge_certificate_expiry_timestamp_seconds` | under 14 days away |
| `edge_connections_total{result="limit"}` | rising: visitors are turned away |
| `edge_connections_total{result="no_tunnel"}` | rising: a cluster is offline or has no ready pods |
| `edge_dns_lookups_total{result="error"}` | rising fast: the resolver may have a problem (visitors asking for broken domains count too) |
| `agent_connections_total{result="misrouted"}` | above 0: please report it, this should never happen |
| `edge_connections_active`, `edge_bytes_total`, `edge_load_balancers`, `edge_logins_total`, `agent_connections_active`, `agent_network_repairs`, `controller_edges` | for dashboards |

`process_open_fds` and `process_max_fds` show how close an edge is to running out of file handles.

## Limits
- HTTPS on port 443 only. Port 80 redirects. No raw TCP, UDP or IPv6.
- Ingress pods with `hostNetwork` are not supported.
- Tested with flannel (k3s) and Calico in iptables mode. Cilium, Calico's eBPF mode and EKS are untested and may not
  work.
- NetworkPolicies on ingress pods apply to visitors on k3s, so they must allow visitor IPs. On Calico they do not apply.
- Whoever runs an edge could obtain certificates for hostnames pointed at it.
- The agent's namespace needs `pod-security.kubernetes.io/enforce: privileged` if your cluster enforces Pod Security.

## License
[Apache 2.0](LICENSE). Report security problems privately through the repository's **Security** tab.
