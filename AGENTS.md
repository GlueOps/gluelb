# GlueLB

One Go binary with three roles: `edge` (on edge VMs), `controller` (one pod) and `agent` (every node). See README.md and docs/.

Written GlueLB in prose, `gluelb` everywhere else.

## Map
- `internal/identity` cluster ID and signed logins; `internal/names` public hostname format (stable: users' DNS depends on it)
- `internal/wire` header between edge and agent; `internal/edge` DNS routing, embedded frps, ports 80/443
- `internal/agent` embedded frpc, connects to pods with `IP_TRANSPARENT`; `internal/controller` picks edges, writes Service status
- `internal/metrics` serves Prometheus metrics, and pushes them for edges; each role lists its own in `metrics.go`
- `modules/route53-edges/` OpenTofu module for the edges' DNS
- `deploy/edge/` what an edge VM runs; `chart/` Helm chart; `test/e2e/` full test with fake DNS, k3d (flannel and Calico), external-dns, cert-manager and Pebble

## Build and test (Docker only)
- `./go.sh test ./...` and `./go.sh test -race ./...`
- Network rules (otherwise skipped): `./go.sh test -c -o net.test ./internal/agent`, then run `net.test -test.run NetworkRules`
  with `NET_TEST=1` in the gluelb image with `--cap-add NET_ADMIN`
- `modules/route53-edges`: `tofu init -backend=false`, `tofu validate` and `tofu test` in the image CI uses; needs no AWS account
- `./docs.sh` after changing `chart/values.yaml` or the module's variables: it regenerates their READMEs, and CI checks that
- `test/e2e/run.sh` (about 10 minutes, also needs k3d, kubectl, helm; one run at a time per Docker host), then `test/e2e/down.sh`

- When to run what: unit tests for every change. The full suite is slow, so run it before a release or after changing routing,
  tunnels or network rules, not after every edit. CI does the same: `gh workflow run ci` starts it by hand.
- `test/e2e/9-load.sh` is a manual load test (`CONNS=19500 SECS=40` for a big run), only for changes to connection handling.
  It needs the clusters that `run.sh` leaves up.

## Releases
release-please opens a release PR from the Conventional Commits on `main`; merging it tags `vX.Y.Z`, which publishes the image
and the chart to GHCR. Every GlueLB version in the repo carries an `x-release-please-version` comment, and its file is listed in
`release-please-config.json`. Releases are immutable: fix a bad one with a new version. Upgrade edges before clusters.

## Rules
- Never clear a published address: external-dns may delete the user's DNS records.
- frp skips certificate verification without a CA file. Always set one.
- The Service hash and cluster ID formats are public and stable, and long on purpose: a short hash can be collided.
- The edge looks up DNS only through its resolver. Asking name servers directly let strangers forge a way in.
- An address inside the edge zone never counts towards `allowDomains`: anyone can point at one.
- A routing record (`_gluelb.<domain>`) counts only after a successful lookup shows that the hostname's own DNS leads elsewhere.
- Agent readiness must not wait for DNS: external-dns may itself be waiting for the rollout.
- The edge must stay one process: routing and tunnels have to restart together.
- Every misroute check in the agent and the tests stays, even if it looks redundant.
- frps gives up on its listener at the first error. Ours (`limit.go`) must only fail once closed.
- Never write a real metrics endpoint or tenant name in this public repo.
- A visitor's stream outlives its cluster's login. Never count it against the next login.

## Decisions
- Edges get their certificate over HTTP-01. frps reads it only at startup, so a renewal restarts the edge; accepted.
- The image also contains Unbound, for the edge only. Never query authoritative servers directly: that let forged records in.
- frp is embedded for now; replacing it later would break installed agents. No UDP. TLS is never terminated at the edge.
- One edge per load balancer, random then sticky; extra ones stay pending. GlueLB never checks edges and uses no
  floating IPs: only removing an edge's SRV record moves load balancers. DNS health checks may do that (docs/failover.md).
- NetworkPolicies not applying to visitors on Calico in iptables mode is accepted (elsewhere they do apply), and so is trusting the edge operator.
- `frps` has a data race in its own shutdown, so restart tests skip under `-race`; production exits the process instead.
- Clusters prove they belong through DNS at login; there are no tokens or registration. `allowDomains: ["*"]` turns this off.
- Limits on ports 80 and 7000 are constants. Floods from many addresses (about 100 or more) are out of scope: they are for the
  provider's DDoS protection.
- Release tags are not protected, and GitHub's own settings do not enforce pinned actions. Accepted; the workflows pin every action.
- The OpenTofu module covers Route53 only, creates no VMs, and has health checks on by default.
- Only edges push metrics (OTLP). In clusters, Prometheus or a collector scrapes them. Failed pushes are dropped, not held.
- Clusters cannot claim hostnames, through Ingresses or certificates: a false claim could get a real certificate, and a certificate
  check can be relayed. Only DNS says where a hostname belongs.
- Cilium's BPF host routing needs `bpf.hostLegacyRouting: true`; no eBPF program of our own to avoid that setting.
- No finalizers on Services: they would block deletion after an uninstall.
