#!/bin/bash
# Upgrades under traffic, a broken upgrade, network rules removed by something else, and NetworkPolicies.
. "$(dirname "$0")/lib.sh"; H=app.captain-a.example.com
until_is "ready to start" "cluster-a 203.0.113.50" 30 get $H; sleep 10 # the previous scenario restarts every edge
roll(){ ka -n gluelb rollout restart ds/gluelb-agent >/dev/null; ka -n gluelb rollout status ds/gluelb-agent --timeout=50s >/dev/null && ok "$1" || bad "$1: did not finish"; }
probe $H a 45 run/roll & sleep 1; roll "agents upgraded"; wait; judge "during an upgrade" run/roll 200 3
# With another load balancer's edge down, an upgrade must still go one node at a time. It waits for nodes that serve only
# through that edge (see docs/run-an-edge.md), so stop one that no node depends on alone; with 2 pods each on 3 nodes there is one.
pods=$(ka get pods -A -l app.kubernetes.io/name=traefik -o jsonpath='{range .items[*]}{.spec.nodeName} {.metadata.namespace}{"\n"}{end}')
alone=$(awk '{n[$1]++; ns[$1]=$2} END{for(i in n) if(n[i]==1) print ns[i]}' <<<"$pods")
for ns in glueops-core-platform-traefik glueops-core-public-ingress-nginx; do grep -qx $ns <<<"$alone" || break; done
[ $ns = glueops-core-platform-traefik ] && down=grafana || down=legacy; e=$(addr a | awk -v n="$ns/" 'index($1,n)==1{split($2,p,"."); print p[3]}')
docker kill gluelb-$e >/dev/null; sleep 8
is "running agents stay ready while $e is down" "$(ka -n gluelb get ds gluelb-agent -o jsonpath='{.status.numberReady}')" 3
probe $H a 45 run/roll2 & sleep 1; roll "agents upgraded while $e is down"; wait; judge "during an upgrade with $e down" run/roll2 200 3
docker start gluelb-$e >/dev/null; until_is "the site on $e is back" "cluster-a 203.0.113.50" 30 get $down.captain-a.example.com
# An upgrade that cannot reach the edges must stop at the first node.
ka -n gluelb create configmap wrong-ca --from-file=ca.crt=<(openssl req -x509 -newkey rsa:2048 -nodes -keyout /dev/null -days 7 -subj /CN=wrong 2>/dev/null) >/dev/null
gen=$(ka -n gluelb get ds gluelb-agent -o jsonpath='{.metadata.generation}')
ka -n gluelb patch ds gluelb-agent --type=json -p '[{"op":"replace","path":"/spec/template/spec/volumes/1/configMap/name","value":"wrong-ca"}]' >/dev/null; sleep 30
ds(){ ka -n gluelb get ds gluelb-agent -o jsonpath="{.status.$1}"; }
at_most "nodes given a broken upgrade" "$(ds updatedNumberScheduled)" 1; at_least "nodes still ready" "$(ds numberReady)" 2
is "the site still works" "$(get $H)" "cluster-a 203.0.113.50"
ka -n gluelb rollout undo ds/gluelb-agent >/dev/null; ka -n gluelb rollout status ds/gluelb-agent --timeout=60s >/dev/null && ok "rolled back" || bad "rollback did not finish"
# What a systemd-networkd restart and a firewall reload do, on every node at once.
broken=no; for try in 1 2 3; do # agents repair at any moment, so remove the rules everywhere at once and look right away
  for x in server-0 agent-0 agent-1; do docker run --rm --privileged --network container:k3d-gluelb-a-$x --entrypoint sh gluelb:test -c 'ip rule del pref 900; ip rule del pref 901; nft delete table ip gluelb' 2>/dev/null & done; wait
  [ "$(cx curl -sk -m 1 -o /dev/null -w '%{http_code}' https://$H/)" = 000 ] && { broken=yes; break; }; sleep 3; done
is "without its rules the site fails" $broken yes
until_is "the agents restore them" "cluster-a 203.0.113.50" 25 get $H
# README: policies on ingress pods apply to visitors on k3s, not on Calico.
np(){ kubectl --kubeconfig run/$1.kubeconfig -n glueops-core-public-traefik "${@:2}"; }
pod=$(np b get pod -o jsonpath='{.items[0].status.podIP}'); from=$(kb -n glueops-core-platform-traefik get pod -o name | head -1)
reach(){ kb -n glueops-core-platform-traefik exec $from -- nc -w 2 $pod 8000 </dev/null >/dev/null 2>&1 && echo yes || echo no; }
is "pod to pod works on Calico" "$(reach)" yes
for c in a b; do printf 'apiVersion: networking.k8s.io/v1\nkind: NetworkPolicy\nmetadata: {name: deny}\nspec: {podSelector: {}, policyTypes: [Ingress]}\n' | np $c apply -f - >/dev/null; done
until_is "Calico enforces the policy between pods" no 15 reach
until_is "k3s applies NetworkPolicies to visitors" 000 20 cx curl -sk -m 2 -o /dev/null -w '%{http_code}' https://$H/
is "Calico does not" "$(get app.captain-b.example.com)" "cluster-b 203.0.113.50"
for c in a b; do np $c delete netpol deny >/dev/null; done; until_is "back to normal" "cluster-a 203.0.113.50" 20 get $H
echo "failures: $FAILS"
