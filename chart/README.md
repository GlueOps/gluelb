# GlueLB chart
Public HTTPS for LoadBalancer Services through a shared pool of edge nodes. Setup and upgrades are in the [main README](https://github.com/GlueOps/gluelb#use-it-in-a-cluster).

## Values

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| agent.nodeSelector."kubernetes.io/os" | string | `"linux"` |  |
| agent.resources.requests.cpu | string | `"50m"` |  |
| agent.resources.requests.memory | string | `"64Mi"` |  |
| agent.tolerations | list | `[{"operator":"Exists"}]` | Agents must run wherever ingress pods run, so they tolerate everything by default. |
| caConfigMap | string | `""` | ConfigMap with a `ca.crt` entry, only if the edges use a private certificate authority. |
| controller.nodeSelector | object | `{}` |  |
| controller.resources.requests.cpu | string | `"10m"` |  |
| controller.resources.requests.memory | string | `"64Mi"` |  |
| controller.tolerations | list | `[]` |  |
| default | bool | `false` | Also take LoadBalancer Services that name no loadBalancerClass, in `namespaces`. Leave this off if anything else in the cluster handles load balancers, and list the namespaces if some of them must stay internal. Turning it off again stops serving those Services, but they keep their address: see "Leaving" in the main README. |
| env | object | `{}` | Extra environment variables for both workloads. |
| existingSecret | string | `""` | Name of an existing Secret with the cluster key (entry "seed"). Leave empty to have one created and kept. |
| image.pullPolicy | string | `"IfNotPresent"` |  |
| image.repository | string | `"ghcr.io/glueops/gluelb"` |  |
| image.tag | string | `""` | The chart's own version if empty. To pin the image: `v1.2.3@sha256:...` |
| metrics.enabled | bool | `false` | Prometheus metrics. The agents use the node's network, so theirs are reachable on each node's IP at port 27072, without authentication: allow it only from your Prometheus. |
| metrics.podMonitor.enabled | bool | `false` | Needs the Prometheus Operator. |
| metrics.podMonitor.labels | object | `{}` | Must match your Prometheus's podMonitorSelector. |
| namespaces | list | `["*"]` | Namespaces whose Services may be published. `"*"` allows all; list them if tenants can create Services. |
| zone | string | `""` | Domain of the edge pool, e.g. `edge.example.com`. Required. |
