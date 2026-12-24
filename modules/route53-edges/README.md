# DNS for the edges, on Route53
An OpenTofu module that creates every DNS record your edges need, and the health checks for
[automatic failover](../../docs/failover.md). It does not create the VMs: see [Run an edge](../../docs/run-an-edge.md).

```hcl
module "gluelb_edges" {
  source = "git::https://github.com/GlueOps/gluelb.git//modules/route53-edges?ref=v0.2.1" # x-release-please-version

  hosted_zone_id = "Z0123456789"      # a public hosted zone for example.com or edge.example.com
  zone           = "edge.example.com" # the same as in edge.yaml and the Helm chart

  edges = {
    hetzner-nbg1 = { ip = "203.0.113.11" }
    aws-fra1     = { ip = "203.0.113.12", active = false }
  }
}
```
The names are the ones in each `edge.yaml`. They are public, and a renamed edge is a new edge.

**To add an edge,** add it with `active = false`, so that it gets its address and certificate. When it logs `edge ready`, remove
`active` to let clusters use it. The very first edges can start active, since no cluster uses them yet.

**To retire one,** add a replacement first, then set `active = false` and follow steps 3 and 4 of "To retire an edge" in
[Run an edge](../../docs/run-an-edge.md). Delete its entry here together with the VM.

**To move an edge to a new VM,** add the new one under a new name and retire the old one. With only a new `ip`, its sites are
down until the new VM is ready.

| Input | |
|---|---|
| `hosted_zone_id` | The public hosted zone to create the records in |
| `zone` | The edges' zone: the hosted zone's name, or a name below it |
| `edges` | `ip` and `active` by edge name. At most 8 can be active |
| `health_checks` | `true` by default, which turns on [failover](../../docs/failover.md). Set it to `false` if a cluster does not use external-dns: its records would keep pointing at the old edge. Route53 charges monthly for each check |

Outputs: `zone`, and `health_check_ids` for alerts.

If you already have an SRV record for the zone, replace it in one step as in [the failover guide](../../docs/failover.md), then
import the records and health checks. Otherwise clusters may see no edges, or only some, and move load balancers.
