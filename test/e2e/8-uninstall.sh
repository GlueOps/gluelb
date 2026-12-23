#!/bin/bash
# Uninstalling removes the network rules from every node and keeps the key and the published addresses.
. "$(dirname "$0")/lib.sh"
rules(){ for x in server-0 agent-0 agent-1; do docker run --rm --privileged --network container:k3d-gluelb-a-$x --entrypoint sh gluelb:test -c 'ip rule | grep -c 0x10; nft list tables | grep -c gluelb; ip route show table 30100 2>/dev/null | grep -c local'; done | sort | uniq -c | xargs; }
is "rules on all 3 nodes while installed" "$(rules)" "6 1 3 2"; k=$(ka -n gluelb get secret gluelb-key -o jsonpath='{.metadata.uid}'); before=$(addr a)
at_least "key exists" "${#k}" 1
helm --kubeconfig run/a.kubeconfig uninstall gluelb -n gluelb --wait --timeout 60s >/dev/null
is "no rules left on any node" "$(rules)" "9 0"
is "key kept" "$(ka -n gluelb get secret gluelb-key -o jsonpath='{.metadata.uid}')" "$k"
is "addresses kept" "$(addr a)" "$before"
KUBECONFIG=run/a.kubeconfig helm upgrade --install gluelb ../../chart -n gluelb -f run/edge-a.yaml >/dev/null
until_is "reinstalling brings the same site back" "cluster-a 203.0.113.50" 60 get app.captain-a.example.com
echo "failures: $FAILS"
