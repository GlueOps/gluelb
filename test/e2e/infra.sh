#!/bin/bash
# Fake internet for the tests: DNS (with per-cluster credentials, like Route53), a pool of edges, Pebble (ACME) and visitors.
# Networks: gluelb-nodes (cluster nodes <-> edges) and gluelb-pub (visitors <-> edges). Everything is named gluelb-*.
# Edges 1 and 2 are given a certificate; 3 and 4 get their own from Pebble.
set -euo pipefail; cd "$(dirname "$0")"; mkdir -p run; cd run
docker network create --subnet 10.80.0.0/24 -o com.docker.network.driver.mtu=1400 gluelb-nodes >/dev/null
docker network create --subnet 203.0.113.0/24 gluelb-pub >/dev/null
for c in a b; do openssl rand -base64 32 > tsig-$c; done
openssl req -x509 -newkey rsa:2048 -nodes -keyout ca.key -out ca.crt -days 7 -subj /CN=edge-ca 2>/dev/null
rm -rf dns; mkdir dns
soa='$TTL 5
@ 900 SOA ns.example.com. admin.example.com. 1 60 60 3600 86400
@ NS ns
ns A 203.0.113.53'
for z in captain-a captain-b; do echo "$soa" > dns/$z; done
{ echo "$soa"; echo 'shop CNAME public-v2.captain-a.example.com.'; echo 'cdn A 203.0.113.61'; } > dns/tenant
for v in nodes pub; do { echo "$soa"; for e in 1 2 3; do echo "_gluelb._tcp SRV 0 0 7000 connect.e$e"; done
  for e in 1 2 3 4; do [ $v = nodes ] && echo "*.e$e A 10.80.0.1$e" || echo "*.e$e A 203.0.113.1$e"; done; } > dns/edge-$v; done
cat > dns/named.conf <<Z
key captain-a { algorithm hmac-sha256; secret "$(cat tsig-a)"; };
key captain-b { algorithm hmac-sha256; secret "$(cat tsig-b)"; };
options { directory "/z"; listen-on { any; }; listen-on-v6 { none; }; allow-query { any; }; recursion yes; allow-recursion { any; }; dnssec-validation no; };
view nodes { match-clients { 10.80.0.0/24; };
  zone "captain-a.example.com" { type primary; file "captain-a"; allow-transfer { key captain-a; }; update-policy { grant captain-a zonesub ANY; }; };
  zone "captain-b.example.com" { type primary; file "captain-b"; allow-transfer { key captain-b; }; update-policy { grant captain-b zonesub ANY; }; };
  zone "tenant.example.net" { type primary; file "tenant"; allow-update { 10.80.0.250; }; };
  zone "edge.example.com" { type primary; file "edge-nodes"; allow-update { 10.80.0.250; }; }; };
view pub { match-clients { any; };
  zone "captain-a.example.com" { in-view nodes; }; zone "captain-b.example.com" { in-view nodes; }; zone "tenant.example.net" { in-view nodes; };
  zone "edge.example.com" { type primary; file "edge-pub"; }; };
Z
printf 'FROM alpine:3.25\nRUN apk add --no-cache bind bind-tools openssl\nCOPY . /z\nCMD ["named","-g","-c","/z/named.conf","-u","root"]\n' > dns/Dockerfile
docker build -q -t gluelb-dns:test dns >/dev/null
docker run -d --name gluelb-dns --network gluelb-pub --ip 203.0.113.53 gluelb-dns:test >/dev/null; docker network connect --ip 10.80.0.250 gluelb-nodes gluelb-dns
# The edges' resolver, as we ship it, plus the fake zones. "Not found" lasts 15 minutes in the zones above, as on Route53.
{ printf 'include: /etc/unbound/gluelb.conf\nserver:\n  interface: 0.0.0.0@5300\n  access-control: 0.0.0.0/0 allow\n  domain-insecure: example.com\n  domain-insecure: example.net\n'
for z in captain-a.example.com captain-b.example.com edge.example.com tenant.example.net; do printf 'stub-zone:\n  name: %s\n  stub-addr: 203.0.113.53\n' $z; done; } > unbound.conf; chmod 644 unbound.conf
docker run -d --name gluelb-unbound --network gluelb-pub --ip 203.0.113.54 --user unbound --read-only --cap-drop ALL -v "$PWD/unbound.conf":/test.conf:ro --entrypoint unbound gluelb:test -d -c /test.conf >/dev/null
cat > pebble.json <<'Z'
{"pebble":{"listenAddress":"0.0.0.0:14000","managementListenAddress":"0.0.0.0:15000","certificate":"test/certs/localhost/cert.pem","privateKey":"test/certs/localhost/key.pem","httpPort":80,"tlsPort":443,"ocspResponderURL":"","externalAccountBindingRequired":false}}
Z
docker create --name gluelb-pebble --network gluelb-pub -e PEBBLE_VA_NOSLEEP=1 ghcr.io/letsencrypt/pebble:2.10.3 -config /pebble.json -dnsserver 203.0.113.53:53 >/dev/null
docker cp -q pebble.json gluelb-pebble:/pebble.json; docker network connect --ip 10.80.0.40 gluelb-nodes gluelb-pebble; docker start gluelb-pebble >/dev/null
docker cp -q gluelb-pebble:/test/certs/pebble.minica.pem pebble-ca.pem; chmod 644 pebble-ca.pem
for i in $(seq 30); do docker run --rm --network gluelb-pub alpine:3.25 wget -qO- --no-check-certificate https://gluelb-pebble:15000/roots/0 > pebble-root.crt && break; sleep 0.5; done
grep -q BEGIN pebble-root.crt; cat pebble-root.crt >> ca.crt.all; cat ca.crt >> ca.crt.all
for e in 1 2 3 4; do
  openssl req -newkey rsa:2048 -nodes -keyout e$e.key -out e$e.csr -subj /CN=e$e 2>/dev/null
  openssl x509 -req -in e$e.csr -CA ca.crt -CAkey ca.key -CAcreateserial -days 7 -out e$e.crt -extfile <(echo "subjectAltName=DNS:connect.e$e.edge.example.com") 2>/dev/null
  cat > edge$e.yaml <<Z
zone: edge.example.com
name: e$e
allowDomains: [captain-a.example.com, "*.captain-b.example.com"]
resolver: 203.0.113.54:5300
$([ $e -le 2 ] && printf 'tlsCert: /etc/gluelb/tls.crt\ntlsKey: /etc/gluelb/tls.key' || echo 'acmeDirectory: https://pebble:14000/dir')
dns: {minTTL: 2s}
metrics: 0.0.0.0:9100
limits: {connsPerSource: 20000, connsPerCluster: 20000}
Z
  mkdir -p etc$e; cp edge$e.yaml etc$e/edge.yaml; cp e$e.crt etc$e/tls.crt; cp e$e.key etc$e/tls.key; cp pebble-ca.pem etc$e/; chmod 644 etc$e/*
  # The flags in deploy/edge/compose.yaml.
  docker create --name gluelb-e$e --network gluelb-pub --ip 203.0.113.1$e --read-only --cap-drop ALL --cap-add NET_BIND_SERVICE --restart unless-stopped \
    -v "$PWD/etc$e":/etc/gluelb:ro -v gluelb-e$e:/var/lib/gluelb --add-host pebble:10.80.0.40 -e SSL_CERT_FILE=/etc/gluelb/pebble-ca.pem gluelb:test edge >/dev/null
  docker network connect --ip 10.80.0.1$e gluelb-nodes gluelb-e$e; docker start gluelb-e$e >/dev/null
done
# A CDN that forwards the visitor's hostname, like CloudFront's AllViewer policy or Cloudflare's proxy.
mkdir -p cdn; openssl req -x509 -newkey rsa:2048 -nodes -keyout cdn/key.pem -out cdn/cert.pem -days 7 -subj /CN=cdn 2>/dev/null; chmod 644 cdn/*
cat > cdn/default.conf <<'Z'
resolver 203.0.113.53 valid=2s;
server {
  listen 443 ssl; ssl_certificate /etc/nginx/conf.d/cert.pem; ssl_certificate_key /etc/nginx/conf.d/key.pem;
  location / { set $origin public-v2.captain-a.example.com; proxy_pass https://$origin; proxy_ssl_server_name on; proxy_ssl_name $host; proxy_set_header Host $host; }
}
Z
docker run -d --name gluelb-cdn --network gluelb-pub --ip 203.0.113.61 -v "$PWD/cdn":/etc/nginx/conf.d:ro nginx:1.30.8-alpine >/dev/null
for i in 50 51; do docker run -d --name gluelb-client-$i --network gluelb-pub --ip 203.0.113.$i --dns 203.0.113.53 nicolaka/netshoot:v0.13 sleep infinity >/dev/null; done
echo ready
