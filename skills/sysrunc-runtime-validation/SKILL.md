---
name: sysrunc-runtime-validation
description: 验证 OCI adapter 的运行时选择、宿主与内层 K3s 安装、真实 FS、systemd、Docker 和持久化。
---

# Sysrunc 运行时验收

main 合并后的现场结果及未通过项见 [218 main 验收](references/main-218-validation.md)；后续修复及存储扩容边界见 [三个问题复查](references/main-218-followup.md)。

218 内层 shim 代理实验的现场摘要见[内层 shim 代理验收](references/inner-shim-proxy-218-validation.md)。

适用于已合入 OCI adapter 的 `main` 和 `experiment/runtime-agnostic-fs`。先验证宿主 Ubuntu/systemd，再验证独立内层 K3s。只执行本次改动涉及的组合，分别报告源码测试、已发布镜像和实际运行节点的结论。

## 目标与数据

- 在仓库外保存 kubeconfig、目标配置、原始日志、快照、CSV 和运行身份。不得提交节点地址、凭证、本地工作路径或现场资源清单。
- 明确目标集群、namespace、节点、具名工作负载及 PVC。模板使用前选择可用镜像、StorageClass、RuntimeClass 和不冲突的网络 CIDR。
- [目标检查](references/targets.md)核对实际上游运行时；[验收 runner](references/runner.md)支持 smoke、fresh、persistence、full。`fresh` 和 `persistence` 至少观察 30 秒。
- [工作负载](references/workloads.md)覆盖 systemd、Docker 和 TTY；[独立 K3s](references/standalone-k3s.md)覆盖内层安装和持久化。保留本次测试所需 PVC，不能删除后重新创建来获得通过结果。

## RuntimeClass 与 FS

安装器只包装目标 containerd/K3s 的默认 `io.containerd.runc.v2` handler；第三方条目保持原样，不创建 RuntimeClass。FS/rootfs 的实际 Pod 保存原类名与 handler 注解后清空 runtimeClassName；普通 Pod 和控制器模板保留用户选择。分别检查不指定 RuntimeClass、显式 runc、显式 crun。`ociAdapter.upstreamRuntimePath` 只覆盖默认 handler；其余 handler 继承自己的 `options.BinaryName`，缺省时按目标 containerd 进程的 PATH 解析 runc。

核对默认 handler、wrapper 的 `.routes` 和 `.runtime` 文件、原样保留的第三方配置，以及上游版本与哈希。检查 `/run/sysrunc/oci-routes` 中创建时固定的上游，验证 exec/start/delete 在路由表更新后仍保持一致。普通 Pod 不应获得 FS listener。FS Pod 使用 `sysrunc.io/fs=true`，不再注入 `Localhost/sysrunc-fs.json`；按统一系统容器策略核对最终 OCI 权限、PID 1 和 exec 的 `Seccomp: 2`、真实 `sysruncfs` 挂载以及虚拟文件读写。就绪 socket 和 Ready 状态不能单独证明 FS 工作正常。

默认入口改造的实测结果及限制见[默认入口路由验收](references/default-route-validation.md)。

启用 snapshotter 时只修改默认 handler；不兼容专用 snapshotter 的第三方 FS/rootfs 请求拒绝，普通第三方 Pod 保持原配置。无 rootfs 持久化的容器应走内核 overlay/bind；只有持久 rootfs 使用相应 FUSE 路径。按容器 ID 检查，不能用共享 FS 进程存在与否判断。

## 升级、恢复与卸载

独立 K3s 的外层 Pod 保留 `sysrunc.io/fs: "true"`、rootfs 注解和 FS listener，并使用 `hostUsers:false` 隔离物理宿主。验收须检查外层 OCI `ListenerPath`、`Seccomp: 2`、FS 与 rootfs 实际读写及 FS 崩溃恢复。外层 `sysrunc.io/seccomp-scenario` 省略、`normal` 或 `sysinfo-only` 均只通知 `sysinfo`；`mount-sysinfo` 和 `nested` 拒绝。基础 `/proc`、`/sys` 仍由原生 runc 挂载，视图文件经 FUSE 处理。只有明确属于外层的 `sysinfo` 使用现有虚拟化处理；`inner_pod`、`nested_other`、`unknown` 返回 `CONTINUE`。核对真实 OCI 规则、FS 功能、视图缓存命中与负载。内层 Sysrunc 自动使用 FUSE 视图模式：允许 `sysrunc.io/fs=true`，只提供独立 proc/sys 文件视图，不创建内层 seccomp listener，不启动 FD broker，也不自动授予系统容器权限。用户已有 seccomp/AppArmor/capabilities 保持原样；内核继承的外层过滤器无法在内层撤销。验收见[内层视图模式](references/inner-view-only.md)、[独立 K3s](references/standalone-k3s.md)、[218 负载对照](references/mount-sysinfo-218-validation.md)与[218 sysinfo-only 实验](references/sysinfo-only-218-validation.md)。

安装前记录现有工作负载的 UID、Ready、重启数、各 handler、snapshotter 和 broker FD Store。升级时有效 adapter 标签须持续存在；完成后一次更新标签。升级不自动刷新存活 Pod；保留旧 wrapper 和 adapter 标签，新路由使用 dispatch 标签。FS 更新应恢复既有挂载。

宿主要求 `sysrunc`、FS、broker，以及启用时的 snapshotter 服务 active。等待 installer `Done.` 和 readiness 标记，核对镜像 digest、imageID 和宿主二进制哈希。不能只凭 Helm `--wait` 成功判为安装完成。

启用 `installer.shimProxy` 时，另检查独立的 `sysrunc-shim-proxy.service` active、代理 socket 归属独立进程，FS 命令行不再包含 `--shim-proxy`。内层不部署该服务。确认 OCI hook 的宿主身份记录未挂入容器；从旧版升级时验证同 boot 的活容器身份迁移，过期 PID/启动时间不能授权。分别重启代理和 FS，核对另一服务 PID 不变、已有 shim 和内层应用持续存活、新内层 FS Pod 可创建；FS 重启仍必须先通过恢复预检。再停止隔离外层实例，按 PID 与启动时间检查内层进程无残留，恢复后检查原 PVC、视图与资源限制。进程边界变动需执行文末性能门槛，源码测试不能替代现场验收。

`sysinfo` 通知总是按宿主 PID、外层容器 cgroup 与 PID namespace 判断来源：位于其下 `kubepods/.../pod<UID>/<container>` 的请求为 `inner_pod`，同 PID namespace 的其他请求为 `outer`，其余为 `nested_other` 或 `unknown`。只有 `outer` 改写返回值；其他来源由内核执行。在隔离实例为宿主 installer 设置 `seccompOriginMetrics=true` 后，从恢复指标 socket 读取 `sysrunc_fs_seccomp_notification_origin_total`；关闭开关时仍进行处理所需的分类，但不输出来源计数。缓存指标为 `sysrunc_fs_view_cache_hits_total`、`misses_total`、`bypasses_total` 和 `entries`。[218 来源识别验收](references/notification-origin-218-validation.md)记录了 cgroup 布局限制。

外层 `sysinfo` 在进入 proc worker 前实时检查进程是否需要虚拟化；非 `free` 请求直接 `CONTINUE`。不能按 PID 和启动时间长期缓存进程名判断，因为 `exec` 和改名不会改变启动时间。需要虚拟化的内存字段使用内存快照缓存，按容器注册实例、cgroup 路径与 inode、PID namespace 隔离；默认 TTL 为 200 ms，并复用 `--resource-cache-ttl`。并发缺失合并，错误和 `CONTINUE` 结果不缓存，listener 释放时清理对应容器。FUSE 文件视图继续使用 memfd 缓存。验收时同时检查 `sysrunc_fs_sysinfo_passthrough_total`、`sysrunc_fs_sysinfo_worker_requests_total` 和 `sysrunc_fs_sysinfo_cache_{hits_total,misses_total,bypasses_total,entries}`，不能把缓存命中等同于通知消失。可静态编译 `scripts/sysinfo-cache-probe.c`，在同一隔离实例比较固定调用次数的耗时、FS 服务及主进程 CPU、通知槽位等待和视图值。现场对照及已知测试限制见 [218 sysinfo 缓存验收](references/sysinfo-cache-218-validation.md)。

重启共享 FS 前执行 [恢复预检](scripts/check-recovery-preflight.py)，显式传入实际 checkpoint 路径；该脚本默认扫描宿主及活进程 mountinfo，不能只检查宿主挂载路径。确认 `problems=[]`、checkpoint 与挂载一致、broker 持有 listener。无法读取活进程 mountinfo、存在未知挂载或无法恢复会话时停止；不能自动卸载未知挂载、迁移 Pod 或绕过检查。需要故障注入时，保留原 Pod 与 FD 基线并验证恢复后读写。

卸载前移除 Sysrunc 注解工作负载；移除共享 snapshotter 前腾空相关普通 Pod。验证原 handler、platform、proxy 和 K3s 模板恢复，普通存活 shim 所需 wrapper 保留。

## 系统容器安全验收

宿主完整模式的统一注解 `sysrunc.io/fs=true` 同时开启 FS 和系统容器默认权限；内层视图模式不放权。`hostUsers` 可省略或显式设为 true/false，不自动注入或改写。禁止 privileged 和宿主 PID/IPC/network；显式配置用户命名空间时仍校验映射，应用容器要求私有 cgroup namespace。旧 system-container 注解直接拒绝。

| 场景 | 是否强制 `hostUsers:false` |
| --- | --- |
| `sysrunc.io/fs=true`，含 FS + rootfs | 不强制，仍开启系统容器权限 |
| 仅 rootfs 持久化 | 不强制，不放权 |
| 普通 Pod | 不强制，不放权 |

按照[安全约束](references/system-container-security.md)验证 Sysbox 风格的 capabilities、AppArmor、seccomp、挂载转换与 exec。必须检查最终 OCI 和真实进程，不能只看 Pod securityContext。RBAC 开关 `admission.systemContainer.requireRBAC` 默认 false；开启时额外验证请求者的 use 授权，关闭时仍必须通过隔离检查。

统一注解后的现场结果见[统一 FS 验收记录](references/unified-fs-validation.md)。

FS 可选 `hostUsers` 的宿主与内层验收见[可选用户命名空间验收](references/optional-userns-validation.md)，其中记录了无 rootfs 时 Docker 的数据卷要求。

合并前的历史现场结果与未通过项见[验收记录](references/explicit-security-validation.md)。

## 测试与持久化

1. 运行相关 Go 单元测试、`deploy/tests` 下的部署 Bats，以及 `charts/sysrunc` 的 lint 和 host/nested 两种模式渲染（`make chart`）。构建镜像时使用项目 Makefile 与 Dockerfile。
2. 按实际能力执行真实 FUSE/CRI 测试：`fs/internal/seccomp` 的 `TestOCIRealFuseIntegration` 及其 testdata 脚本定义 opt-in 环境变量。普通环境跳过不算通过。CRI 子用例需提供 `SYSRUNC_OCI_CRICTL` 和 `SYSRUNC_OCI_CRI_CRUN`，并从含 `testdata/oci_cri_real_fuse.sh` 的目录运行；containerd、ctr、shim 必须在测试 PATH 中。
3. 发布验收镜像后核对远端 digest；以具名测试 release 安装，先测宿主，后测内层。使用 `build-image-to-zpk` skill 发布到 CCR。
4. rootfs 使用 `Always` 策略，在应用 `/root` 写唯一标记；仅重建应用 Pod，保留原 PVC，确认新 UID 读回标记。Deployment 先缩容到 0，等待旧 Pod 完全退出，再恢复原副本数，避免两个 Docker daemon 同时打开持久化数据库；仅设置 `strategy: Recreate` 不能保证手动删除 Pod 时没有重叠。初始 `sysrunc sidecar oci spec unavailable` 仅在随后重试且最终 Ready 时可忽略。
5. Docker 覆盖镜像拉取、无网络子容器、bridge DNS、外部 HTTP/HTTPS 和发布端口。持久化需重建上层 Pod 后 `--pull=never` 启动原镜像并读回 Docker 数据标记。
6. 观察现有 Pod 与系统组件的稳定窗口，分别说明主动重建、服务重启、异常重启和未覆盖情形。原始结果保存在仓库外，只交付脱敏摘要。
7. 内层 K3s 必验“外层完整 FS + 内层 FUSE 视图”，并保留独立 rootfs 持久化验收。仅 rootfs 用例：使用[内层 rootfs 模板](fixtures/standalone-inner-rootfs.yaml)，内层不设置 FS 注解，默认省略 `hostUsers`。核对生效的 `restrict_oom_score_adj = true`，验证内层普通 Pod、rootfs Pod 启动；在应用 `/root` 写唯一标记，保留 PVC、先停旧 Pod 再重建，要求新 Pod UID、原 PVC UID、原文件内容一致且最终全部容器 Ready，观察至少 30 秒无异常重启。rootfs 不得自动增加系统容器权限；继承外层 `/proc` 视图不能算内层 FS 通过。详细要求及现场结果见[内层仅 rootfs 验收](references/inner-rootfs-validation.md)。

RPC、seccomp 或进程边界有实质改动时执行[性能门槛](references/refactor-performance.md)。空闲负载比较见[同条件对照](references/idle-runtime-matched.md)，其他运行时边界见[gVisor](references/gvisor.md)。

嵌套场景再用[内层特权探针](fixtures/standalone-inner-privileged.yaml)核对 `uid_map`、`gid_map`、capabilities 与命名空间 inode，并与外层宿主的只读基线比较。只在隔离测试集群执行，探针不得写宿主路径。内层 `privileged` 能控制内层 K3s 可见的 hostPath 和命名空间；若最终映射包含物理宿主 UID/GID 0，或 user/mount/PID namespace 与物理宿主相同，应判为隔离失败。
