# Sysrunc 工作区说明

## 分支

- `main` 是发布分支。默认 CRI handler 使用项目内置、基于 runc 的 Sysrunc 运行时；发布和生产变更放在此分支。
- `experiment/runtime-agnostic-fs` 探索让 Sysrunc FS 不再依赖修改版 runc。OCI adapter 负责准备 bundle、协调 FS 挂载，再调用未修改的上游 OCI 运行时，例如 runc 或 crun。仍然需要 OCI 运行时；目标是摆脱对特定 runc fork 的依赖。安装器只代理目标 containerd/K3s 的默认 `io.containerd.runc.v2` handler，保留 `default_runtime_name` 和第三方 handler 配置，不创建 RuntimeClass。普通 Pod 保留用户 RuntimeClass；启用 FS 或 rootfs 的实际 Pod 将原 RuntimeClass 与 handler 存入注解并清空 runtimeClassName，由默认入口分派上游；控制器模板保留原选择。`ociAdapter.upstreamRuntimePath` 只覆盖默认 handler；其余 handler 继承各自的 `options.BinaryName`，缺省则使用目标 containerd 进程的 PATH 解析 runc。此分支已删除 `runc/` 源码目录。现行验收步骤见 `skills/sysrunc-runtime-validation/SKILL.md`。

## 分支验收 skill

- 在 `experiment/runtime-agnostic-fs` 上，仅用 `skills/sysrunc-runtime-validation/SKILL.md` 验证运行时、FS、systemd 和 Docker。`sysrunc-in-sysrunc-test` 只在 `main` 分支使用。

## 文档语言

- 后续新增或修改的验证记录、排障结论、验收说明及项目 skill 正文使用中文；命令、文件名、配置字段、日志原文和产品专有名词保留原样。
- 修改已有英文记录时，将本次实际修改的段落改写为中文；无需为了单次变更翻译整份历史文档。

## L2 rootfs 启动

使用 `sysrunc.io/rootfs-rw-layer` 的 Pod，在注入的 `sysrunc-rootfs` sidecar 创建期间，应用容器首次启动可能报 `sysrunc sidecar oci spec unavailable`。只有应用容器随后重试且 Pod 最终 Ready，才能忽略这次错误。检查最终状态并实际读写 rootfs 层；仍停在 `StartError` 的 Pod 不算通过。`restartPolicy: Never` 的一次性 Pod 可能在首次错误后卡住，测试时使用正常的 `Always` 策略。


## 文件与验收数据

- 自有共享库与 IPC 放在 `pkg`；第三方 FUSE fork 放在 `third_party/bazil`。
- 保留 `skills` 下 Markdown、可复用脚本和脱敏模板；原始结果、快照、凭证及现场配置保存在仓库外，不提交。
- 不自动切换 CRI、迁移旧版工作负载或修改宿主全局资源限额。升级须保留有效路由标签及 FUSE/broker 恢复保障。
