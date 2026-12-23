#!/bin/bash
# Destroy captain a and rebuild it from nothing. Every hostname must come back with no manual step. Takes about 2 minutes.
. "$(dirname "$0")/lib.sh"
echo "TASK: destroy and rebuild captain a, watching its hostnames"
H="app.captain-a.example.com grafana.captain-a.example.com legacy.captain-a.example.com shop.tenant.example.net"
addr a > run/before; echo "old id: $(awk '{split($2,p,"."); print p[2]; exit}' run/before)"
k3d cluster delete gluelb-a >/dev/null 2>&1; echo "destroyed; records left behind: $(cx dig +short app.captain-a.example.com | head -1)"
echo "while it is gone: $(cx curl -s -m 5 http://app.captain-a.example.com/)"
T=$SECONDS
for h in $H; do (while [ $((SECONDS-T)) -lt 240 ]; do [[ $(get $h) == cluster-a* ]] && { echo "$h back after $((SECONDS-T))s"; break; }; sleep 1; done > run/back-$h) & done
./cluster.sh a > run/a.log 2>&1 || bad "cluster script failed"; ready=$((SECONDS-T)); wait
echo "cluster fully deployed after ${ready}s"; cat $(for h in $H; do echo run/back-$h; done)
addr a > run/after; echo "new id: $(awk '{split($2,p,"."); print p[2]; exit}' run/after)"
is "it really has a new key" "$([ "$(awk '{split($2,p,"."); print p[2]; exit}' run/before)" != "$(awk '{split($2,p,"."); print p[2]; exit}' run/after)" ] && echo yes)" yes
for h in $H; do is "$h" "$(get $h)" "cluster-a 203.0.113.50"; done
echo "failures: $FAILS"
