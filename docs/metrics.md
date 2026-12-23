# Metrics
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
