#!/bin/bash
. "$(dirname "$0")/lib.sh"
has(){ if grep -qF "$3" <<<"$2"; then ok "$1"; else bad "$1: got '$2'"; fi; }
for c in a b; do is "cluster $c: 3 load balancers on 3 different edges" "$(addr $c | awk 'NF==2{split($2,p,"."); print p[3]}' | sort -u | wc -l)" 3; done
for C in 50 51; do for c in a b; do for h in app grafana legacy; do
  until_is "$h.captain-$c from visitor .$C" "cluster-$c 203.0.113.$C" 20 get $h.captain-$c.example.com > run/r-$C-$c-$h & done; done; done; wait
cat run/r-*; FAILS=$((FAILS+$(cat run/r-* | grep -c ^FAIL))); C=50
is "tenant domain" "$(get shop.tenant.example.net)" "cluster-a 203.0.113.50"
is "b also claims app.captain-a: 60 requests" "$(cx bash -c 'for i in $(seq 60); do curl -sk -m 5 https://app.captain-a.example.com/ | grep ^Name; done | sort | uniq -c' | xargs)" "60 Name: cluster-a"
for c in a b; do is "cluster $c: an internal load balancer without a class stays private" "$(addr $c | awk '$1=="internal/internal"{print NF}')" 1; done
ip=$(cx dig +short app.captain-a.example.com | tail -1)
# A CDN and a bare domain: their DNS does not lead to a load balancer, so the domain's owner adds one routing record for both.
# Cluster b has Ingresses for them too, which must not matter.
name(){ get $1 | cut -d" " -f1; }
is "behind a CDN, without a routing record" "$(cx curl -sk -m 5 -o /dev/null -w '%{http_code}' https://cdn.tenant.example.net/)" 502
nsup tenant.example.net "add tenant.example.net 5 A $ip"
until_is "a bare domain, without one" 000 15 cx curl -sk -m 5 -o /dev/null -w '%{http_code}' https://tenant.example.net/
has "port 80 asks for it" "$(cx curl -s -m 5 http://tenant.example.net/)" "create _gluelb.tenant.example.net CNAME"
nsup tenant.example.net "add _gluelb.tenant.example.net 5 CNAME public-v2.captain-a.example.com."
until_is "behind a CDN, with one" cluster-a 30 name cdn.tenant.example.net
until_is "a bare domain, with one" "cluster-a 203.0.113.50" 30 get tenant.example.net
is "http redirects to https" "$(cx curl -s -m 5 -o /dev/null -w '%{http_code} %{redirect_url}' http://app.captain-a.example.com/x?y=1)" "302 https://app.captain-a.example.com/x?y=1"
has "port 80 explains a missing record" "$(cx curl -s -m 5 --resolve nope.captain-a.example.com:80:$ip http://nope.captain-a.example.com/)" "nope.captain-a.example.com has no DNS record"
has "port 80 explains a wrong edge" "$(cx curl -s -m 5 --resolve grafana.captain-a.example.com:80:$ip http://grafana.captain-a.example.com/)" "but this is"
is "unknown host is refused with a clear TLS error" "$(cx curl -sk -m 5 -v --resolve nope.captain-a.example.com:443:$ip https://nope.captain-a.example.com/ 2>&1 | grep -o 'unrecognized name' | sort -u)" 'unrecognized name'
for c in a b; do cx bash -c "for r in 1 2 3 4; do curl -sk -m 40 -o /dev/null -w '%{http_code} %{size_download}\n' 'https://app.captain-$c.example.com/data?size=100&unit=MB' & done; wait" | sort | uniq -c > run/dl-$c & done; wait
for c in a b; do is "4 parallel 100 MB downloads from $c" "$(xargs < run/dl-$c)" "4 200 104857600"; done
is "50 MB upload" "$(cx bash -c 'head -c 50000000 /dev/zero | curl -sk -m 30 -o /dev/null -w "%{http_code} %{size_upload}" --data-binary @- https://app.captain-b.example.com/')" "200 50000000"
no_misroutes
# Edge 4 is not in the pool yet.
for e in 1 2 3; do is "startup check of e$e" "$(docker logs gluelb-e$e 2>&1 | grep -c 'startup check passed')" 1; done
is "e4 says it is not in the pool" "$(docker logs gluelb-e4 2>&1 | grep -c 'clusters will not pick this edge')" 1
echo "failures: $FAILS"
