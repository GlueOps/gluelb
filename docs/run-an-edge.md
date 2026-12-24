# Run an edge
An edge is one public IP on a VM, with ports 80, 443 and 7000 open.

## Quick start
For a fresh Ubuntu or Debian VM at any provider. Change the first three settings, then paste this as the VM's user data
(cloud-init), or save it as `edge.sh` on the VM and run `sudo bash edge.sh`. On Google Cloud, do the latter: its startup scripts
run at every boot, and would undo later changes.
```bash
#!/bin/bash
ZONE=edge.example.com  # the edges' DNS zone
NAME=e1                # different for each edge
ALLOW_DOMAINS="onglueops.com, onglueops.rocks"  # with everything below them. These are GlueOps': use your own, or our clusters can use your edge
OTLP_URL=""            # optional: push metrics to this endpoint, e.g. https://otel.example.com/v1/metrics
OTLP_TENANT=""         # optional: sent to it as X-Scope-OrgID
VERSION=v0.5.1  # x-release-please-version

set -euo pipefail
command -v curl >/dev/null || { apt-get update && apt-get install -y curl; }
command -v docker >/dev/null || curl -fsSL https://get.docker.com | sh
mkdir -p /opt/gluelb && cd /opt/gluelb
curl -fsSLo compose.yaml "https://raw.githubusercontent.com/GlueOps/gluelb/$VERSION/deploy/edge/compose.yaml"
cat > edge.yaml <<E
zone: $ZONE
name: $NAME
allowDomains: [$ALLOW_DOMAINS]
E
[ -z "$OTLP_URL" ] || cat >> edge.yaml <<E
otlp:
  url: $OTLP_URL
  headers: {${OTLP_TENANT:+X-Scope-OrgID: '$OTLP_TENANT'}}
E
chmod 600 edge.yaml
docker compose up -d --force-recreate  # so that running this again applies new settings
```
Then open the three ports and create the DNS record in step 1 below. The edge waits for it, then gets its certificate. Follow it
with `sudo docker compose logs -f edge` in `/opt/gluelb`, and once it says `edge ready`, do step 4.

On Route53, [an OpenTofu module](../modules/route53-edges) can manage the DNS records of all your edges, instead of steps
1 and 4.

## Upgrade
On the VM, this installs the latest release:
```bash
sudo -i
cd /opt/gluelb  # or the directory you chose
curl -fsSO https://raw.githubusercontent.com/GlueOps/gluelb/main/deploy/edge/compose.yaml && docker compose up -d
docker compose logs -f edge  # until it says "startup check passed"
```
It replaces only `compose.yaml` and the containers. Your settings in `edge.yaml` and `compose.override.yaml` stay, and so does the
certificate. For a certain version, or to go back to one, put its tag in place of `main`, such as `v0.4.0`.

The restart drops open connections, so upgrade one edge at a time, and edges before clusters. While an edge is down, a cluster upgrade
waits on nodes that serve only through that edge.

## Step by step
1. **Address.** Create this DNS record:
   ```
   *.e1.edge.example.com          A    <ip>
   ```
2. **Files.** On the VM, with Docker and Compose installed:
   ```bash
   mkdir gluelb && cd gluelb
   curl -fO https://raw.githubusercontent.com/GlueOps/gluelb/main/deploy/edge/compose.yaml
   curl -fO https://raw.githubusercontent.com/GlueOps/gluelb/main/deploy/edge/edge.yaml
   ```
   Set `zone`, `name` and `allowDomains` in `edge.yaml`. Hostnames outside `allowDomains` also work if they CNAME through a
   name inside it, or have a [routing record](../README.md#use-it-in-a-cluster) that does, so tenants can use their own domains.
3. **Start it:** `docker compose up -d`, then `docker compose logs -f edge`. The edge checks its
   own setup and says what is wrong. Wait for `edge ready`; a warning that clusters will not pick this edge is expected. It
   cannot see your provider's firewall, so check from another machine that ports 80, 443 and 7000 are open:
   `nc -zv <ip> 7000`.
4. **Add it to the pool.** Agents find the edges through these records, so clusters start using it without any change:
   ```
   _gluelb._tcp.edge.example.com  SRV  0 0 7000 connect.e1.edge.example.com.
   ```
   You are done when the log says `startup check passed`.

To change a setting, edit `edge.yaml` and run `docker compose restart edge`.

**Other settings** in `edge.yaml`, with their defaults:
```yaml
listen: 0.0.0.0           # only needed with several edges on one VM, see below
resolver: 127.0.0.1:5335  # the one in compose.yaml
metrics: ""               # e.g. 10.0.0.5:9180, a private address your Prometheus can reach
otlp: {url: "", headers: {}}  # or push the metrics, see metrics.md
dns: {minTTL: 30s}
limits: {conns: 20000, connsPerSource: 500, connsPerCluster: 5000, lbsPerCluster: 16, idle: 15m}
```

**More edges.** A cluster needs one per load balancer. Repeat the steps with a new `name` and its own two records; the SRV records
all have the same name. On another VM, that is all. With a spare edge, [failover can be automatic](failover.md).
Every request goes from the visitor through the edge to the cluster, so an edge far from both adds that detour to each round trip.
Edges are picked at random, not by distance.

On one VM with several IPs, run an edge for each. `edge2.yaml` is a second `edge.yaml` with its own `name`. Both files need
`listen`, or the first edge takes every IP:
```yaml
listen: 203.0.113.12  # must be listed by `ip -4 addr`
```
If your provider translates addresses, as AWS does, that is the private IP, and DNS has the public one. Add the second edge in
`compose.override.yaml`, which upgrades leave alone:
```yaml
services:
  edge2:
    extends: {file: compose.yaml, service: edge}
    volumes:
      - ./edge2.yaml:/etc/gluelb/edge.yaml:ro
      - data2:/var/lib/gluelb
volumes:
  data2:
```
Then restart the first edge, so that it lets go of the other IPs, and start the second:
`docker compose restart edge && docker compose up -d`. They share the VM's memory, and all go down with it.

**Resolver.** Compose also runs [Unbound](https://nlnetlabs.nl/projects/unbound/), from the same image. Security depends on it: it
throws away forged records, which would otherwise let strangers past `allowDomains`. If you use another, it must be a recursive
resolver, never an authoritative server, and should forget "not found" within seconds
([our settings](../deploy/edge/unbound.conf)).

**Certificate.** Agents check that they reached the right edge, so it needs a certificate for `connect.e1.edge.example.com`. It
gets and renews one from Let's Encrypt by itself, over port 80, and by running it you accept their
[terms](https://letsencrypt.org/repository/). Keep the `gluelb_data` volume: without it every start requests a new certificate, and
Let's Encrypt allows 5 a week. Each renewal, about every 2 months, restarts the edge and drops open connections.

To use your own, put the full chain and the key in a directory next to `compose.yaml`, set `tlsCert: /certs/tls.crt` and
`tlsKey: /certs/tls.key`, and mount it in `compose.override.yaml`:
```yaml
services:
  edge:
    volumes: [./certs:/certs:ro]
```
Use no symlinks out of that directory. The edge restarts when the files change.

**Permissions.** The container cannot read files that only another user can. If a key or `edge.yaml` is private, make root its
owner: `sudo chown root: <file>`.

**To retire an edge:**
1. Add a replacement first. A load balancer moves only if there is an edge its cluster does not use yet.
2. Remove the edge's SRV record. Load balancers connect to their new edge, then external-dns updates the records.
3. Check that no Service address in any cluster, and no record you made by hand, still names the edge.
4. Wait 10 minutes for old DNS answers to expire, then delete the VM. Don't upgrade the agents or put the edge back in the pool
   in this time.

## Limits
`limits` in `edge.yaml` is about visitors on port 443. Ports 80 and 7000 have fixed limits: 100 connections per address and
10,000 in all. On port 7000 these are only for addresses without a connected cluster, so connected clusters keep working when
strangers use them up.
- A large attack, from about 100 addresses or more, can still keep new clusters from connecting, or fill the VM's network. Leave
  that to your provider's DDoS protection. If you know your clusters' addresses, open port 7000 to those only.
- With `allowDomains: ["*"]` anyone can connect a cluster, so the limits on port 7000 stop only careless strangers.
- A cluster whose nodes use several public addresses may log in from one and serve visitors from another. On an
  address without a login, visitors can be refused when more than 100 arrive within a minute.

## Size
Plan for 4 file handles and about 200 KB of memory per open visitor connection, so 4 GB for the default limit of
20,000, plus 20,000 file handles for the other two ports. One edge cannot go much beyond 28,000 visitors, because each uses a
local port. In a local test one edge held 19,500 connections and passed about 11 Gbit/s on 4 cores of a server CPU.
