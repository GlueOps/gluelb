package edge

import (
	"github.com/prometheus/client_golang/prometheus"

	"github.com/glueops/gluelb/internal/metrics"
)

var (
	mConns   = metrics.Counter("edge_connections_total", "Visitor connections, by result: served, no_server_name, dns, no_tunnel or limit.", "result", "served", "no_server_name", "dns", "no_tunnel", "limit")
	mRefused = metrics.Counter("edge_refused_connections_total", "Connections over the limit of port 80 or 7000. On 7000 by whether a cluster is logged in from that address.", "at", "80", "7000_stranger", "7000_cluster")
	mActive  = metrics.Gauge("edge_connections_active", "Visitor connections open now.")
	mBytes   = metrics.Counter("edge_bytes_total", "Bytes passed on, by direction: in is from visitors, out is to them.", "direction", "in", "out")
	mLogins  = metrics.Counter("edge_logins_total", "Cluster logins, by result: accepted or refused.", "result", "accepted", "refused")
	mLBs     = metrics.Gauge("edge_load_balancers", "Load balancers with at least one connected node.")
	mDNS     = metrics.Counter("edge_dns_lookups_total", "DNS lookups that missed the cache, by result: ok or error.", "result", "ok", "error")
	mCert    = metrics.Gauge("edge_certificate_expiry_timestamp_seconds", "When the tunnel certificate in use expires. Agents cannot connect after that.")

	collectors = []prometheus.Collector{mConns, mRefused, mActive, mBytes, mLogins, mLBs, mDNS, mCert}
)
