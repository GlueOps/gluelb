# Metrics
Prometheus metrics are off by default. On an edge, set `metrics`; in a cluster, set `metrics.enabled=true`, and
`metrics.podMonitor.enabled=true` with the Prometheus Operator. They have no authentication. Agents use the node's network, so
theirs are on every node's IP at port 27072: allow only your Prometheus to reach it.

**Edges can also push them,** so that you need no open metrics port on their VMs. In `edge.yaml`:
```yaml
otlp:
  url: https://otel.example.com/v1/metrics   # OTLP over HTTP, the full URL
  headers: {X-Scope-OrgID: my-tenant}        # optional, whatever your endpoint asks for
```
An edge pushes once a minute, with `job="gluelb-edge"` and its full name as `instance`, such as `e1.edge.example.com`. If a
push fails, the edge logs a warning with the URL, drops it and tries again a minute later, so an outage leaves a gap in the graphs.
If the headers are secret, make the file private: `sudo chown root: edge.yaml && sudo chmod 600 edge.yaml`.

An edge that is down pushes nothing, so alert when its metrics stop:
`absent_over_time(gluelb_edge_load_balancers{instance="e1.edge.example.com"}[5m])`. Don't put the endpoint behind the same edges.

| Metric (`gluelb_...`) | Worth an alert when |
|---|---|
| `agent_tunnel_up` | 0 for 15 minutes: this node cannot reach that edge. It is 0 for 10 minutes after a load balancer leaves a dead edge |
| `agent_network_ok` | 0: something keeps removing this node's network rules |
| `controller_load_balancers{state="pending"}` | above 0 for minutes: add an edge, or check `controller_edges` if that is 0 |
| `edge_certificate_expiry_timestamp_seconds` | under 14 days away |
| `edge_connections_total{result="limit"}` | rising: visitors are turned away |
| `edge_refused_connections_total{at="7000_cluster"}` | above 0: a cluster's address has more connections than this edge allows, so visitors are turned away |
| `edge_refused_connections_total{at="7000_stranger"}` | rising: strangers, or a cluster that uses several public addresses, are over the limit. Such a cluster loses visitors even while `agent_tunnel_up` is 1; the edge's log names the address |
| `edge_connections_total{result="no_tunnel"}` | rising: a cluster is offline or has no ready pods |
| `edge_dns_lookups_total{result="error"}` | rising fast: the resolver may have a problem (visitors asking for broken domains count too) |
| `agent_connections_total{result="misrouted"}` | above 0: please report it, this should never happen |
| `edge_connections_active`, `edge_bytes_total`, `edge_load_balancers`, `edge_logins_total`, `agent_connections_active`, `agent_network_repairs`, `controller_edges`, `edge_refused_connections_total{at="80"}` | for dashboards |

`process_open_fds` and `process_max_fds` show how close an edge is to running out of file handles.
