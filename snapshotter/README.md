# sysrunc-snapshotter

`sysrunc-snapshotter` 是 containerd 的独立代理 snapshotter，按容器是否配置 rootfs 持久化选择挂载方式：

| 场景 | 挂载方式 | 可写层位置 |
| --- | --- | --- |
| 未匹配 `sysrunc.io/rootfs-rw-layer`，包括 sidecar | 内核 `overlayfs` | 节点快照目录 |
| 匹配 rootfs 持久化配置 | `fuse-overlayfs` | 指定 PVC |
| snapshotter 在嵌套 user namespace 中处理 PVC rootfs | 先合并物化，再 bind mount | 指定 PVC |

镜像解包及多层只读视图使用内核 overlayfs；无父层或单父层只读视图使用 bind mount。普通内层容器也走内核 overlayfs，不物化整份镜像。内核不支持所需挂载时直接返回错误，不静默退回 FUSE。`sysrunc.io/fs` 只控制虚拟 `/proc`，不参与镜像根目录挂载方式的选择。

快照元数据和镜像层保存在：

```text
<containerd-root>/io.containerd.snapshotter.v1.sysrunc
```

rootfs 持久化仅替换 `upperdir/workdir`，`lowerdir` 仍来自节点的镜像层。普通容器使用 containerd 原生 `uidmap/gidmap` 参数，创建可写层时将根目录属主设为映射后的 UID/GID；PVC FUSE 路径继续使用 `uidmapping/gidmapping`。嵌套 user namespace 根据内核能力使用 `userxattr`。

此改动仍使用名为 `sysrunc` 的代理插件和它的元数据目录，并非将 CRI handler 切换到另一个 `overlayfs` 插件。已运行容器的挂载不会因源码修改而变化。

## Run

```bash
sysrunc-snapshotter \
  --socket /run/sysrunc-snapshotter.sock \
  --root /var/lib/containerd/io.containerd.snapshotter.v1.sysrunc \
  --containerd-socket /run/containerd/containerd.sock
```

All runtime paths are explicit. `--socket` must match the containerd proxy
plugin address, `--root` stores metadata and snapshots, and
`--containerd-socket` reads Kubernetes container labels and sidecar OCI specs.

The `sysrunc` CRI handler uses this snapshotter. The global CRI image
snapshotter remains the host default, for example `overlayfs`.

Configure containerd so the `sysrunc` runtime uses this snapshotter. Forward
`sysrunc.io/rootfs-rw-layer` into each container OCI spec. A matching rootfs entry makes the snapshotter write a root-only
PVC handoff under `/run/sysrunc/rootfs-pvc-handoff`; `sysrunc-fs` consumes it to
prepare and bind-mount PVC-backed special directories without adding a PVC mount to the
application Pod. Empty or `false` annotations create no special mounts.

```toml
[proxy_plugins."sysrunc"]
  type = "snapshot"
  address = "/run/sysrunc-snapshotter.sock"
  capabilities = ["remap-ids"]

[plugins.'io.containerd.cri.v1.runtime'.containerd.runtimes.sysrunc]
  runtime_type = "io.containerd.runc.v2"
  snapshotter = "sysrunc"
  pod_annotations = ["sysrunc.io/rootfs-rw-layer"]
```

## Remap Contract

snapshotter 消费 containerd 的 `containerd.io/snapshot/uidmapping` 和 `containerd.io/snapshot/gidmapping` 标签。普通 overlayfs/bind 挂载返回原生 `uidmap=`、`gidmap=`；PVC FUSE 挂载返回 `uidmapping=`、`gidmapping=`。

For `hostUsers: false` pods, containerd only delegates remap handling to the proxy snapshotter when the proxy plugin advertises `remap-ids`.

Containerd reads proxy snapshotter capabilities from its static config; the
external daemon cannot publish them through the snapshot gRPC service. Keep
containerd config, snapshotter state, and runtime validation in sync when
changing this capability. Existing committed snapshots created under a
different remap mode may need to be removed and unpacked again before reuse.

Verify the runtime contract after changing containerd config and restarting containerd/k3s:

```bash
ctr plugins ls -d id==sysrunc
```

启用映射委托后，插件信息必须包含 `Capabilities: remap-ids`。对新建的 `hostUsers:false` Pod，执行 `ctr -n k8s.io snapshots --snapshotter sysrunc mounts <container-id>`，应根据挂载类型看到原生 `uidmap/gidmap` 或 FUSE `uidmapping/gidmapping` 参数。快照列表不应为该 Pod 新增 `*-remap` 父快照；未声明 `remap-ids` 时 containerd 可能使用该回退路径。

## Rootfs Rw-Layer Annotation

Put `sysrunc.io/rootfs-rw-layer` under the workload Pod's
`metadata.annotations`. For controllers such as Deployment or StatefulSet,
put it under `spec.template.metadata.annotations`.

`sysrunc-admission` validates this annotation and injects a canonical
`sysrunc-rootfs` sidecar. The sidecar does not carry rootfs configuration in
environment variables; it mounts the requested PVC volumes so the snapshotter
can resolve each `volumeName` to the trusted node-side PVC mount path.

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
| `name` | Target app container name. |
| `volumeName` | Name of a PVC-backed `spec.volumes[]` entry. |
| `path` | Persistent rootfs rw-layer directory inside that PVC. |
| `persistentSpecialMounts` / `specialPath` | Legacy fields accepted for existing Pods. New Pods use `sysrunc.io/rootfs-specialmounts` for extra paths. |

At runtime, `sysrunc-snapshotter` reads the current container OCI annotation
`sysrunc.io/rootfs-rw-layer` to find the matching container entry. It uses
containerd labels to find the current Pod's `sysrunc-rootfs` sidecar OCI spec,
then reads sidecar OCI mounts to resolve `volumeName` to the node-side PVC.

`path` must be relative and must not escape the PVC root. The snapshotter never
infers a host path from `volumeName` alone; it must match the sidecar mount at
`/var/lib/sysrunc/rootfs-rw-volume/<volumeName>`. If no annotation entry is
available for a container, native overlay mounts are returned unchanged. Once
an entry exists, malformed data, unavailable sidecar metadata, or a missing
requested mount fails closed for that rootfs rw-layer request.

Rootfs preparation is local to `sysrunc-snapshotter`; it is not performed by
the admission webhook, a database, or a containerd fork.

When an annotation entry exists, the snapshotter prepares this layout under the resolved PVC mount path plus `path`:

```text
upper/
work/
special/
```

Existing `upper/` and `work/` paths must be directories and must not be symlinks. Symlink path components are rejected before creating or reusing the layer.

The identity of a reusable rootfs rw-layer is the configured PVC-backed path, not
the container image. Recreating a Pod with the same `volumeName` and `path` may
reuse the existing `upper/` and `work/` over a different image. This is an
intentional persistence semantic: users are responsible for choosing stable paths
whose lifecycle matches the desired rootfs state. The current Kubernetes
annotation path does not use image chain identity to reject cross-image reuse.

The current Kubernetes path does not depend on custom rootfs rw-layer snapshot labels. Stock containerd CRI does not pass Pod rootfs persistence data, PVC names, or Pod volume data to app-container snapshot `Prepare` calls. If no rootfs rw-layer annotation entry exists for a container, native overlay mounts are returned unchanged.

## Build And Test

```bash
cd snapshotter && go test ./...
```

The module currently targets Go 1.24.3; the root workspace requires Go 1.25.

From the repository root:

```bash
make build
```
