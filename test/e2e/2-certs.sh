#!/bin/bash
# A tenant domain gets a certificate over HTTP-01, through the port 80 redirect, before any certificate exists.
. "$(dirname "$0")/lib.sh"
ka apply -f - >/dev/null <<Z
apiVersion: cert-manager.io/v1
kind: ClusterIssuer
metadata: {name: pebble}
spec:
  acme:
    server: https://10.80.0.40:14000/dir
    skipTLSVerify: true
    privateKeySecretRef: {name: pebble-account}
    solvers: [{http01: {ingress: {ingressClassName: public-traefik}}}]
---
apiVersion: cert-manager.io/v1
kind: Certificate
metadata: {name: shop, namespace: default}
spec: {secretName: shop-tls, dnsNames: [shop.tenant.example.net], issuerRef: {name: pebble, kind: ClusterIssuer}}
Z
until_is "certificate issued" True 60 ka get certificate shop -o jsonpath='{.status.conditions[?(@.type=="Ready")].status}'
[ $FAILS = 0 ] || ka get challenges -o jsonpath='{.items[*].status}{"\n"}'
ka patch ingress shop --type=merge -p '{"spec":{"tls":[{"hosts":["shop.tenant.example.net"],"secretName":"shop-tls"}]}}' >/dev/null
until_is "visitors get that certificate" 1 15 bash -c "docker exec gluelb-client-50 sh -c 'echo | openssl s_client -connect shop.tenant.example.net:443 -servername shop.tenant.example.net 2>/dev/null | openssl x509 -noout -issuer' | grep -c Pebble"
echo "failures: $FAILS"
