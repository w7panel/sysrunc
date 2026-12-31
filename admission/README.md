# sysrunc-admission

Webhook 处理 FS/rootfs Pod，保留 hostUsers。实际 Pod 的原 RuntimeClass 与 handler 写入 sysrunc.io/original-runtimeclass、sysrunc.io/upstream-handler，再清空 runtimeClassName，走默认 adapter。普通 Pod 不改写。只调度到默认入口与目标上游均就绪的节点；不兼容 handler、专用快照和非空 RuntimeClass overhead 会拒绝转换。

## Adapter 统一配置 FS seccomp

宿主完整 FS 模式设置 `sysrunc.io/fs: "true"` 后，OCI adapter 在创建应用容器前将通知规则合并到 OCI spec，配置 listener，并由上游运行时安装过滤器和移交 FD。无需 `sysrunc.io/seccomp-profile` 注解，也不再向 Pod 或容器注入 `Localhost/sysrunc-fs.json`。FS 启动不再生成 kubelet profile 文件；`--seccomp-profile-root` 参数已移除。

独立 K3s 的内层安装使用 `installMode=nested`，Chart 显式设置 `-rootfs-only=false`，允许内层 `sysrunc.io/fs=true`。内层 OCI prep 自动采用 FUSE 视图模式，不创建自身 seccomp listener，也不增加系统容器权限；用户已有安全配置保留。独立使用 `-rootfs-only=true` 仍可拒绝 FS 请求。外层保留 FS listener，`sysrunc.io/seccomp-scenario` 省略或设置为 `normal`、`sysinfo-only` 时只通知 `sysinfo`；旧 `mount-sysinfo` 和 `nested` 均拒绝。

通知按调用者的 cgroup 和 PID namespace 区分来源；仅外层 `free` 请求改写虚拟内存字段，其他进程及内层、未知来源交内核原生处理。虚拟内存快照使用短期内存缓存，FUSE 文件视图使用 memfd 缓存。默认内层进程仍可能继承外层过滤器；显式开启 shim 代理后，新建内层 FS Pod 可由宿主创建 shim，避免继承。详见[内层 shim 代理验收](../skills/sysrunc-runtime-validation/references/inner-shim-proxy-218-validation.md)。

Admission 保留 API 中的 seccompProfile 字段；统一 FS 模式下，adapter 先按 Sysbox 系统容器允许列表调整 OCI seccomp，再合并 FS notification。允许列表内的拒绝与参数限制会被调整；列表外规则保留。其他 listener 与 FS 冲突时启动失败。通知目标仅为 `sysinfo`；基础 `/proc`、`/sys` 由上游运行时挂载，文件视图由 FUSE 提供。最终安全设置应以 OCI spec 和进程检查为准。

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

Webhook 为 FS/rootfs Pod 保存原 RuntimeClass 并清空实际字段；原类的 nodeSelector/tolerations 合并到 Pod，冲突拒绝。启用 rootfs 注解需要所选上游可通过默认 adapter 调用；空值或 `false` 关闭 rootfs rw-layer，不创建持久化特殊挂载。直接创建的 Pod 使用系统盘注解时，必须在 `sysrunc.io/rootfs-disk-volume` 提供已有 PVC；工作负载 webhook 会为控制器模板创建 PVC。非空 `sysrunc.io/rootfs-specialmounts` 需要启用 rootfs rw-layer。

PVC initialization works without a rootfs annotation. The sidecar is injected
only when that annotation contains a valid, enabled entry list.

工作负载 webhook 支持 Deployment、StatefulSet、DaemonSet、ReplicationController、Job 和 CronJob。设置 `sysrunc.io/rootfs-disk-size` 时，`sysrunc.io/rootfs-disk-storage` 与 `sysrunc.io/rootfs-disk-volume` 至少填写一个：storage 指定创建 PVC 使用的存储类；只填 volume 时必须引用同 namespace 的已有 PVC，沿用其存储类（也支持没有存储类的 PVC）。两项都填时校验已有 PVC 的存储类一致；PVC 不存在时按指定 storage 创建。webhook 回填 volume，并在未提供自定义配置时为每个应用容器生成 rootfs 条目。允许扩容、拒绝缩容，dry-run 不持久化 PVC 改动。直接创建 Pod 时使用相同的 size 与 storage/volume 规则；Pod webhook 在完整验证后创建或复用 PVC，dry-run 使用 Kubernetes DryRunAll，不持久化卷。控制器生成的子 Pod、ReplicaSet 和 Job 复用上层已准备的 PVC，不在重建或调整副本数时重复扩缩容。Pod 删除后要复用自动创建的卷，应保留并填写回填的 volume 名称；再次提交不带 volume 的新 Pod 会申请新卷。
工作负载 webhook 保留模板中的 `runtimeClassName`；未指定时使用节点默认 handler。模板只校验路由；实际 Pod 创建时才改写路由并添加就绪节点约束。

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

sidecar 不通过环境变量传递 rootfs rw-layer 意图。配置保留在 Pod 注解中；安装器只为默认 handler 配置注解转发，保留其他供应方规则，例如默认 handler 为 runc：

```toml
[plugins.'io.containerd.cri.v1.runtime'.containerd.runtimes.runc]
  pod_annotations = ["sysrunc.io/*"]
  container_annotations = ["sysrunc.io/*"]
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

Webhook 匹配带 Sysrunc 注解的 Pod CREATE 请求，使用 `failurePolicy: Fail`、`sideEffects: NoneOnDryRun`、`reinvocationPolicy: IfNeeded` 和 10 秒超时。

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

宿主完整模式的 `sysrunc.io/fs: "true"` 同时开启 FS 与 Sysbox 风格的默认系统容器权限，`hostUsers` 可省略或显式设为 true/false，禁止 privileged 与宿主命名空间。旧 `sysrunc.io/system-container` 注解拒绝使用。rootfs-only 保持独立，不放权、不强制用户命名空间。RBAC 额外授权仍由默认关闭的 `admission.systemContainer.requireRBAC` 控制。最终 OCI 权限与 API 原始 securityContext 可能不同，详见[策略](../skills/sysrunc-runtime-validation/references/system-container-security.md)。
