# Run an edge
One VM per edge, with ports 80, 443 and 7000 open.

1. **DNS.** Two records. Agents find the edges through the SRV records, so adding an edge needs no change in any cluster:
   ```
   *.e1.edge.example.com          A    <ip>
   _gluelb._tcp.edge.example.com SRV  0 0 7000 connect.e1.edge.example.com.
   ```
2. **Files.** On the VM, with Docker and Compose installed:
   ```bash
   mkdir gluelb && cd gluelb
   curl -fO https://raw.githubusercontent.com/GlueOps/gluelb/main/deploy/edge/compose.yaml
   curl -fO https://raw.githubusercontent.com/GlueOps/gluelb/main/deploy/edge/edge.yaml
   ```
   Set `zone`, `name` and `allowDomains` in `edge.yaml`. Hostnames outside `allowDomains` also work if they CNAME through a
   name inside it, so tenants can use their own domains.
3. **Start it:** `docker compose up -d`, then `docker compose logs -f edge`. The edge checks its
   own setup and says what is wrong; you are done when you see `edge ready` and `startup check passed`. It
   cannot see your provider's firewall, so check from another machine that ports 80, 443 and 7000 are open:
   `nc -zv <ip> 7000`.

To change a setting, edit `edge.yaml` and run `docker compose restart edge`. To upgrade, download `compose.yaml` again and run
`docker compose up -d`.

**Other settings** in `edge.yaml`, with their defaults:
```yaml
resolver: 127.0.0.1:5335  # the one in compose.yaml
metrics: ""               # e.g. 10.0.0.5:9180, a private address your Prometheus can reach
dns: {minTTL: 30s}
limits: {conns: 20000, connsPerSource: 500, connsPerCluster: 5000, lbsPerCluster: 16, idle: 15m}
```

**Resolver.** Compose also runs [Unbound](https://nlnetlabs.nl/projects/unbound/), from the same image. Security depends on it: it
throws away forged records, which would otherwise let strangers past `allowDomains`. If you use another, it must be a recursive
resolver, never an authoritative server, and should forget "not found" within seconds
([our settings](../deploy/edge/unbound.conf)).

**Certificate.** Agents check that they reached the right edge, so it needs a certificate for `connect.e1.edge.example.com`. It
gets and renews one from Let's Encrypt by itself, over port 80, and by running it you accept their
[terms](https://letsencrypt.org/repository/). Keep the `gluelb_data` volume: without it every start requests a new certificate, and
Let's Encrypt allows 5 a week. Each renewal, about every 2 months, restarts the edge and drops open connections.

To use your own, put the full chain and the key in a directory next to `compose.yaml`, set `tlsCert: /certs/tls.crt` and
`tlsKey: /certs/tls.key`, and mount it in a `compose.override.yaml`, which upgrades leave alone:
```yaml
services:
  edge:
    volumes: [./certs:/certs:ro]
```
Use no symlinks out of that directory. The edge restarts when the files change.

**Permissions.** The container cannot read files that only another user can. If a key or `edge.yaml` is private, make root its
owner: `sudo chown root: <file>`.

Upgrade edges before clusters. While an edge is down, a cluster upgrade waits on nodes that serve only through that edge.

**To retire an edge:**
1. Add a replacement first. A load balancer moves only if there is an edge its cluster does not use yet.
2. Remove the edge's SRV record. Load balancers connect to their new edge, then external-dns updates the records.
3. Check that no Service address in any cluster, and no record you made by hand, still names the edge.
4. Wait 10 minutes for old DNS answers to expire, then delete the VM. Don't upgrade the agents or put the edge back in the pool
   in this time.

## Size
Plan for 4 file handles and about 200 KB of memory per open visitor connection, so 4 GB for the default limit of
20,000. One edge cannot go much beyond 28,000, because each visitor uses a local port. In a local test one edge held 19,500
connections and passed about 11 Gbit/s on 4 cores of a server CPU.
