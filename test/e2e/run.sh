#!/bin/bash
# Full end-to-end run from nothing, about 10 minutes. Needs Docker, k3d, kubectl and helm. ./down.sh cleans up.
# Names are fixed (gluelb-*), so run only one at a time per Docker host.
cd "$(dirname "$0")"; ./down.sh; mkdir -p run
docker build -q -t gluelb:test ../.. >/dev/null || exit 1
./infra.sh || exit 1
./cluster.sh a > run/a.log 2>&1 & a=$!; ./cluster.sh b > run/b.log 2>&1 & b=$!
wait $a; ra=$?; wait $b; rb=$?
[ $ra = 0 ] && [ $rb = 0 ] || { tail -n 8 run/a.log run/b.log; exit 1; }
f=0; for t in 1-routing 2-certs 3-pool 4-restarts 5-strangers 6-nodes 7-rebuild 8-uninstall; do echo "== $t [$(date +%T)]"; ./$t.sh 2>&1 | tee run/out; grep -q '^failures: 0$' run/out || f=1; done
[ $f = 0 ] && echo "ALL PASSED" || echo "SOME FAILED"; exit $f
