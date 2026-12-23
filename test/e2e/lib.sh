# shellcheck shell=bash
cd "$(dirname "${BASH_SOURCE[0]}")"; set +m
ka(){ kubectl --kubeconfig run/a.kubeconfig "$@"; }; kb(){ kubectl --kubeconfig run/b.kubeconfig "$@"; }
cx(){ docker exec -i gluelb-client-${C:-50} "$@"; }
get(){ cx curl -sk -m 5 "https://$1/" | tr -d "\r" | awk '/^Name/{n=$2} /^X-Forwarded-For/{x=$2} END{print n, x}'; }
nsup(){ { echo "server 10.80.0.250"; echo "zone $1"; shift; printf 'update %s\n' "$@"; echo send; } | docker exec -i gluelb-dns nsupdate; }
addr(){ kubectl --kubeconfig run/$1.kubeconfig get svc -A -o jsonpath='{range .items[?(@.spec.type=="LoadBalancer")]}{.metadata.namespace}/{.metadata.name} {.status.loadBalancer.ingress[0].hostname}{"\n"}{end}'; }
edge_of(){ addr $1 | awk -v s="$2" '$1==s{split($2,p,"."); print p[3]}'; }
FAILS=0; ok(){ echo "PASS  $1"; }; bad(){ echo "FAIL  $1"; FAILS=$((FAILS+1)); }
is(){ if [ "$2" = "$3" ]; then ok "$1"; else bad "$1: got '$2', want '$3'"; fi; }
until_is(){ local n=$1 want=$2 t=$3 got; shift 3; local s=$SECONDS; while [ $((SECONDS-s)) -lt $t ]; do got=$("$@" 2>/dev/null); [ "$got" = "$want" ] && { ok "$n ($((SECONDS-s))s)"; return; }; sleep 0.5; done; bad "$n: got '$got', want '$want' after ${t}s"; }
# Agents drop connections meant for another cluster. Fails if the logs cannot be read, or a restart lost some of them.
no_misroutes(){ local c k; for c in a b; do k="kubectl --kubeconfig run/$c.kubeconfig -n gluelb"
  is "agent crashes in $c" "$($k get pods -l app.kubernetes.io/name=gluelb-agent -o jsonpath='{range .items[*]}{.status.containerStatuses[0].restartCount}{end}')" 000
  $k logs ds/gluelb-agent --all-pods --tail=-1 > run/agents-$c 2>&1 || { bad "read agent logs of $c"; continue; }
  is "agent logs read from all nodes of $c" "$(grep -c 'agent started' run/agents-$c)" 3
  is "misrouted connections in $c" "$(grep -c MISROUTED run/agents-$c)" 0; done; }
at_least(){ if [ "${2:-0}" -ge "$3" ]; then ok "$1 ($2)"; else bad "$1: got '$2', want at least $3"; fi; }
at_most(){ if [ "${2:-999999}" -le "$3" ]; then ok "$1 ($2)"; else bad "$1: got '$2', want at most $3"; fi; }
# probe <host> <cluster> <seconds> <file>: one line per request: "<time> ok|FAIL|WRONG"
probe(){ cx bash -c "end=\$((SECONDS+$3)); while [ \$SECONDS -lt \$end ]; do t=\$(date +%s.%N); n=\$(curl -sk -m 2 https://$1/ | awk '/^Name/{print \$2}'); case \$n in cluster-$2) r=ok;; '') r=FAIL;; *) r=WRONG;; esac; echo \"\$t \$r\"; sleep 0.1; done" > "$4"; }
# judge <what> <file> <min ok> <max failed>
judge(){ at_least "requests $1" "$(grep -c ok "$2")" "$3"; at_most "failed requests $1" "$(grep -c FAIL "$2")" "$4"; is "answers from the wrong cluster $1" "$(grep -c WRONG "$2")" 0; }
