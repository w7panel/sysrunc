# sysrunc

面向 Kubernetes/containerd 的系统容器组件，包含 OCI adapter、FS、admission、rootfs snapshotter 和部署工具。

## 多运行时 OCI adapter

`main` 已合入 `experiment/runtime-agnostic-fs` 的 OCI adapter 方案，调用未修改的上游运行时。安装器只代理目标 containerd/K3s 的默认 handler，保留 `default_runtime_name`；第三方 handler 的二进制、快照和注解配置保持原样，不创建 RuntimeClass。

普通 Pod 保留用户的 RuntimeClass。启用 FS 或 rootfs 时，Webhook 把原 RuntimeClass 及其 handler 写入 `sysrunc.io/original-runtimeclass`、`sysrunc.io/upstream-handler`，清空实际 Pod 的 `runtimeClassName`，经默认入口调用选定上游。控制器模板保留原配置；两项能力独立，rootfs-only 不自动放权。

节点本地保存发现的 handler 与二进制路径。`ociAdapter.upstreamRuntimePath` 只覆盖默认上游，其余继承各自的 `options.BinaryName`，缺省按目标 containerd 进程 PATH 解析 runc。配置导入由目标 containerd 的 `config dump` 处理；新增 handler 在下次安装更新时发现。容器创建时固定上游选择，后续 exec/start/delete 不随路由表更新切换运行时。

K3s 沿用有效配置生成静态模板的安装方式，第三方 handler 保留原值，仅默认 handler 配置 adapter、snapshotter 以及 `pod_annotations = ["sysrunc.io/*"]`、`container_annotations = ["sysrunc.io/*"]`；非 Sysrunc 转发规则保留。升级旧版时恢复之前保存的第三方配置，检测到外部修改则停止，不猜测覆盖。

admission 校验默认入口和目标上游的节点就绪标签。不兼容的 shim 选项、专用 snapshotter 或带 overhead 的 RuntimeClass 拒绝转换；普通第三方 Pod 不受影响。RuntimeClass 的 nodeSelector/tolerations 保留。详见[运行时验收 skill](skills/sysrunc-runtime-validation/SKILL.md)。

清理前须移除节点上仍带 Sysrunc 注解的 Pod。清理会恢复原 handler 配置，并保留 OCI wrapper 与辅助文件，供清理前已启动的普通 Pod 完成 `exec`、`delete` 等操作；节点腾空后方可手工移除这些文件。

无持久 rootfs 的容器使用普通快照路径；仅启用 FS 时，虚拟 `/proc` 可使用 `sysruncfs`，不应因此启用根目录 `fuse-overlayfs`。

启用 `snapshotter.enabled` 后，仅默认 handler 配置 Sysrunc snapshotter。升级保留已有 Pod、PVC 和旧 wrapper；新路由使用 `sysrunc.io/dispatch-*` 标签，保留旧版 adapter 标签以维持存活 Pod 的约束。

使用 Go 1.25 或更新版本执行 `make build`，产物位于 `dist/bin/generic`。

构建依赖为 Go、C 编译器、pkg-config 和 libseccomp 开发库。`make test` 覆盖自有 Go 模块，`make chart` 检查 Chart，部署脚本使用 `bats -t deploy/tests` 验证。

版本标签须与 Chart 版本匹配；发布工作流测试、构建 Linux amd64 镜像并上传 Chart。实验分支的本地验收使用具名测试镜像，不以测试结果替代正式发布。

安装器仅管理现有 containerd/K3s。按缺失工具补齐 rsync 和 FUSE helpers，不切换 CRI、不修改系统资源限额、不修复宿主包管理器。用户命名空间、FUSE 和挂载能力由目标内核与运行时提供；不支持时明确报错。升级保留恢复预检和 broker listener，无法恢复的会话需先手动处理。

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
