# Automatic failover with Route53
GlueLB does not check edges itself. It moves load balancers off an edge when that edge's SRV record disappears, and Route53
health checks can do that for you. In our tests a site was back 2.5 to 3 minutes after its edge was powered off with a DNS
lifetime of 60 seconds, and 4 minutes with the usual 300. It can take longer if DNS updates are slow.

## You need
- The edges' zone in Route53, public. The edges can run anywhere.
- **external-dns** in every cluster that uses these edges. A moved load balancer gets a new address, and records you made by
  hand would keep pointing at the dead edge.
- **A spare edge**: one more than your busiest cluster has load balancers. Without a free edge, a load balancer waits for its
  old one to return. If several edges share a VM, there must be enough left after losing that VM.
- The same `allowDomains` on every edge. Otherwise a load balancer can move to an edge that refuses its cluster.
- **Never more than 8 edges.** Route53 returns at most 8 of these records, and clusters would take the missing ones for dead
  and move healthy load balancers. Stay at 7, so there is room to add a replacement before you retire one.

With OpenTofu, [our module](../modules/route53-edges) does steps 1 and 2.

## 1. A health check per edge
```bash
aws route53 create-health-check --caller-reference gluelb-e1 --query HealthCheck.Id --output text --health-check-config \
  IPAddress=203.0.113.11,Port=443,Type=TCP,RequestInterval=10,FailureThreshold=3
```
Repeat for each edge with its public IP and a new caller reference, and note the IDs. Use port 443, which opens only once the edge can serve; port 80 opens
earlier. Edges older than v0.2.0 log a line for every check. Route53 charges monthly per health check, and more for the
10-second interval.

Firewalls in front of the edges must let the health checkers in. Wait a few minutes, then make sure each check reports `Success`,
or clusters will leave a working edge: `aws route53 get-health-check-status --health-check-id <id>`

## 2. An SRV record per edge
Look at the current record first, because deleting it needs its exact TTL and all its values:
```bash
aws route53 list-resource-record-sets --hosted-zone-id <zone id> --query "ResourceRecordSets[?Type=='SRV']"
```
Then replace it in **one** change. With separate changes, clusters see a list with edges missing and move load balancers.
Save as `change.json`, with one `CREATE` per edge. A new setup has nothing to `DELETE`:
```json
{"Changes": [
  {"Action": "DELETE", "ResourceRecordSet": {
    "Name": "_gluelb._tcp.edge.example.com", "Type": "SRV", "TTL": 300,
    "ResourceRecords": [{"Value": "0 0 7000 connect.e1.edge.example.com."}, {"Value": "0 0 7000 connect.e2.edge.example.com."}]}},
  {"Action": "CREATE", "ResourceRecordSet": {
    "Name": "_gluelb._tcp.edge.example.com", "Type": "SRV", "TTL": 60,
    "SetIdentifier": "e1", "MultiValueAnswer": true, "HealthCheckId": "<e1's health check>",
    "ResourceRecords": [{"Value": "0 0 7000 connect.e1.edge.example.com."}]}},
  {"Action": "CREATE", "ResourceRecordSet": {
    "Name": "_gluelb._tcp.edge.example.com", "Type": "SRV", "TTL": 60,
    "SetIdentifier": "e2", "MultiValueAnswer": true, "HealthCheckId": "<e2's health check>",
    "ResourceRecords": [{"Value": "0 0 7000 connect.e2.edge.example.com."}]}}
]}
```
```bash
aws route53 change-resource-record-sets --hosted-zone-id <zone id> --change-batch file://change.json
```
If you manage DNS with OpenTofu, switch like this and import the records afterwards. To add an edge later, wait until it
logs `edge ready`, then create its health check and the same kind of record.

## 3. A shorter lifetime for site records
Visitors keep an old address until its lifetime ends. Start external-dns with `--min-ttl=60s` (v0.21 or later), which covers every
record without a lifetime of its own. Or annotate the Services and Ingresses with `external-dns.kubernetes.io/ttl: "60"`
(`external-dns.alpha.kubernetes.io/ttl` before v0.22).

## 4. Test it
Power off an edge that is in use, and watch:
```bash
dig +short SRV _gluelb._tcp.edge.example.com   # the edge disappears
kubectl get svc -A -w                          # the load balancer gets an address on another edge
```
Power it on again. It returns to the list and becomes the spare: nothing moves back.

## Good to know
- **Restarts:** an edge that is away for more than about 30 seconds can lose its load balancers. For planned work, retire it
  first, as described in [Run an edge](run-an-edge.md), or do one edge at a time and pull the new image before restarting.
- **If all edges look dead,** Route53 returns all of them, so nothing moves.
- **Not detected:** an edge that accepts connections but does not work. Delete its SRV record by hand.
- **Retiring an edge:** delete its health check last.

**Alerts.** After a successful move all sites work, so nothing tells you that the spare is used up. Turn on
[metrics](metrics.md) and alert on:
- `gluelb_controller_edges` below the number you run, for 10 minutes, or missing: without the controller nothing moves
- `gluelb_controller_load_balancers{state="pending"}` above 0, for 5 minutes
- each health check in CloudWatch (region us-east-1), and each site from outside
