#!/bin/bash
# More load balancers than edges, tenant namespaces, a new edge, an edge that dies and comes back, and retiring an edge.
. "$(dirname "$0")/lib.sh"
svc(){ printf 'apiVersion: v1\nkind: Service\nmetadata: {name: %s, namespace: %s}\nspec: {type: LoadBalancer, loadBalancerClass: gluelb.glueops.dev/edge, selector: {app: whoami}, ports: [{port: %s, targetPort: 80}]}\n---\n' $1 $2 $3; }
ka create ns tenant >/dev/null 2>&1; before=$(addr a | grep glueops)
{ svc fourth default 443; svc sneaky tenant 443; svc wrongport default 5432; } | ka apply -f - >/dev/null; sleep 5
ev(){ ka get events -n $1 --field-selector involvedObject.name=$2 -o jsonpath='{.items[0].reason}'; }
for s in "default fourth Pending" "tenant sneaky NamespaceNotAllowed" "default wrongport UnsupportedPorts"; do set -- $s
  is "$2 has no address" "$(addr a | awk -v s="$1/$2" '$1==s{print NF}')" 1; is "$2: the Event says why" "$(ev $1 $2)" $3; done
is "existing ones did not move" "$(addr a | grep glueops)" "$before"
nsup edge.example.com "add _gluelb._tcp.edge.example.com 5 SRV 0 0 7000 connect.e4.edge.example.com."
until_is "after adding e4 to DNS, the 4th gets it" e4 30 edge_of a default/fourth
is "tenant namespace is still refused" "$(addr a | awk '$1=="tenant/sneaky"{print NF}')" 1
ka delete svc fourth wrongport >/dev/null; ka delete ns tenant --wait=false >/dev/null; sleep 3
S=glueops-core-public-traefik/glueops-core-public-traefik; e=$(edge_of a $S); others=$(addr a | grep glueops | grep -v $S)
docker kill gluelb-$e >/dev/null; sleep 12
is "$e is down: its load balancer stays put" "$(edge_of a $S)" $e
docker start gluelb-$e >/dev/null; until_is "it works again when $e returns" "cluster-a 203.0.113.50" 30 get app.captain-a.example.com
# Retire a healthy edge: the only thing that moves a load balancer. Its new edge connects before DNS changes.
probe app.captain-a.example.com a 40 run/retire & sleep 2
nsup edge.example.com "delete _gluelb._tcp.edge.example.com SRV 0 0 7000 connect.$e.edge.example.com."
until_is "retiring $e moves its load balancer to the free edge" e4 20 edge_of a $S; wait
judge "while retiring an edge" run/retire 200 3
old=$(cx curl -sk -m 5 --resolve app.captain-a.example.com:443:203.0.113.1${e#e} https://app.captain-a.example.com/ | grep -c 'Name: cluster-a')
is "visitors whose DNS still names $e are served there" "$old" 1
is "the other load balancers stayed" "$(addr a | grep glueops | grep -v $S)" "$others"
nsup edge.example.com "add _gluelb._tcp.edge.example.com 5 SRV 0 0 7000 connect.$e.edge.example.com."; sleep 6
is "it does not move back when $e returns to the pool" "$(edge_of a $S)" e4
echo "failures: $FAILS"
