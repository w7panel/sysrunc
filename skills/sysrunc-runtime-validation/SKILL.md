---
name: sysrunc-runtime-validation
description: 验证 OCI adapter 的运行时选择、宿主与内层 K3s 安装、真实 FS、systemd、Docker 和持久化。
---

# Sysrunc 运行时验收

适用于 `experiment/runtime-agnostic-fs`。先验证宿主 Ubuntu/systemd，再验证独立内层 K3s。只执行本次改动涉及的组合，分别报告源码测试、已发布镜像和实际运行节点的结论。

## 目标与数据

- 在仓库外保存 kubeconfig、目标配置、原始日志、快照、CSV 和运行身份。不得提交节点地址、凭证、本地工作路径或现场资源清单。
- 明确目标集群、namespace、节点、具名工作负载及 PVC。模板使用前选择可用镜像、StorageClass、RuntimeClass 和不冲突的网络 CIDR。
- [目标检查](references/targets.md)核对实际上游运行时；[验收 runner](references/runner.md)支持 smoke、fresh、persistence、full。`fresh` 和 `persistence` 至少观察 30 秒。
- [工作负载](references/workloads.md)覆盖 systemd、Docker 和 TTY；[独立 K3s](references/standalone-k3s.md)覆盖内层安装和持久化。保留本次测试所需 PVC，不能删除后重新创建来获得通过结果。

## RuntimeClass 与 FS

安装器包装目标 containerd/K3s 中兼容的 `io.containerd.runc.v2` handler，保留默认 handler 名称。分别检查不指定 RuntimeClass、显式 runc、显式 crun。`ociAdapter.upstreamRuntimePath` 只覆盖默认 handler；其余 handler 继承自己的 `options.BinaryName`，缺省时按目标 containerd 进程的 PATH 解析 runc。

核对已加载的 handler、wrapper、相邻 `.runtime` 文件、上游版本与哈希。普通 Pod 不应获得 FS listener。FS Pod 使用 `sysrunc.io/fs=true`，不再注入 `Localhost/sysrunc-fs.json`；核对用户 securityContext 保留、PID 1 和 exec 的 `Seccomp: 2`、真实 `sysruncfs` 挂载以及虚拟文件读写。就绪 socket 和 Ready 状态不能单独证明 FS 工作正常。

启用 snapshotter 时普通 overlayfs/native handler 使用 Sysrunc snapshotter，专用 snapshotter 保留。无 rootfs 持久化的容器应走内核 overlay/bind；只有持久 rootfs 使用相应 FUSE 路径。按容器 ID 检查，不能用共享 FS 进程存在与否判断。

## 升级、恢复与卸载

安装前记录现有工作负载的 UID、Ready、重启数、各 handler、snapshotter 和 broker FD Store。升级时有效 adapter 标签须持续存在；完成后一次更新标签。只有版本或配置工具变化不能刷新存活 Pod；FS 单独更新应恢复既有挂载。

宿主要求 `sysrunc`、FS、broker，以及启用时的 snapshotter 服务 active。等待 installer `Done.` 和 readiness 标记，核对镜像 digest、imageID 和宿主二进制哈希。不能只凭 Helm `--wait` 成功判为安装完成。

重启共享 FS 前执行 [恢复预检](scripts/check-recovery-preflight.py)，显式传入实际 checkpoint 路径；确认 `problems=[]`、checkpoint 与挂载一致、broker 持有 listener。无法读取活进程 mountinfo、存在未知挂载或无法恢复会话时停止；不能自动卸载未知挂载、迁移 Pod 或绕过检查。需要故障注入时，保留原 Pod 与 FD 基线并验证恢复后读写。

卸载前移除 Sysrunc 注解工作负载；移除共享 snapshotter 前腾空相关普通 Pod。验证原 handler、platform、proxy 和 K3s 模板恢复，普通存活 shim 所需 wrapper 保留。

## 系统容器安全验收

`hostUsers:false` 的强制条件是显式开启 `sysrunc.io/system-container=true`，不是镜像名、进程名或仅配置 FS/rootfs。验收按下表区分，不能把普通 Pod 的可选配置当成系统容器的隔离豁免：

| 场景 | 是否强制 `hostUsers:false` |
| --- | --- |
| `sysrunc.io/system-container=true` | 必须；L0/L1 均检查，不以外层已有用户命名空间代替 |
| 仅 `/proc` 虚拟化：`sysrunc.io/fs=true` | 不强制 |
| 仅 rootfs 持久化 | 不强制 |
| 普通 Pod | 不强制 |

系统容器模式禁止所有应用、init 和临时调试容器使用 `privileged:true`，并禁止 hostPID、hostIPC、hostNetwork。仅 FS/rootfs 不触发这条新增系统容器规则；但 FS 自身仍拒绝 privileged 与 FS 同时启用。systemd、Docker、K3s 的实际启动权限需显式声明并验收，不由 adapter 自动补齐。

RBAC 授权开关 `admission.systemContainer.requireRBAC` 默认 false，允许直接添加合法注解；设为 true 时才检查额外的 `use systemcontainers.sysrunc.io` 权限。验收必须覆盖默认无授权可用、开启后未授权拒绝/授权后通过，以及两种模式下隔离规则均不放宽。

按照[安全约束](references/system-container-security.md)验证显式启用、请求者 RBAC、`hostUsers:false` 和 OCI 映射。分别测试普通 systemd、仅 rootfs、授权系统容器、未授权请求、伪造内部注解和缺失隔离；检查 capabilities、AppArmor、seccomp、OOM 与 `/proc` 限制保持不变。准入失败或实际启动失败不得通过自动增加权限、取消 LSM 或删除用户命名空间绕过。

本次显式安全配置的现场结果与未通过项见[验收记录](references/explicit-security-validation.md)。

## 测试与持久化

1. 运行相关 Go 单元测试、部署 Bats、两套 Chart lint/render。构建镜像时使用项目 Makefile 与 Dockerfile。
2. 按实际能力执行真实 FUSE/CRI 测试：`fs/internal/seccomp` 的 `TestOCIRealFuseIntegration` 及其 testdata 脚本定义 opt-in 环境变量。普通环境跳过不算通过。CRI 子用例需提供 `SYSRUNC_OCI_CRICTL` 和 `SYSRUNC_OCI_CRI_CRUN`，并从含 `testdata/oci_cri_real_fuse.sh` 的目录运行；containerd、ctr、shim 必须在测试 PATH 中。
3. 发布验收镜像后核对远端 digest；以具名测试 release 安装，先测宿主，后测内层。使用 `build-image-to-zpk` skill 发布到 CCR。
4. rootfs 使用 `Always` 策略，在应用 `/root` 写唯一标记；仅重建应用 Pod，保留原 PVC，确认新 UID 读回标记。初始 `sysrunc sidecar oci spec unavailable` 仅在随后重试且最终 Ready 时可忽略。
5. Docker 覆盖镜像拉取、无网络子容器、bridge DNS、外部 HTTP/HTTPS 和发布端口。持久化需重建上层 Pod 后 `--pull=never` 启动原镜像并读回 Docker 数据标记。
6. 观察现有 Pod 与系统组件的稳定窗口，分别说明主动重建、服务重启、异常重启和未覆盖情形。原始结果保存在仓库外，只交付脱敏摘要。

RPC、seccomp 或进程边界有实质改动时执行[性能门槛](references/refactor-performance.md)。空闲负载比较见[同条件对照](references/idle-runtime-matched.md)，其他运行时边界见[gVisor](references/gvisor.md)。
