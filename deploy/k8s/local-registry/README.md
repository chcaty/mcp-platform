# Local container registry

A single-replica [distribution/registry] serving the images the platform builds,
so `BuildKit → registry → MCP pod` stays inside the cluster instead of pushing
multi-megabyte layers through a WAN link.

* Namespace: `mcp-registry`
* Endpoint: `<node-ip>:30500` (NodePort, HTTP, anonymous pull/push)
* Storage: 20 GiB `local-path` PVC pinned to one node
* Garbage collection: nightly CronJob (`gc-cronjob.yaml`)

The registry is deliberately plain HTTP and unauthenticated: it is reachable
from the cluster network only, and every node is configured to trust it (see
[Node trust](#node-trust)). Add TLS + `htpasswd` before exposing it beyond the
LAN.

## Files

| File | Contents |
| --- | --- |
| `registry.yaml` | Namespace, PVC, ConfigMap (`config.yml`), Deployment, NodePort Service |
| `gc-cronjob.yaml` | Nightly `registry garbage-collect` CronJob |

Both files are plain manifests — apply them directly or through your own GitOps
pipeline:

```sh
kubectl apply -f deploy/k8s/local-registry/registry.yaml
kubectl apply -f deploy/k8s/local-registry/gc-cronjob.yaml
```

## Node pinning

`local-path` volumes live on one node, so the registry pod and the GC job both
select `kubernetes.io/hostname: armbian-15`. If that node is replaced, edit both
`nodeSelector` blocks together; the PVC itself cannot migrate, so the data has
to be copied (`skopeo copy --all` from the `:5000` port, or a `docker save` /
`docker load` round trip, or a plain `rsync` of `/var/lib/registry` with the
registry stopped) before the selector is repointed.

## Wiring the platform to it

Three settings must agree, otherwise builds push to one place and pods pull from
another:

1. The platform's image namespace, e.g. `IMAGE_NAMESPACE=192.168.5.15:30500/mcp`
   (Helm: `imageNamespace`).
2. BuildKit's trust for that host:
   `[registry."192.168.5.15:30500"]` with `http = true` and `insecure = true`
   (Helm: `buildkitd.config`).
3. Every node's containerd trust (next section).

No push credentials are needed while the registry is anonymous; if you add
`htpasswd`, set `manager.dockerConfigSecret` to a `config.json` whose `auths`
key is the exact registry host.

## Node trust

k3s reads per-host configuration from
`/var/lib/rancher/k3s/agent/etc/containerd/certs.d/<host>/hosts.toml` at pull
time, so no restart is required for a new entry:

```toml
# /var/lib/rancher/k3s/agent/etc/containerd/certs.d/192.168.5.15:30500/hosts.toml
server = "http://192.168.5.15:30500"

[host."http://192.168.5.15:30500"]
  capabilities = ["pull", "resolve", "push"]
```

Those files are regenerated from `/etc/rancher/k3s/registries.yaml` whenever k3s
restarts, so record the same host there as well, next to the default mirrors:

```yaml
mirrors:
  "192.168.5.15:30500":
    endpoint:
      - "http://192.168.5.15:30500"
```

## Garbage collection

At 03:30 Asia/Shanghai the `registry-gc` CronJob runs

```
/bin/registry garbage-collect --delete-untagged=false /etc/docker/registry/config.yml
```

against the same PVC and the same `config.yml`, then exits. Run it by hand with:

```sh
kubectl -n mcp-registry create job --from=cronjob/registry-gc registry-gc-manual
kubectl -n mcp-registry logs job/registry-gc-manual
```

**Do not push while GC is running.** `registry garbage-collect` walks the blob
directory without coordinating with in-flight uploads, so a push that lands
mid-walk can leave a manifest pointing at a blob the collector just removed.
The schedule keeps it in a quiet window and `concurrencyPolicy: Forbid` stops
overlapping runs, but nothing blocks a human pushing at 03:30. To be strict,
enable the registry's maintenance read-only mode
(`storage.maintenance.readonly.enabled: true`) for the duration, run the job,
then turn it back off.

`--delete-untagged=false` is the conservative mode: it reclaims blobs no
manifest references (interrupted pushes, manifests deleted through the API) and
keeps every tagged layer. It does **not** expire old tags — each build pushes a
new tag and those accumulate. Tag retention is out of scope here; prune tags via
the registry API (`DELETE /v2/<name>/manifests/<tag>`) before running GC if disk
pressure demands it.

## Running against an external registry

The platform does not care which registry it uses: point `imageNamespace` and the
two image repositories at another host and it pushes there instead. What it
cannot do is run that registry's garbage collection — `distribution` exposes GC
only as the `registry garbage-collect` command on the registry's own host, never
over the HTTP API — so an external registry keeps its own schedule:

* **Harbor**: Administration → Garbage Collection → "Schedule" tab
  (`POST /api/v2.0/system/gc/schedule`, cron has six fields: seconds first).
  `delete_untagged: false` is the conservative choice.
* **A plain `registry:2`**: run
  `/bin/registry garbage-collect --delete-untagged=false /etc/docker/registry/config.yml`
  from a cron job on the machine that owns `/var/lib/registry`, under the same
  "no pushes during the walk" rule as above.
* **A registry fronted by a management UI**: use that UI's own GC control (the
  one shipped with this cluster exposes "待 GC" and a manual GC button); nothing
  in this directory reaches it.

Switching back is a values change, not a migration:

```yaml
imageNamespace: images.example.internal:5000/mcp
image:
  repository: images.example.internal:5000/mcp/manager-go
gatewayImage:
  repository: images.example.internal:5000/mcp/gateway-go
# Only when that registry requires authentication: a Secret holding config.json
# whose `auths` key is exactly that host.
manager:
  dockerConfigSecret: registry-docker-config
buildkitd:
  config: |
    [registry."images.example.internal:5000"]
      insecure = true
```

Images already pushed stay where they are; rebuild (or retag + push through
`ctr`) to populate the new registry.

## Verifying

```sh
curl -fsS http://192.168.5.15:30500/v2/_catalog          # repository list
curl -fsS http://192.168.5.15:30500/v2/mcp/manager-go/tags/list
k3s crictl pull 192.168.5.15:30500/mcp/manager-go:<tag>  # on a node
```

[distribution/registry]: https://github.com/distribution/distribution
