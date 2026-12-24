# sysrunc-admission

Webhook 处理显式设置 FS、rootfs、系统盘、特殊挂载、ticker 注解的 Pod，保留 `hostUsers`。未配置 RuntimeClass 时使用节点默认 handler；指定 `runc`、`crun` 等已有 RuntimeClass 时使用其对应 handler。带 Sysrunc 注解的 Pod 仅能调度到该 handler 的 adapter 已就绪的节点；不兼容的 handler 会被拒绝。

## Adapter 统一配置 FS seccomp

设置 `sysrunc.io/fs: "true"` 后，OCI adapter 在创建应用容器前将通知规则合并到 OCI spec，配置 listener，并由上游运行时安装过滤器和移交 FD。无需 `sysrunc.io/seccomp-profile` 注解，也不再向 Pod 或容器注入 `Localhost/sysrunc-fs.json`。FS 启动不再生成 kubelet profile 文件；`--seccomp-profile-root` 参数已移除。

Admission 保留 API 中的 seccompProfile 字段；统一 FS 模式下，adapter 先按 Sysbox 系统容器允许列表调整 OCI seccomp，再合并 FS notification。允许列表内的拒绝与参数限制会被调整；列表外规则保留。其他 listener 与 FS 冲突时启动失败。通知目标包括 `mount`、`umount2`、`sysinfo`、`openat`、`openat2`、`statx` 和 `getdents64`。最终安全设置应以 OCI spec 和进程检查为准。

启用 FS 时，Admission 拒绝 privileged 容器及有效 seccompProfile 为 `Unconfined` 的容器，避免与请求的通知机制冲突。无 FS 的容器维持原策略。只使用 rootfs 的 sidecar 不安装 FS listener。

Admission 根据 RuntimeClass 的 handler 和节点就绪标签自动识别路由。验收新 handler 时应验证 PID 1 与 `kubectl exec` 的真实通知处理。只检查 `Seccomp: 2` 不足以证明 FS 接收了目标 syscall。

`sysrunc-admission` validates the `sysrunc.io/rootfs-rw-layer` Pod annotation
and injects a canonical `sysrunc-rootfs` sidecar so `sysrunc-snapshotter` can
resolve PVC-backed rootfs upper/work directories safely. Application containers
never receive the rootfs PVC mount directly.

Empty writable CSI and K3s local-path PVCs are initialized by `sysrunc` from
their kubelet mount paths. Existing data is never overwritten, and unrecognized
storage paths are skipped.

Pod `CREATE` 请求满足任一条件时会进入 Webhook：

- 包含 `sysrunc.io/rootfs-rw-layer`、`sysrunc.io/rootfs-specialmounts`、`sysrunc.io/rootfs-disk-*`、`sysrunc.io/fs` 或 `sysrunc.io/ticker` 注解。

Webhook 保留 Pod 原有的 `runtimeClassName`，未指定时也不会补写。启用 rootfs 注解需要所选 handler 已安装 OCI adapter；空值或 `false` 关闭 rootfs rw-layer，不创建持久化特殊挂载。直接创建的 Pod 使用系统盘注解时，必须在 `sysrunc.io/rootfs-disk-volume` 提供已有 PVC；工作负载 webhook 会为控制器模板创建 PVC。非空 `sysrunc.io/rootfs-specialmounts` 需要启用 rootfs rw-layer。

PVC initialization works without a rootfs annotation. The sidecar is injected
only when that annotation contains a valid, enabled entry list.

The workload webhook handles Deployments, StatefulSets, DaemonSets, ReplicationControllers, Jobs, and CronJobs. Set `sysrunc.io/rootfs-disk-size` and `sysrunc.io/rootfs-disk-storage` on the workload or its Pod template. It creates or expands a PVC, fills `sysrunc.io/rootfs-disk-volume`, and supplies a rootfs entry for each app container when no custom entry is provided. PVC shrinking is rejected. Kubernetes dry-run requests do not persist PVC changes.
工作负载 webhook 保留模板中的 `runtimeClassName`；未指定时使用节点默认 handler。FS/rootfs 注解还会为模板添加已就绪 adapter 节点的调度约束。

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
  runtimeClassName: crun # 可省略，使用节点默认 handler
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

sidecar 不通过环境变量传递 rootfs rw-layer 意图。配置保留在 Pod 注解中；安装器为每个兼容 handler 配置 containerd 注解转发，例如：

```toml
[plugins.'io.containerd.cri.v1.runtime'.containerd.runtimes.crun]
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

## 统一 FS 系统容器模式

`sysrunc.io/fs: "true"` 同时开启 FS 与 Sysbox 风格的默认系统容器权限，必须显式 `hostUsers:false`，禁止 privileged 与宿主命名空间。旧 `sysrunc.io/system-container` 注解拒绝使用。rootfs-only 保持独立，不放权、不强制用户命名空间。RBAC 额外授权仍由默认关闭的 `admission.systemContainer.requireRBAC` 控制。最终 OCI 权限与 API 原始 securityContext 可能不同，详见[策略](../skills/sysrunc-runtime-validation/references/system-container-security.md)。
