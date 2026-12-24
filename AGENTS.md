# Sysrunc 工作区说明

## 分支

- `main` 是发布分支。默认 CRI handler 使用项目内置、基于 runc 的 Sysrunc 运行时；发布和生产变更放在此分支。
- `experiment/runtime-agnostic-fs` 探索让 Sysrunc FS 不再依赖修改版 runc。OCI adapter 负责准备 bundle、协调 FS 挂载，再调用未修改的上游 OCI 运行时，例如 runc 或 crun。仍然需要 OCI 运行时；目标是摆脱对特定 runc fork 的依赖。安装器代理目标 containerd/K3s 中兼容的 `io.containerd.runc.v2` handler，保留 `default_runtime_name`；工作负载可不指定 RuntimeClass，也可指定已有的第三方 RuntimeClass。`ociAdapter.upstreamRuntimePath` 只覆盖默认 handler；其余 handler 继承各自的 `options.BinaryName`，缺省则使用目标 containerd 进程的 PATH 解析 runc。此分支已删除 `runc/` 源码目录。历史验证记录和剩余缺口见 `RUNTIME_AGNOSTIC_VALIDATION.md`。

## 分支验收 skill

- 在 `experiment/runtime-agnostic-fs` 上，仅用 `skills/sysrunc-runtime-validation/SKILL.md` 验证运行时、FS、systemd 和 Docker。`sysrunc-in-sysrunc-test` 只在 `main` 分支使用。

## 文档语言

- 后续新增或修改的验证记录、排障结论、验收说明及项目 skill 正文使用中文；命令、文件名、配置字段、日志原文和产品专有名词保留原样。
- 修改已有英文记录时，将本次实际修改的段落改写为中文；无需为了单次变更翻译整份历史文档。

## L2 rootfs 启动

使用 `sysrunc.io/rootfs-rw-layer` 的 Pod，在注入的 `sysrunc-rootfs` sidecar 创建期间，应用容器首次启动可能报 `sysrunc sidecar oci spec unavailable`。只有应用容器随后重试且 Pod 最终 Ready，才能忽略这次错误。检查最终状态并实际读写 rootfs 层；仍停在 `StartError` 的 Pod 不算通过。`restartPolicy: Never` 的一次性 Pod 可能在首次错误后卡住，测试时使用正常的 `Always` 策略。

218 上，专用 CKM `ckm-sysrunc-fresh-1125` 使用已发布镜像 `w7panel-sysrunc:v0.1.0` 通过此项检查：nginx 重启一次后恢复，写入 `/root` 的文件在使用同一 rootfs PVC 重建 Pod 后仍存在。重建具名测试 Pod 时保留 PVC。
