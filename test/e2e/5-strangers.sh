#!/bin/bash
# Edges that stop allowing captain b's domain must refuse its connections, not just its hostnames, and take it back later.
. "$(dirname "$0")/lib.sh"
allow(){ for e in 1 2 3 4; do (sed "s/^allowDomains: .*/allowDomains: [$1]/" run/edge$e.yaml > run/etc$e/edge.yaml; docker restart -t 1 gluelb-e$e >/dev/null) & done; wait; }
idb=$(addr b | awk '{split($2,p,"."); print p[2]; exit}')
allow captain-a.example.com
until_is "captain a still works" "cluster-a 203.0.113.50" 30 get app.captain-a.example.com; sleep 12
# Only since each edge restarted: until then it still had the old rules.
L=$(for e in 1 2 3 4; do docker logs --since "$(docker inspect -f '{{.State.StartedAt}}' gluelb-e$e)" gluelb-e$e 2>&1; done)
is "edges running with the new rules" "$(grep -c 'edge ready' <<<"$L")" 4
is "connections accepted from b" "$(grep 'cluster connected' <<<"$L" | grep -c $idb)" 0
is "b was refused" "$([ $(grep -c "rejected.*$idb" <<<"$L") -gt 0 ] && echo yes)" yes
echo "      $(grep "rejected.*$idb" <<<"$L" | tail -1 | grep -o 'reason=.*' | cut -c1-260)"
allow "captain-a.example.com, captain-b.example.com"
until_is "b reconnects by itself once allowed" "cluster-b 203.0.113.50" 60 get app.captain-b.example.com
echo "failures: $FAILS"
