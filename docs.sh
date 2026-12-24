#!/bin/bash
# Regenerates the reference tables of the chart (from values.yaml) and the OpenTofu module (from its variables).
cd "$(dirname "$0")" && run() { docker run --rm -u "$(id -u):$(id -g)" -v "$PWD":/w -w /w "$@"; }
run jnorwood/helm-docs:v1.16.1 --chart-search-root chart && run quay.io/terraform-docs/terraform-docs:0.25.1 modules/route53-edges
