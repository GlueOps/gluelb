package controller

import (
	"context"
	"net"
	"slices"
	"strings"

	"github.com/glueops/gluelb/internal/names"
)

// discover lists the edge pool from _gluelb._tcp.<zone> SRV records, so adding an edge needs no change in any cluster.
func discover(ctx context.Context, zone string) ([]string, error) {
	_, srvs, err := net.DefaultResolver.LookupSRV(ctx, "gluelb", "tcp", zone+".")
	if err != nil {
		return nil, err
	}
	var out []string
	for _, s := range srvs {
		e, ok := strings.CutPrefix(names.Normalize(s.Target), "connect.")
		if !ok {
			continue
		}
		if e, ok = strings.CutSuffix(e, "."+zone); ok && e != "" && !strings.Contains(e, ".") {
			out = append(out, e)
		}
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}
