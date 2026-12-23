#!/bin/bash
# Thousands of connections held open and used through one edge, and the metrics that describe them.
# CONNS=10000 SECS=60 ./9-load.sh for a bigger run.
. "$(dirname "$0")/lib.sh"; CONNS=${CONNS:-2000}; SECS=${SECS:-15}
until_is "ready to start" "cluster-a 203.0.113.50" 60 get app.captain-a.example.com
e=$(edge_of a glueops-core-public-traefik/glueops-core-public-traefik)
m(){ docker exec gluelb-client-50 curl -s "http://203.0.113.1${e#e}:9100/metrics" | awk -v k="$1" '$1==k{printf "%.0f\n",$2}'; }
am(){ for x in server-0 agent-0 agent-1; do docker run --rm --network container:k3d-gluelb-a-$x --entrypoint wget gluelb:test -qO- "http://$(docker inspect k3d-gluelb-a-$x -f '{{(index .NetworkSettings.Networks "gluelb-nodes").IPAddress}}'):27072/metrics"; done | grep "$1"; }
mem(){ docker stats --no-stream --format '{{.MemUsage}}' gluelb-$e | cut -d/ -f1 | xargs; }
served=$(m 'gluelb_edge_connections_total{result="served"}'); before=$(mem)
: > run/load.txt; (cd ../.. && CGO_ENABLED=0 ./go.sh build -o test/e2e/run/load ./test/load)
docker run --rm --ulimit nofile=100000 --network gluelb-pub --ip 203.0.113.60 -v "$PWD/run/load":/load:ro --entrypoint /load gluelb:test "203.0.113.1${e#e}:443" app.captain-a.example.com "$CONNS" "$SECS" > run/load.txt 2>&1 &
for i in $(seq 90); do grep -q holding run/load.txt && break; sleep 1; done; sleep 3
active=$(m gluelb_edge_connections_active); fds=$(m process_open_fds); during=$(mem); agents=$(am '^gluelb_agent_connections_active' | awk '{s+=$2} END{print s}'); wait
cat run/load.txt; echo "      edge: active=$active file handles=$fds memory $before -> $during; agents: active=$agents"
v(){ grep -o "$1=[0-9]*" run/load.txt | cut -d= -f2; }
is "connections opened" "$(v opened)" "$CONNS"; is "connections dropped" "$(v dropped)" 0
at_least "the edge's metrics saw them open" "$active" $((CONNS*9/10)); at_least "so did the agents'" "$agents" $((CONNS*9/10))
at_least "served connections counted" "$(( $(m 'gluelb_edge_connections_total{result="served"}') - served ))" "$CONNS"
sleep 3; at_most "connections left open afterwards" "$(m gluelb_edge_connections_active)" 5
at_least "load balancers on this edge" "$(m gluelb_edge_load_balancers)" 1; at_least "certificate expiry" "$(m gluelb_edge_certificate_expiry_timestamp_seconds)" "$(date +%s)"
t=$(am '^gluelb_agent_tunnel_up'); at_least "tunnels reported up" "$(grep -c ' 1$' <<<"$t")" 3; is "tunnels reported down" "$(grep -c ' 0$' <<<"$t")" 0
is "nodes with working network rules" "$(am '^gluelb_agent_network_ok 1' | wc -l)" 3
is "the site still works" "$(get app.captain-a.example.com)" "cluster-a 203.0.113.50"
echo "failures: $FAILS"
