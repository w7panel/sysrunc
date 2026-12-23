# sysrunc

Kubernetes-focused system-container runtime based on Sysbox. The repository keeps the OCI runtime, FS service, IPC, shared libraries, admission webhook, snapshotter, Helm chart, and Kubernetes deployment scripts together.

## 实验分支：独立运行时 handler

`experiment/runtime-agnostic-fs` 通过 OCI adapter 调用未修改的上游运行时。安装只配置独立 `sysrunc` handler，保留原 `runc` 和 `default_runtime_name`。启用 FS 或持久 rootfs 的 Pod 必须显式设置 `runtimeClassName: sysrunc`；admission 不再自动选择运行时。

上游路径按以下顺序确定：`ociAdapter.upstreamRuntimePath`、源 `runc.options.BinaryName`、目标 containerd 进程的 PATH。解析在节点文件系统视图中执行；配置导入由目标 containerd 自身的 `config dump` 处理。无法确定唯一目标、路径不可执行或指向 adapter 时安装失败。随包 runc 仍可显式选择 `/usr/bin/sysrunc`。当前独立 handler 安装支持 containerd/K3s。

`ociAdapter.defaultRuncSystemd` 和 `ociAdapter.defaultRuncRootfs` 已移除；传入 true 会拒绝安装。旧默认 runc 接管环境必须先核对依赖并恢复原配置，不能直接覆盖共享节点。配置和验收步骤见 [运行时验收 skill](skills/sysrunc-runtime-validation/SKILL.md)。

无持久 rootfs 的容器使用普通快照路径；仅启用 FS 时，虚拟 `/proc` 可使用 `sysruncfs`，不应因此启用根目录 `fuse-overlayfs`。

使用 Go 1.25 或更新版本执行 `make build`，产物位于 `dist/bin/generic`。

To publish a release, push a version tag matching the Helm chart version, such as
`v0.1.7`. The workflow tests the Go modules, builds the complete installer image
for Linux amd64 from `deploy/Dockerfile.sysrunc-k3s`, and pushes it to
`ghcr.io/w7panel/sysrunc:<tag>`. It also packages
the Helm chart and attaches
only that chart package to the GitHub Release. The tag version is embedded in
the binaries. Manual workflow dispatch validates the image build and uploads
the chart as a workflow artifact without publishing a release or image.

The FS-enabled path is still under migration. Read [MIGRATION_STATUS.md](MIGRATION_STATUS.md)
before using it for system containers or deploying it to a cluster.

| Directory | Component |
| --- | --- |
| `fs/cmd/sysrunc-oci-*` | OCI adapter、准备工具及 hook |
| `fs`, `ipc`, `libs` | FS service and shared code |
| `admission`, `snapshotter` | Kubernetes admission and rootfs snapshotter |
| `charts`, `deploy` | Helm chart and Kubernetes installer files |

See [NOTICE](NOTICE) for source revisions and license information.
