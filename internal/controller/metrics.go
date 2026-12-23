package controller

import (
	"github.com/prometheus/client_golang/prometheus"

	"github.com/glueops/gluelb/internal/metrics"
)

var (
	mLBs   = metrics.GaugeVec("controller_load_balancers", "Load balancers, by state: assigned or pending (no edge left).", "state")
	mEdges = metrics.Gauge("controller_edges", "Edges found in DNS.")

	collectors = []prometheus.Collector{mLBs, mEdges}
)
