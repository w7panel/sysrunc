# sysrunc-admission

Webhook 处理使用 `sysrunc` RuntimeClass 或显式设置 FS、rootfs、系统盘、特殊挂载、ticker 注解的 Pod，保留 `hostUsers`。未配置 RuntimeClass 时，默认 handler 必须使用 OCI adapter 并转发相关注解，Admission 同时开启 `-default-runc-adapter=true`。默认 handler 使用 Sysrunc snapshotter 时才能开启 `-default-runc-rootfs=true`。其他未受管理的 RuntimeClass 使用这些注解时会被拒绝。

## Adapter 统一配置 FS seccomp

设置 `sysrunc.io/fs: "true"` 后，OCI adapter 在创建应用容器前将通知规则合并到 OCI spec，配置 listener，并由上游运行时安装过滤器和移交 FD。无需 `sysrunc.io/seccomp-profile` 注解，也不再向 Pod 或容器注入 `Localhost/sysrunc-fs.json`。FS 启动不再生成 kubelet profile 文件；`--seccomp-profile-root` 参数已移除。

Admission 保留用户已有的 Pod、应用和 init 容器 seccompProfile。adapter 只把原策略无条件允许的目标 syscall 改为通知，保留拒绝规则、参数限制和默认动作；其他 listener 与 FS 冲突时启动失败。通知目标包括 `mount`、`umount2`、`sysinfo`、`openat`、`openat2`、`statx` 和 `getdents64`。受限 profile 可能禁止工作负载需要的操作，不会为了让其启动而自动放宽策略。

启用 FS 时，Admission 拒绝 privileged 容器及有效 seccompProfile 为 `Unconfined` 的容器，避免与请求的通知机制冲突。无 FS 的容器维持原策略。只使用 rootfs 的 sidecar 不安装 FS listener。

额外 RuntimeClass 统一通过 `admission.additionalRuntimeClasses` 配置，加入前必须验证 handler 使用 adapter，并验证 PID 1 与 `kubectl exec` 的真实通知处理。只检查 `Seccomp: 2` 不足以证明 FS 接收了目标 syscall。

`sysrunc-admission` validates the `sysrunc.io/rootfs-rw-layer` Pod annotation
and injects a canonical `sysrunc-rootfs` sidecar so `sysrunc-snapshotter` can
resolve PVC-backed rootfs upper/work directories safely. Application containers
never receive the rootfs PVC mount directly.

Empty writable CSI and K3s local-path PVCs are initialized by `sysrunc` from
their kubelet mount paths. Existing data is never overwritten, and unrecognized
storage paths are skipped.

Pod `CREATE` 请求满足任一条件时会进入 Webhook：

- `spec.runtimeClassName` 为 `sysrunc`。
- 包含 `sysrunc.io/rootfs-rw-layer`、`sysrunc.io/rootfs-specialmounts`、`sysrunc.io/rootfs-disk-*`、`sysrunc.io/fs` 或 `sysrunc.io/ticker` 注解。

The webhook never selects a RuntimeClass. A nonempty, enabled rootfs annotation
requires either the `sysrunc` RuntimeClass or an absent RuntimeClass with the
configured default OCI adapter. An empty value or `false` disables
the rootfs rw-layer and does not create persistent special mounts.
Any of these annotations on another explicit RuntimeClass is rejected, so a
Pod cannot appear opted in without receiving the requested FS or seccomp setup.
On a directly created Pod, system disk annotations require an existing claim
name in `sysrunc.io/rootfs-disk-volume`; the workload webhook creates claims
for controller templates. Nonempty `sysrunc.io/rootfs-specialmounts` requires
an enabled rootfs rw-layer.

PVC initialization works without a rootfs annotation. The sidecar is injected
only when that annotation contains a valid, enabled entry list.

The workload webhook handles Deployments, StatefulSets, DaemonSets, ReplicationControllers, Jobs, and CronJobs. Set `sysrunc.io/rootfs-disk-size` and `sysrunc.io/rootfs-disk-storage` on the workload or its Pod template. It creates or expands a PVC, fills `sysrunc.io/rootfs-disk-volume`, and supplies a rootfs entry for each app container when no custom entry is provided. PVC shrinking is rejected. Kubernetes dry-run requests do not persist PVC changes.
When both default-runc adapter and rootfs options are enabled, the generated
Pod template keeps `runtimeClassName` absent and uses the configured default
handler. Otherwise the workload webhook supplies `runtimeClassName: sysrunc`
for a template that did not select a RuntimeClass.

## Rootfs Rw-Layer Annotation

Put the annotation under a Pod's `metadata.annotations`. For Deployment, StatefulSet, and other controllers, put it under `spec.template.metadata.annotations`.

```yaml
apiVersion: v1
kind: Pod
metadata:
  annotations:
    sysrunc.io/rootfs-rw-layer: |
      [
        {
          "name": "c1",
          "volumeName": "rootfs",
          "path": "containers/c1"
        }
      ]
spec:
  runtimeClassName: sysrunc
  containers:
    - name: c1
      image: alpine:3.23.5
  volumes:
    - name: rootfs
      persistentVolumeClaim:
        claimName: sysrunc-rootfs-pvc
```

Each annotation entry has this meaning:

| Field | Meaning |
| --- | --- |
| `name` | Target app container name. It must exist in `spec.containers`. |
| `volumeName` | Name of a PVC-backed `spec.volumes[]` entry. |
| `path` | Persistent rootfs rw-layer directory inside that PVC. It must be relative and must not escape the PVC root. |
| `persistentSpecialMounts` / `specialPath` | Legacy fields accepted for existing Pods. New Pods use `sysrunc.io/rootfs-specialmounts` for extra paths; PVC-backed built-in paths are always enabled. |

Validation is fail-closed. The webhook denies the request when the annotation is invalid, a referenced container is missing, a referenced volume is not a PVC volume, a PVC claim name is empty, a container is configured more than once, or `path` is absolute or escapes through `..`.
Rootfs entries can name regular app containers only. Init containers are
rejected because they start before the regular rootfs sidecar; `sysrunc-rootfs`
is reserved for the injected sidecar and cannot be a rootfs entry target.

## Sidecar Injection

When validation succeeds, `sysrunc-admission` injects or replaces a container named `sysrunc-rootfs`.

The injected sidecar is canonical:

- `name`: `sysrunc-rootfs`
- `image`: the sandbox image detected from containerd config, or containerd's default sandbox image
- `volumeMounts`: one mount for each unique `volumeName` in the annotation
- `env`: empty
- `command`: empty

The sidecar is placed before app containers, preserving their relative order.
Kubelet starts regular containers in spec order; the snapshotter needs the
sidecar's OCI spec when it creates an app rootfs. If the incoming Pod already
contains a `sysrunc-rootfs` container, it is removed and replaced with the
canonical sidecar. This prevents users from tampering with sidecar image,
command, environment, or mounts.

The sidecar does not carry rootfs rw-layer intent in environment variables. Rootfs configuration remains in the Pod annotation, which containerd forwards into each container OCI spec when the runtime is configured with:

```toml
[plugins.'io.containerd.cri.v1.runtime'.containerd.runtimes.sysrunc]
  pod_annotations = ["sysrunc.io/rootfs-rw-layer", "sysrunc.io/rootfs-specialmounts"]
```

`sysrunc-snapshotter` reads that OCI annotation for container intent and reads
the `sysrunc-rootfs` sidecar OCI mounts only to resolve each PVC's node-side
mount path.

## Persistent Special Directories

For every matching rootfs entry, `sysrunc-snapshotter` writes the resolved PVC source to a root-only handoff under:

```text
/run/sysrunc/rootfs-pvc-handoff/<container-id-hash>.json
```

`sysrunc` passes the container's special-directory configuration to
`sysrunc-fs`. FS validates the root-only handoff against the container ID,
Pod UID, container name, and volume name, then resolves the configured
rw-layer directory. FS seeds each new special directory once from the merged
image rootfs and installs a recursive idmapped bind mount in the container's
mount namespace. The handoff is removed with the container snapshot.

Without per-entry opt-in, that container still supports persistent rootfs
`upper/work`; no special-directory mount is created. Another container or
sidecar cannot inherit the setting.

The resulting PVC layout is:

```text
<PVC>/<path>/
├── upper/
├── work/
└── special/
    ├── var/lib/docker/
    ├── var/lib/kubelet/
    ├── var/lib/k0s/
    ├── var/lib/rancher/k3s/
    ├── var/lib/rancher/rke2/
    ├── var/lib/buildkit/
    ├── var/lib/containerd/io.containerd.snapshotter.v1.overlayfs/
    └── srv/data/
```

There is no `meta.json`. The `special/` directories are bind-mounted explicitly so inner Docker and K3s see the PVC's real filesystem rather than overlay-on-FUSE. A missing directory is initialized once from the image directory (or created empty if absent), then atomically published. Existing PVC ownership, ACLs, and xattrs are never rewritten. Persistent special mounts require idmapped mounts; startup fails if the source filesystem cannot provide them.

## Webhook Server

The server exposes:

- `GET /healthz`: readiness/liveness endpoint
- `POST /mutate`: Kubernetes AdmissionReview endpoint

Only Pod resources are supported. Other resources are denied with `unsupported resource <name>`.

Admission request bodies are limited to 1 MiB.

## TLS And Webhook Bootstrap

`sysrunc-admission` can run with explicit TLS files or bootstrap its own Kubernetes webhook resources.

Important flags:

| Flag | Purpose |
| --- | --- |
| `--addr` | Listen address, default `:9443`. |
| `--tls-cert`, `--tls-key` | Explicit serving certificate and key. Must be set together. |
| `--allow-insecure-http` | Allow plaintext HTTP. Development only. |
| `--bootstrap-webhook` | Create/refresh CA Secret, TLS Secret, Lease, and MutatingWebhookConfiguration. |
| `--namespace` | Namespace for webhook-owned runtime resources. Defaults to `POD_NAMESPACE`, then `sysrunc-system`. |
| `--service-name`, `--service-port` | Kubernetes Service used by the webhook client config. |
| `--webhook-name` | MutatingWebhookConfiguration name. Default `sysrunc-webhook-mutator`. |
| `--ca-secret-name`, `--tls-secret-name` | Secret names used for bootstrap TLS. |
| `--lease-name` | Lease name for certificate/bootstrap coordination. |
| `--containerd-config-dir` | Directory used to detect the sandbox image from containerd config. |

When `--bootstrap-webhook=true`, one elected replica manages certificate resources and webhook configuration. All replicas wait for and refresh the serving TLS certificate from the configured Secret.

The generated webhook matches Pod create requests that use a managed
RuntimeClass or carry either rootfs rw-layer annotation. It uses
`failurePolicy: Fail`, `sideEffects: None`, `reinvocationPolicy: IfNeeded`, and
a 10 second timeout.

## Sandbox Image

The sidecar image must match the cluster sandbox image. `sysrunc-admission`
detects it from containerd config:

- With `--containerd-config-dir`, it reads from that directory.
- Without it, it uses the default containerd config lookup.
- If no sandbox image is configured, the containerd default is used.

## Build And Test

```bash
cd admission && go test ./...
```

From the repository root:

```bash
make build
```
