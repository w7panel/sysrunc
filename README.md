# sysrunc

面向 Kubernetes/containerd 的系统容器组件，包含 OCI adapter、FS、admission、rootfs snapshotter 和部署工具。

## 实验分支：多运行时 OCI adapter

`experiment/runtime-agnostic-fs` 通过 OCI adapter 调用未修改的上游运行时。安装代理目标 containerd/K3s 中现有的 `io.containerd.runc.v2` handler，保留 `default_runtime_name` 和业务 Pod 原有的 `runtimeClassName`。Pod 可不指定 RuntimeClass，也可指定已有的 `runc`、`crun` 等 RuntimeClass。Kata、runsc 等不兼容 handler 保持原配置。

每个 handler 独立保存原上游路径；`ociAdapter.upstreamRuntimePath` 只覆盖节点默认 handler。其余 handler 继承自己的 `options.BinaryName`，缺省时在目标 containerd 进程的 PATH 中解析 runc。配置导入由目标 containerd 自身的 `config dump` 处理。新增 handler 在下次升级或重装时纳入代理。随包 runc 仍可显式选择 `/usr/bin/sysrunc`。当前代理安装支持 containerd/K3s。

K3s 需要代理已存在的 handler，因此安装器将有效 containerd 配置写成完整的静态模板，避免与 `{{ template "base" . }}` 生成的表重复。卸载时恢复安装前的模板。升级 K3s 后应重新核对有效配置与新版本默认值，再重新安装 adapter。

admission 默认启用。FS/rootfs 注解 Pod 会校验所选 handler 是否已在节点上安装 adapter，并限制到对应就绪节点；不兼容 RuntimeClass 会在准入时被拒绝。配置和验收步骤见 [运行时验收 skill](skills/sysrunc-runtime-validation/SKILL.md)。

清理前须移除节点上仍带 Sysrunc 注解的 Pod。清理会恢复原 handler 配置，并保留 OCI wrapper 与辅助文件，供清理前已启动的普通 Pod 完成 `exec`、`delete` 等操作；节点腾空后方可手工移除这些文件。

无持久 rootfs 的容器使用普通快照路径；仅启用 FS 时，虚拟 `/proc` 可使用 `sysruncfs`，不应因此启用根目录 `fuse-overlayfs`。

启用 `snapshotter.enabled` 后，普通 `overlayfs/native` handler 使用 Sysrunc snapshotter 处理持久 rootfs；Sysbox 等专用 snapshotter 保留。升级时保留仍有效的 adapter 能力标签，避免 K3s 重启后已有 Pod 因节点约束失败。

使用 Go 1.25 或更新版本执行 `make build`，产物位于 `dist/bin/generic`。

构建依赖为 Go、C 编译器、pkg-config 和 libseccomp 开发库。`make test` 覆盖自有 Go 模块，`make chart` 检查 Chart，部署脚本使用 Bats 验证。

版本标签须与 Chart 版本匹配；发布工作流测试、构建 Linux amd64 镜像并上传 Chart。实验分支的本地验收使用具名测试镜像，不以测试结果替代正式发布。

安装器仅管理现有 containerd/K3s。按缺失工具补齐 rsync、FUSE helpers、iptables，不切换 CRI、不修改系统资源限额、不修复宿主包管理器。用户命名空间、FUSE 和挂载能力由目标内核与运行时提供；不支持时明确报错。升级保留恢复预检和 broker listener，无法恢复的会话需先手动处理。

历史测试快照、原始日志和现场配置不入库。可复用方法见[验收 skill](skills/sysrunc-runtime-validation/SKILL.md)；结果存放在仓库外，文档只保留脱敏结论。

| 目录 | 组件 |
| --- | --- |
| `fs/cmd/sysrunc-oci-*` | OCI adapter、准备工具及 hook |
| `fs` | FS 服务及 OCI adapter |
| `pkg` | 自有共享库和 IPC，保持独立 Go 模块 |
| `third_party/bazil` | 修改过的 FUSE 库，保留上游模块名和许可证 |
| `admission`, `snapshotter` | Kubernetes admission and rootfs snapshotter |
| `charts`, `deploy` | Helm chart and Kubernetes installer files |

来源和许可证见 [NOTICE](NOTICE)。
