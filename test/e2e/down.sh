#!/bin/bash
# Removes everything the tests created (all named gluelb-*), and nothing else.
cd "$(dirname "$0")"
docker rm -f gluelb-dns gluelb-unbound gluelb-pebble gluelb-client-50 gluelb-client-51 gluelb-e1 gluelb-e2 gluelb-e3 gluelb-e4 >/dev/null 2>&1
k3d cluster delete gluelb-a >/dev/null 2>&1 & k3d cluster delete gluelb-b >/dev/null 2>&1 & wait
docker volume rm gluelb-e1 gluelb-e2 gluelb-e3 gluelb-e4 >/dev/null 2>&1
docker network rm gluelb-nodes gluelb-pub >/dev/null 2>&1; docker rmi gluelb-dns:test gluelb-unbound:test gluelb:test >/dev/null 2>&1; rm -rf run; true
