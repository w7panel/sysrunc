# sysrunc

Kubernetes-focused system-container runtime based on Sysbox. The repository keeps the OCI runtime, FS service, IPC, shared libraries, admission webhook, snapshotter, Helm chart, and Kubernetes deployment scripts together.

## 实验分支：多运行时 OCI adapter

`experiment/runtime-agnostic-fs` 通过 OCI adapter 调用未修改的上游运行时。安装代理目标 containerd/K3s 中现有的 `io.containerd.runc.v2` handler，保留 `default_runtime_name` 和业务 Pod 原有的 `runtimeClassName`。Pod 可不指定 RuntimeClass，也可指定已有的 `runc`、`crun` 等 RuntimeClass。Kata、runsc 等不兼容 handler 保持原配置。

每个 handler 独立保存原上游路径；`ociAdapter.upstreamRuntimePath` 只覆盖节点默认 handler。其余 handler 继承自己的 `options.BinaryName`，缺省时在目标 containerd 进程的 PATH 中解析 runc。配置导入由目标 containerd 自身的 `config dump` 处理。新增 handler 在下次升级或重装时纳入代理。随包 runc 仍可显式选择 `/usr/bin/sysrunc`。当前代理安装支持 containerd/K3s。

K3s 需要代理已存在的 handler，因此安装器将有效 containerd 配置写成完整的静态模板，避免与 `{{ template "base" . }}` 生成的表重复。卸载时恢复安装前的模板。升级 K3s 后应重新核对有效配置与新版本默认值，再重新安装 adapter。

admission 默认启用。FS/rootfs 注解 Pod 会校验所选 handler 是否已在节点上安装 adapter，并限制到对应就绪节点；不兼容 RuntimeClass 会在准入时被拒绝。配置和验收步骤见 [运行时验收 skill](skills/sysrunc-runtime-validation/SKILL.md)。

清理前须移除节点上仍带 Sysrunc 注解的 Pod。清理会恢复原 handler 配置，并保留 OCI wrapper 与辅助文件，供清理前已启动的普通 Pod 完成 `exec`、`delete` 等操作；节点腾空后方可手工移除这些文件。

无持久 rootfs 的容器使用普通快照路径；仅启用 FS 时，虚拟 `/proc` 可使用 `sysruncfs`，不应因此启用根目录 `fuse-overlayfs`。

启用 `snapshotter.enabled` 后，普通 `overlayfs/native` handler 使用 Sysrunc snapshotter 处理持久 rootfs；Sysbox 等专用 snapshotter 保留。升级时保留仍有效的 adapter 能力标签，避免 K3s 重启后已有 Pod 因节点约束失败。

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
