# Run an edge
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
3. **Config** in `/etc/gluelb/edge.yaml`:
   ```yaml
   zone: edge.example.com
   name: e1
   allowDomains: [captain.example.com]  # and everything below; "*" lets anyone in
   resolver: 127.0.0.1:53
   # Optional, with their defaults:
   # metrics: ""  # e.g. 10.0.0.5:9180, a private address your Prometheus can reach
   dns: {minTTL: 30s}
   limits: {conns: 20000, connsPerSource: 500, connsPerCluster: 5000, lbsPerCluster: 16, idle: 15m}
   ```
   Hostnames outside `allowDomains` also work if they CNAME through a name inside it, so tenants can use their own domains.
4. **Run it.** A restart policy is required: the edge exits when it cannot continue properly. Files must be owned by root.
   ```bash
   docker run -d --name gluelb --network host --restart unless-stopped --read-only --cap-drop ALL \
     --cap-add NET_BIND_SERVICE -v /etc/gluelb:/etc/gluelb:ro -v gluelb:/var/lib/gluelb ghcr.io/glueops/gluelb:VERSION edge
   ```

**Certificate.** Agents check that they reached the right edge, so it needs a certificate for `connect.e1.edge.example.com`. It
gets and renews one from Let's Encrypt by itself, over port 80, and by running it you accept their
[terms](https://letsencrypt.org/repository/). Keep the `gluelb` volume: without it every start requests a new certificate, and
Let's Encrypt allows 5 a week. Each renewal, about every 2 months, restarts the edge and drops open connections.

To use your own, set `tlsCert` and `tlsKey` to files in `/etc/gluelb`: the full chain, and no symlinks out of that directory. The
edge restarts when they change.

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
