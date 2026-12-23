package controller

import (
	"fmt"
	"math/rand/v2"
	"slices"
)

// lbState is one load balancer: where it is now, or "" if it has no edge yet.
type lbState struct{ Name, Edge string }

// assign picks an edge for each load balancer. Two in the same cluster never share one, because browsers reuse
// connections between sites on the same IP and would reach the wrong ingress. Choices are random, then kept for as
// long as the edge is in the pool: changing one changes DNS, so only the operator does it, by removing an edge.
func assign(lbs []lbState, pool []string) (edges, pending map[string]string) {
	edges, pending = map[string]string{}, map[string]string{}
	free := slices.Clone(pool)
	take := func(e string) bool {
		i := slices.Index(free, e)
		if i >= 0 {
			free = slices.Delete(free, i, i+1)
		}
		return i >= 0
	}
	var need []lbState
	for _, lb := range lbs {
		if take(lb.Edge) {
			edges[lb.Name] = lb.Edge
		} else {
			need = append(need, lb)
		}
	}
	for _, lb := range need {
		if len(free) == 0 {
			pending[lb.Name] = fmt.Sprintf("this cluster already uses every edge (%d in the pool); add an edge", len(pool))
			if lb.Edge != "" {
				edges[lb.Name] = lb.Edge // never take away a published address
			}
			continue
		}
		e := free[rand.IntN(len(free))]
		take(e)
		edges[lb.Name] = e
	}
	return edges, pending
}
