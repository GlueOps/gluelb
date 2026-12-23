#!/bin/bash
# Restart every edge, one after another, while both clusters serve traffic. No request may reach the wrong cluster.
. "$(dirname "$0")/lib.sh"
for c in a b; do for h in app grafana legacy; do cx bash -c "end=\$((SECONDS+45)); while [ \$SECONDS -lt \$end ]; do r=\$(curl -sk -m 2 https://$h.captain-$c.example.com/ | awk '/^Name/{print \$2}'); echo \${r:-FAIL}; done" > run/rs-$c-$h & done; done
for r in 1 2; do for e in 1 2 3 4; do docker restart -t 1 gluelb-e$e >/dev/null; sleep 4; done; done; wait
for c in a b; do o=b; [ $c = b ] && o=a; at_least "answers checked for $c" "$(cat run/rs-$c-* | grep -c cluster-)" 500; is "answers for $c from the wrong cluster" "$(cat run/rs-$c-* | grep -c cluster-$o)" 0; echo "      $(cat run/rs-$c-* | sort | uniq -c | xargs)"; for h in app grafana legacy; do until_is "$h.captain-$c works after the restarts" "cluster-$c 203.0.113.50" 25 get $h.captain-$c.example.com; done; done
# Edge 3 gets its own certificate, and must keep it through restarts or it would run into Let's Encrypt's limits.
is "e3 kept the certificate it requested" "$(docker logs gluelb-e3 2>&1 | grep -c 'got a certificate')" 1
at_least "times e3 started" "$(docker logs gluelb-e3 2>&1 | grep -c 'edge ready')" 3
# A renewed certificate: the edge must notice and restart with it.
fp(){ cx sh -c 'echo | openssl s_client -connect 203.0.113.11:7000 2>/dev/null | openssl x509 -noout -serial'; }
old=$(fp); (cd run; openssl x509 -req -in e1.csr -CA ca.crt -CAkey ca.key -CAcreateserial -days 7 -out etc1/tls.crt -extfile <(echo "subjectAltName=DNS:connect.e1.edge.example.com") 2>/dev/null)
until_is "e1 serves its renewed certificate" yes 30 sh -c "n=\$(docker exec gluelb-client-50 sh -c 'echo | openssl s_client -connect 203.0.113.11:7000 2>/dev/null | openssl x509 -noout -serial'); [ -n \"\$n\" ] && [ \"\$n\" != \"$old\" ] && echo yes"
for c in a b; do for h in app grafana legacy; do until_is "$h.captain-$c works after the renewal" "cluster-$c 203.0.113.50" 25 get $h.captain-$c.example.com; done; done
# Edge 3 finds its own certificate almost expired: it must get another and restart with it.
docker cp -q run/ca.crt gluelb-dns:/ca.crt; docker cp -q run/ca.key gluelb-dns:/ca.key
docker exec -i gluelb-dns sh > run/ending.pem <<'Z'
d(){ date -u -d @$(($(date +%s) + $1)) +%Y%m%d%H%M%SZ; }; cd /tmp
openssl req -newkey rsa:2048 -nodes -keyout k -out r -subj /CN=e3 2>/dev/null; echo subjectAltName=DNS:connect.e3.edge.example.com > x
openssl x509 -req -in r -CA /ca.crt -CAkey /ca.key -CAcreateserial -extfile x -not_before "$(d -864000)" -not_after "$(d 86400)" -out c 2>/dev/null; cat k c
Z
is "made a certificate that is almost expired" "$(grep -c BEGIN run/ending.pem)" 2
docker exec -i gluelb-e3 sh -c 'cat > /var/lib/gluelb/ending && mv /var/lib/gluelb/ending /var/lib/gluelb/tls.pem' < run/ending.pem
renewed(){ docker logs gluelb-e3 2>&1 | grep -c 'got a certificate'; }; until_is "e3 renewed its certificate" 2 60 renewed
until_is "e3 serves the renewed one" 1 30 sh -c "docker exec gluelb-client-50 sh -c 'echo | openssl s_client -connect 203.0.113.13:7000 2>/dev/null | openssl x509 -noout -issuer' | grep -c Pebble"
for c in a b; do for h in app grafana legacy; do until_is "$h.captain-$c works after e3's renewal" "cluster-$c 203.0.113.50" 25 get $h.captain-$c.example.com; done; done
no_misroutes
echo "failures: $FAILS"
