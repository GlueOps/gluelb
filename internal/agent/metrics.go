package agent

import (
	"github.com/prometheus/client_golang/prometheus"

	"github.com/glueops/gluelb/internal/metrics"
)

var (
	mTunnel  = metrics.GaugeVec("agent_tunnel_up", "1 if this node's tunnel to an edge it should serve is running.", "edge")
	mNetwork = metrics.Gauge("agent_network_ok", "0 if this node's network rules cannot be restored, so it serves nobody.")
	mConns   = metrics.Counter("agent_connections_total", "Visitor connections, by result: served, no_pod or misrouted.", "result", "served", "no_pod", "misrouted")
	mActive  = metrics.Gauge("agent_connections_active", "Visitor connections open now.")
	mRepairs = metrics.Gauge("agent_network_repairs", "Times since the start that something had removed this node's network rules.")

	collectors = []prometheus.Collector{mTunnel, mNetwork, mConns, mActive, mRepairs}
)
