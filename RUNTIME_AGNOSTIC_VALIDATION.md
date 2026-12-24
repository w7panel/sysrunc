# Unmodified OCI runtime validation

Branch: `experiment/runtime-agnostic-fs`

## 2026-12-24：多 handler OCI adapter 的 218 实测

用户明确授权直接修改 218 测试集群。本轮安装器保留 `default_runtime_name`，代理兼容的 `io.containerd.runc.v2` handler；Pod 省略 RuntimeClass 时使用默认 runc，指定 `runc` 或 `crun` 时使用对应上游。未创建旧 `sysrunc` RuntimeClass，也未加入旧用法兼容层。已有第三方 handler 的专用 snapshotter 保留。

### 最终制品与共享宿主

最终镜像为 `ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:it-218-multihandler-v11-20261224`，远端 manifest digest 为 `sha256:5037cb6560330f5a2fbfdf0648bee3122147c26c08ff2962187af380bfe5d90e`。共享宿主 release 为 `default/w7panel-sysrunc` revision **137**，installer imageID 与远端 digest 一致，日志输出 `Done.`。v11 升级未重启 K3s；13 只受观察的宿主与 K3s 载体 Pod 的 UID、Ready、重启数均未变化。

宿主配置工具、OCI wrapper、FS 的 SHA-256 分别为 `b76c1dcf6c058b063089a151c97231e410312b4e58c491aa6238d543f9fcab5b`、`2fc8a514a08fab5a7fe96ff45f1f09fc8214160aef13f4f849e788a5957087be`、`8117f3953c1938783f2a0d2cd21b50f08d164b3d6f67ee31237a48954b73031e`。默认名仍为 `runc`；runc/crun 的 `BinaryName` 分别为 `/usr/bin/sysrunc-oci-runtime-09a4812966c8`、`/usr/bin/sysrunc-oci-runtime-5459d0c0bfa6`，相邻 `.runtime` 分别指向 K3s 数据目录中的上游 runc 和 `/usr/local/bin/crun-1.30.1`。`sysbox-runc`、`sysbox-runc-lite` 均保留 `snapshotter=sysbox`。见[已加载路由](skills/sysrunc-runtime-validation/data/multihandler-218-20261224/host-shared-install/final-host-routes.json)和[当前 sandbox](skills/sysrunc-runtime-validation/data/multihandler-218-20261224/host-shared-install/final-host-sandboxes.json)。

| 共享宿主检查 | 结果 |
| --- | --- |
| Ubuntu 22.04，无 FS | 默认 runc 与 crun 两只 Pod：systemd `running`、SSH/journald active、cgroup2fs、非恒等 UID map |
| Ubuntu 22.04，启用 FS | 默认 runc、显式 `runc`、显式 `crun` 三只 Pod：同上；真实 `sysruncfs` 设备号与 `/proc/cpuinfo` 匹配，PID 1/exec 均为 `Seccomp: 2` |
| Docker 27.5.1 | 默认 runc/crun 均使用独立 dockerd 和 vfs；拉取 busybox、无网络子容器、外部 DNS/HTTPS、具名 bridge 的容器名解析、HTTP 响应与发布端口通过。busybox 的 HTTPS 请求未验证服务端证书，不作为 TLS 验证结果 |
| rootfs 持久化 | 两个专用 `disk-default` PVC 保留。仅重建应用 Pod 后读回 `HOST_ROOTFS_RUNC_1224`、`HOST_ROOTFS_CRUN_1224`；后续安装与恢复后仍可读回 |
| Sysbox handler | 新建 `sysbox-runc` 和 `sysbox-runc-lite` 两只无 PVC Pod，均 Ready、可 exec 和读取 procfs；只证明基础启动路径 |
| 升级与稳定窗口 | v8→v9 的 10 只已有测试 Pod，UID、Ready、重启数未变化；v9 最终 11 只验收 Pod 在 90 秒窗口内全部 Ready、UID 和重启数不变 |

[应用原始输出](skills/sysrunc-runtime-validation/data/multihandler-218-20261224/host-shared-install/final-host-checks.txt)、[稳定窗口结果](skills/sysrunc-runtime-validation/data/multihandler-218-20261224/host-shared-install/final-host-stability-result.json)、[升级前](skills/sysrunc-runtime-validation/data/multihandler-218-20261224/host-shared-install/v9-upgrade-before.json)和[升级后](skills/sysrunc-runtime-validation/data/multihandler-218-20261224/host-shared-install/v9-upgrade-after.json)保留供复核。显式 `runc` RuntimeClass 是本次测试创建的映射，handler 为已有 `runc`。

12 只原有 Sysbox Pod 的 UID 均保留，原先 Ready 的 Pod 最终仍 Ready；两只原有失败 Pod 仍失败。整个安装与排障期间，一只原有 CrashLoop Pod 和一只 CKM Server 的重启数增长，不能把本轮称为所有既有工作负载无中断。见[原有 Sysbox 对比](skills/sysrunc-runtime-validation/data/multihandler-218-20261224/host-shared-install/final-existing-sysbox.json)。

### 独立内层 K3s

专用 release `default/sysrunc-multihandler-1224` 为 revision **11**，内层 `kube-system/sysrunc` 为 revision **9**，均为 deployed。宿主和内层 installer/admission 的 imageID 均与同一 v11 manifest digest 一致，内层配置工具、wrapper、FS 的哈希与宿主一致。见[最终制品记录](skills/sysrunc-runtime-validation/data/multihandler-218-20261224/host-shared-install/final-artifact.json)和[内层二进制](skills/sysrunc-runtime-validation/data/multihandler-218-20261224/host-shared-install/final-inner-binaries.txt)。外层 Pod 省略 RuntimeClass，复用原 20Gi PVC（UID `c2708b4d-92d4-4bc8-87bb-84d0a811f493`）和 token Secret。

内层默认名称保持 `runc`，默认 runc 与 crun 都使用对应 adapter 和 `snapshotter=sysrunc`，上游分别为内层 `/bin/runc` 和持久目录中的 crun 1.30.1。最终 8 只应用 Pod 包括两只 Ubuntu、两只网络 Docker、两只持久 Docker 和两个 rootfs Deployment；全部 Ready。

- 默认 runc/crun Ubuntu 均为 systemd `running`、SSH/journald active、cgroup2fs，PID 1/exec 均为 `Seccomp: 2`，真实 `sysruncfs` 设备号与应用 `/proc/cpuinfo` 一致。
- Docker 27.5.1 两种运行时均通过镜像拉取、无网络子容器、外部 DNS、具名 bridge 容器名解析、HTTP 服务及发布端口；最终外部 HTTPS 使用 `www.qq.com`，两者均成功。`example.com` 的 HTTP 成功，但其 HTTPS 曾超时；busybox 未验证服务端证书，不能将本项作为 TLS 证书校验通过。
- 两套专用 rootfs PVC 的原标记为 `multihandler-rootfs-runc-20261224`、`multihandler-rootfs-crun-20261224`。v10 的 crun 因错误使用 overlayfs，应用看不到原标记，但原 PVC upperdir 中的文件仍在。v11 修正路由后，只重建该 crun 应用 Pod，即从应用 `/root/marker` 读回原标记；随后再次重建外层 K3s 载体，两种运行时仍读回原标记。
- 两套 Docker 数据 PVC 此前已仅重建各自应用 Pod。最终外层载体重建后，仍读回 `INNER_DOCKER_DATA_RUNC_1224`、`INNER_DOCKER_DATA_CRUN_1224`，并用保留的 busybox 镜像完成 `docker run --pull=never`。PVC 和原标记均未重建。

[内层应用原始输出](skills/sysrunc-runtime-validation/data/multihandler-218-20261224/host-shared-install/final-inner-checks.txt)、[加载路由](skills/sysrunc-runtime-validation/data/multihandler-218-20261224/host-shared-install/final-inner-routes.json)及[最终稳定窗口](skills/sysrunc-runtime-validation/data/multihandler-218-20261224/host-shared-install/final-stability-result.json)保留供复核。

最终 v11 窗口：宿主 11 只验收 Pod 连续 **485 秒**、内层 8 只应用及 5 只系统 Pod 连续 **125 秒**、外层 K3s 载体连续 **125 秒**，全部 Ready，UID 和重启数均不变。宿主 K3s、Sysrunc、FS、broker、snapshotter 均 active；K3s 自 14:34:15 的配置重启后 `NRestarts=0`。本地相关配置工具 Go 测试、36 项 Bats、两个 Chart lint、脚本语法及 `git diff --check` 均通过。

v9/revision 8 的 inner-agent 曾在重启前清除标签，导致两只裸 Ubuntu Pod 的 `NodeAffinity` 失败；已修复并重建这两只无 PVC Pod。为先验证修复而临时更新 installer 镜像，随后触发 Helm SSA 字段归属冲突；已恢复 Helm 管理并直接升级至 deployed，最终内层 Helm controller 安装 Job Completed。Chart 的 `failurePolicy` 已改为 `abort`，避免失败 release 自动卸载重装。此前自动重装尝试被存活工作负载保护钩子拦住，未卸载运行时或删除 PVC；这段过程包含人工恢复，不能作为无人值守升级全程成功的证据。

### 安装中发现并修复的问题

- v6 错误覆盖了 Sysbox handler 的 snapshotter；v7–v10 又过度保留普通 `overlayfs`，导致内层 crun rootfs 绕过持久层。v11 在启用 snapshotter 时接管空值、`overlayfs` 和 `native`，保留 Sysbox 等专用驱动；关闭时恢复源 handler、runtime platform 与 proxy。原 crun 标记仍在 PVC upperdir，未重写或重建标记。
- installer 镜像没有 `cmp`，导致每轮误报路由变化。路由状态改用已有的 `sha256sum` 比较。
- mountinfo 预检遇到一个尚显示 sleeping、但 mount namespace 和 root 已消失的 K3s 进程，内核返回 `EINVAL`。预检只跳过已消失进程、zombie 或已无 mount namespace/root 的进程；其他未知读取错误仍拒绝升级。宿主扫描及后续真实安装通过。
- 宿主安装器与 inner-agent 曾在更新前清空 adapter 节点标签，K3s/kubelet 重启后会以 `NodeAffinity` 拒绝已有 FS Pod。两处均改为保留有效标签，成功后在一次节点更新中发布新路由并移除失效路由；卸载仍清理标签。Bats 覆盖原子标签更新与内层请求重启前保留标签。
- 独立 K3s 的启动模板现在先清理旧 `sysfs.pid`，再启动持久 release 的 broker、FS 和 snapshotter。FS 就绪后自行写 pidfile；提前写 pidfile 曾造成误报“已有进程”并循环重启，已删除该写法。

安装时间线为：revision 132/v6 完成首次共享宿主安装；revision 133/v7 因上述预检失败；revision 134/v8 恢复完成并加载 Sysbox 修复；revision 135/v9 完成宿主标签修复，配置未变、未重启 K3s、未刷新既有 Pod；revision 136/v10 同步内层标签修复；revision 137/v11 修复普通 snapshotter 分流，并避免仅配置工具更新触发 Pod 刷新。迁移期间已移除三个受控 CKM Server 和七个旧 Deployment 模板的 `runtimeClassName: sysrunc`，这些 Deployment 随后 Ready。旧裸 Pod 未批量重建，PVC 未删除；新建验收资源与原受控工作负载分别记录。

宿主不存在 `runc.service`。安装改变 containerd 配置时重启的是 `k3s.service`；原先的标签清空又使部分已有 Pod 在 kubelet 恢复时失败。另有安装前 13:03、13:05、13:46 及安装期间 14:13 的 K3s 状态 1 退出，日志显示 etcd/lease 超时和 leader election 丢失；13:46 时专用 K3s Deployment 仍为 0、候选尚未安装，不能把这些退出全部归为安装导致。根因尚未定位，不能声称整个升级过程无中断。相关历史节选见[宿主日志](skills/sysrunc-runtime-validation/data/multihandler-218-20261224/host-k3s-instability.txt)。

完整集群资源快照已移到本机 `/tmp/sysrunc-218-raw-20261224`，仓库只保留定向清单、精简状态及不含环境变量的验收结果。早期隔离 containerd 的真实 FUSE 验证仍可引用，但不能替代上述共享 Kubernetes 验收。

## 2026-12-23：218 共享宿主升级及 default 人工验收环境

按用户授权升级外层 218 的 `default/w7panel-sysrunc`，Helm revision **131**，Chart **0.1.13**。使用下节同一 v6 候选镜像，installer imageID 为 `sha256:6851a8cb9ce474b905adf55e1c6e0fef386294e2a949524d0e680338e6db3bd9`；五个宿主二进制及运行中 FS 进程哈希匹配，安装完成标记和 `Done.` 已核对。Sysrunc、FS、broker、snapshotter 四项服务均 active。

### 迁移与默认运行时

- 升级前备份资源清单、Helm 值及节点配置，节点备份为 `/root/sysrunc-host-upgrade-1223`。27 只依赖旧默认 adapter 的裸 Pod（含无 FS 的 systemd）和 2 个 Deployment 迁移为显式 `runtimeClassName: sysrunc`；另有 2 只原本显式指定的裸 Pod。安装器刷新后恢复全部 29 只裸 Pod 的原名称及 PVC。
- 依据 `.orig` 对照，仅移除当前模板和生成配置中旧接管标记对应的 `runc.snapshotter`、`pod_annotations`、`options.BinaryName`，保留其余节点配置。有效默认 handler 仍为 `runc`，原生 runc 不再经过 adapter。`crun`、`sysbox-runc`、`sysbox-runc-lite`、`sysrunc-crun` 配置与升级前一致。
- 独立 `sysrunc` handler 使用 `/usr/bin/sysrunc-oci-runtime`。上游按目标 containerd PATH 解析到 K3s 数据目录下的 **runc 1.4.2**；未使用固定 `/usr/local/bin` 或 `/bin` 假设。默认 Pod 的当前 sandbox 无 adapter BinaryName，其余 8 组明确使用 Sysrunc adapter。
- 241 个原有 PVC 的 UID 全部保留。12 只未选择刷新的 crun FS Pod 保持 UID，升级后虚拟文件读取成功。最终 checkpoint 为 89 个容器、89 个挂载路径、`problems=[]`，broker 保留 89 个 listener。

### 保留的外层 default 工作负载

以下均为 Deployment；[可重复使用的清单](skills/sysrunc-runtime-validation/fixtures/manual-host-handler-218.json)标记 `sysrunc-validation=host-1223`。普通、FS、systemd、rootfs 用例设置 `hostUsers:false`；特权和 Docker 用例不设置 userns。

| Deployment | 验收结果 |
| --- | --- |
| `sysrunc-host-plain-1223` | 无 RuntimeClass、原生默认 runc，根目录 overlay、原生 procfs |
| `sysrunc-host-adapter-1223` | 显式 sysrunc，无 FS/rootfs，根目录 overlay、原生 procfs |
| `sysrunc-host-rootfs-false-1223` | 显式关闭 rootfs，根目录 overlay、原生 procfs |
| `sysrunc-host-fs-1223` | 无持久 rootfs，根目录 overlay；有效 sysruncfs 设备号匹配，单核 CPU 视图，PID 1/exec 为 Seccomp 2 |
| `sysrunc-host-privileged-1223` | 特权、无 FS/rootfs，根目录 overlay、原生 procfs |
| `sysrunc-host-systemd-1223` | Ubuntu 22.04 systemd running、失败单元零；journald、SSH、multi-user target active，cgroup2 可写；根目录 overlay |
| `sysrunc-host-rocky-1223` | Rocky Linux 10 同上；使用 sshd，根目录 overlay |
| `sysrunc-host-docker-1223` | Docker 27.5.1、vfs、仅监听 Unix socket；拉取 busybox 并运行 `--network=none` 子容器输出 `NESTED_DOCKER_OK`；根目录 overlay |
| `sysrunc-host-rootfs-1223` | FS 加持久 rootfs；使用同名 2Gi `disk-default` PVC，写入 `/root/handler-marker` 后仅重建 Pod，新 UID 读回 `host-independent-handler-v6-20261223`，PVC UID 不变 |

8 组无持久 rootfs 用例均确认没有对应 upperdir 的 `fuse-overlayfs` 进程；共享节点上其他持久 rootfs 的 FUSE 进程仍保留。所有 FS 用例检查有效挂载、CPU 限额视图及 PID 1/exec seccomp。无类 FS/rootfs admission dry-run 被拒，false 注解被接受且没有补 RuntimeClass。最终 9 组全部 Ready，在 **93 秒**观察窗口内 UID、Ready 和重启数不变。原有独立内层 K3s 的 7 组用例也全部 Ready；外层刷新使内层容器重启一次。

### 升级期间的中断与范围

除应用配置所需的 K3s 重启外，19:30:59 出现 API handler 超时、cloud-controller-manager lease 续约失败，K3s 退出并自动重启一次，19:31:47 恢复。日志证明直接退出原因是 leader election 丢失，尚未定位导致超时的资源瓶颈，不能据此断言与本次批量刷新无关。最终 K3s `NRestarts=1` 未继续增长；adapter 验收 Pod 在恢复期间重启一次，最终稳定窗口无新增重启。此次升级并非零中断。

本轮 Docker 验收覆盖 Unix socket、拉取和无网络子容器，不声称验证 bridge/DNS 或 Docker 数据持久化。全部验收 Deployment/PVC 保留供人工核对。原始证据见 [host-handler-upgrade-218-20261223](skills/sysrunc-runtime-validation/data/host-handler-upgrade-218-20261223/)。下节“共享宿主未升级”描述的是本次迁移之前的隔离验证阶段。

人工查看：

```sh
kubectl --kubeconfig ~/.kube/218.config -n default get deploy,pod,pvc -l sysrunc-validation=host-1223
kubectl --kubeconfig ~/.kube/218.config -n default exec deployment/sysrunc-host-rootfs-1223 -c app -- cat /root/handler-marker
```

## 2026-12-23：独立 handler、宿主与内层验收

本次实现保留源 `runc` 和 `default_runtime_name`，只新增或更新独立 `sysrunc` handler。FS/rootfs 必须显式指定受支持的 RuntimeClass；Pod 和工作负载模板都不再自动补类。旧默认接管开关为 true 时拒绝安装。

路径选择依次使用显式 `ociAdapter.upstreamRuntimePath`、源 `options.BinaryName`、目标 containerd 进程 PATH。`sysrunc-runtime-config` 在节点视图内执行同一 containerd 二进制的 `config dump`，支持 v2/v3/v4 配置，并使用该版本自身的 imports 规则。标准 containerd 完整配置输出会物化导入并移除 imports，原文件备份保留；K3s 仅替换模板中 Sysrunc 的表。目标进程必须与调用者使用同一节点根目录，避免 hostPID 可见的内层 containerd 被误选；存在多个同节点候选时失败，不猜测。普通 containerd 从进程参数读取配置路径，K3s 内置进程 argv 被重写时由安装脚本提供其配置路径。

### 制品与环境

- Chart：`sysrunc 0.1.13`；独立 K3s Chart：`sysrunc-k3s 0.1.5`。
- 候选镜像：`ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:it-218-independent-handler-v6-20261223`。
- manifest digest：`sha256:6851a8cb9ce474b905adf55e1c6e0fef386294e2a949524d0e680338e6db3bd9`。
- 218 外层具名 release：`default/sysrunc-handler-1223`，Deployment/PVC：`sysrunc-handler-1223-k3s`。本次测试关闭面板、cert-manager、Higress，启用内层 Sysrunc；测试环境及 PVC 保留。
- 内层 installer 的 imageID、安装目录的五个二进制及实际运行 FS 进程均与候选镜像匹配，见 [制品](skills/sysrunc-runtime-validation/data/independent-handler-218-20261223/artifact.json)和[安装记录](skills/sysrunc-runtime-validation/data/independent-handler-218-20261223/inner-installation.json)。镜像在工作区提交前构建，嵌入的基础 revision 为 `e0a1858`；以 digest 和二进制哈希标识本次候选。

### 结果

| 检查 | 结果与范围 |
| --- | --- |
| 本地回归 | 全部产品模块及保留库的 Go 测试通过；安装脚本 31 项通过；host/nested Helm 校验通过，两个旧开关在两种安装模式下均拒绝 |
| 宿主默认运行时 | 在 218 宿主私有 mount/PID namespace 启动隔离 containerd，用正式配置工具新增 handler；原生默认 runc 配置保持原语义（空数组和 null 规范化后相等），普通 CRI 容器无 FS 挂载 |
| 宿主 FS/rootfs | 候选镜像对应二进制的 runc、crun 共 48 个 standard/nested-system/rootfs 用例通过；CRI 新建容器分别读取真实 FUSE 成功。见 [宿主原始日志](skills/sysrunc-runtime-validation/data/independent-handler-218-20261223/host-final.txt) |
| 共享宿主保护 | 原默认 runc 仍指向旧 adapter，新工具明确拒绝直接迁移。共享宿主没有升级、没有重启 FS；50 个原有相关 Pod 的 UID/Ready/重启数未变化，服务保持 active |
| 内层默认运行时 | 安装前后有效 `runc` 配置和默认名称完全一致；无 RuntimeClass 的普通 Pod 使用默认 handler，其他具名用例使用 sysrunc。见 [安装前](skills/sysrunc-runtime-validation/data/independent-handler-218-20261223/before.json)、[安装后](skills/sysrunc-runtime-validation/data/independent-handler-218-20261223/after.json)、[sandbox 身份](skills/sysrunc-runtime-validation/data/independent-handler-218-20261223/inner-sandboxes.json) |
| 无 rootfs 分流 | 普通、adapter、FS、特权、systemd 五种用例的根目录均为内核 overlay；FS/systemd 的 cpuinfo 为有效 sysruncfs，设备号匹配，PID 1 与 exec 均为 Seccomp 2；其他三种 cpuinfo 为原生 procfs |
| Admission | 无类的 FS/rootfs Pod 被拒；无类的 FS Deployment 被拒；false 注解允许通过且未补类 |
| rootfs 持久化 | `handler-rootfs` 使用独立 PVC；在 `/root/handler-marker` 写入标记后重建 Deployment Pod，新 UID 读取原标记成功，PVC 未删除 |
| systemd | `handler-systemd` PID 1 为 systemd，状态 running，失败单元为零；journald、SSH、basic/multi-user target 活跃，cgroup2 委派可写 |
| Docker | `handler-docker` 使用显式 sysrunc、privileged、无 FS/rootfs，独立 dockerd 27.5.1、vfs 存储；拉取 busybox 并以 `--network=none` 运行子容器，读取 procfs 且输出 NESTED_DOCKER_OK。仅监听 Unix socket；此项不声称验证 bridge/DNS 或 Docker 数据持久化 |
| 稳定性 | 最终新建的 7 个内层测试 Pod 连续 82 秒保持 UID、Ready 和重启数不变，重启数均为零 |

宿主验证使用隔离 containerd，不能据此宣称共享宿主完整 Helm 升级已通过；旧默认接管仍有存活依赖，正式迁移需单独处理这些工作负载。原始数据集中在 [independent-handler-218-20261223](skills/sysrunc-runtime-validation/data/independent-handler-218-20261223/)。

### 冗余代码清理

基于产品与测试的 `go list -deps -test` 以及全仓引用检查，删除 `ipc/unix/pollServer.go`、tracer 中对应无用字段及无调用的 `SendContainerUpdate` 客户端封装；保留 RPC 协议和服务端。FS 增量构建改为追踪整个 ipc 目录。

删除 `libs/dockerUtils`、`fileMonitor`、`idMap`、`idShiftUtils`、`mount`、`overlayUtils`、`pidmonitor` 的无依赖模块代码，清理 `go.work` 和模块声明；保留许可证及 `mount/OSS_DISCLOSURE.md`。删除 utils 的 env/fs 无调用文件和 slices 中无调用函数，保留 `StringSliceContains`；删除失效的 enumgen 生成指令。仍被 FS 调用的 linuxUtils、协议生成代码和 formatter 未删除。

## Goal and adapter

The target is to use Sysrunc FS with multiple upstream OCI runtimes without
changing runc source. `fs/cmd/sysrunc-oci-runtime` prepares a bundle and
delegates to the binary named by `SYSRUNC_OCI_RUNTIME` or the adjacent
`sysrunc-oci-runtime.runtime` file. The prep tool changes
the OCI spec before the runtime reads it: FUSE device permission, seccomp
notification, rootfs/PVC preparation, nested security settings, and hooks.
The hook registers the container with FS in `prestart`. For OCI `create`, the
wrapper requests FS mounts before returning, so a later `start` sees them.
For detached and foreground OCI `run`, the wrapper executes `create → mount → start`.
Foreground mode acts as a child subreaper, waits for the init process, returns
its exit status, and honors `--keep`. Both tools share
`fs/oci`; neither imports `runc/`.

FS accepts the standard OCI seccomp listener handoff, including crun's exec
listener with `pid:0`. A pidfd watcher unregisters containers on exit without
the private runc deletion callback.

`make build-oci-adapter` builds the three static FS-owned adapter binaries
without building the modified `runc/` runtime. The normal `make build` also
packages them. The Helm value `ociAdapter.upstreamRuntimePath` selects an
absolute upstream runtime path on each node. The host and nested installers
then stage the adapters, write the adjacent `.runtime` selection file, and
configure their CRI handler's `BinaryName` to use the wrapper. An empty value
selects the image's upstream `/usr/bin/sysrunc` on the host or K3s' `/bin/runc`
when nested. An isolated containerd 1.7 CRI handler
passes with both upstream runtimes. Later sections record 218 Kubernetes
checks of the host and nested installer paths.

The real FUSE regression selects runc through `SYSRUNC_OCI_RUNTIME` and crun
through the wrapper's adjacent `.runtime` file. Both selection methods pass
the same full daemon scenarios.

## Real FUSE result, 2026-12-03 to 2026-12-04

Escalated execution on this host exposes a working `/dev/fuse`. The full
`sysrunc-fs` daemon ran in a private mount namespace. An OCI bundle with a
static probe ran through the wrapper with each unmodified runtime:
Debian runc 1.1.15+ds1 (`/usr/sbin/runc`) and an extracted Debian crun 1.21
package. The probe reads FUSE files immediately at startup and again through
`exec` inside the container.

| Runtime | FUSE in container | Virtual file reads | Readonly rootfs |
| --- | --- | --- | --- |
| Upstream runc | 14 `sysruncfs` mounts in `/proc/self/mountinfo`; `statfs` type `0x65735546` | `/proc/cpuinfo`, `/proc/meminfo`, `/proc/sys/kernel/threads-max`, `/sys/devices/system/cpu/online` returned data | All 14 container mount options changed to `ro` |
| Upstream crun | Same 14 mounts and FUSE type | Same four files returned data | Same `ro` result |

Each runtime command used `unshare -m --propagation private`. The daemon log
showed real FUSE requests, registration, init and exec seccomp listeners, and
unregistration after deletion. The previous conclusion that FUSE was
unavailable came from an artificial device node and was wrong.

The first real probe exposed a timing bug: mounting from `prestart` attached
FUSE before the runtime finished rootfs setup, so no FUSE mount appeared in
the container. The wrapper now handles `create` itself:
it waits for the upstream runtime's paused init, asks FS to mount, and only
then returns. A separate `create → start → exec` proof with both runtimes
found a read-only FUSE `/proc/cpuinfo` mount in the paused init's mountinfo
**before** `start`, then read the four virtual files successfully after
`start`. This removes the mount race for the CRI style `create` path.

The automated real FUSE test now covers `create`, detached `run`, and foreground
`run` with both
upstream runtimes, for ordinary FS containers and containers with nested
system security settings. Detached `run` gates startup through `create →
mount → start`; the app reads virtual files immediately and succeeds.
The foreground test first exposed the poststart race on crun: its app exited
with status 10 before the FUSE mount appeared. The gated foreground path now
passes with runc and crun. The test checks immediate FUSE reads, status 42
propagation, `--keep` retention, and default deletion after exit. The wrapper
rejects `--no-subreaper` in foreground FS mode because it must reap init to
return its exit status. A subsequent real FUSE probe verified SIGTERM
forwarding with exit status 143 and cleanup, and `--preserve-fds=1` delivering
an inherited descriptor into init, under both runtimes and security modes.

On 2026-12-04, a real FUSE probe with OCI
`linux.sysctl["net.core.somaxconn"] = "2048"` failed under both upstream
runtimes: the value written by the OCI runtime was not reflected in FS's
virtual `/proc/sys` view. The adapter now sends the OCI sysctl map to FS during
its writable mount phase, before the readonly phase. The probe reads 2048
immediately at startup with both runtimes and both security modes. The
upstream runtime still validates and applies its OCI sysctls; FS then replays
the values into its virtual view. Other sysctl keys remain to be tested.

The foreground console socket probe also passes with both runtimes and both
security modes. It receives a real PTY descriptor over the socket, verifies
stdin, stdout and stderr are terminals inside the container, and reads the
probe's output from the PTY.

The same test also uses a real FS handoff for persistent special directories.
Both runtimes passed rootfs-only and combined FS+rootfs cases with a read-only
rootfs: FS mounted `/var/lib/docker` from a temporary PVC, the app read an
image file copied into it, then wrote a file that the host found in the PVC.
The test deleted each container, recreated it with a new ID and the same PVC,
and verified the new app read the persisted file before writing.
The first version failed because other built-in special mount targets did not
exist in the read-only image. The FS OCI prep now creates each target before
the runtime consumes the spec, rejecting image symlinks along the path.

The initial fixture shared the host network namespace while creating a new
user namespace. In that configuration, `/proc/sys/kernel/*` returned `ENOENT`
and the daemon logged a network `setns` permission error. Adding an OCI
network namespace to the fixture made `/proc/sys/kernel/threads-max` work on
both runtimes. A caller that shares the host network namespace with a new
user namespace still needs a supported policy or an explicit error.

The real probe also exposed a missing creation timestamp: without it, FS
could not produce a valid virtual `/proc/uptime`. The OCI hook now supplies
the registration time to FS. The probe immediately reads `/proc/uptime` and
requires a finite value under 60 seconds in both runtimes.

## Other validation

The opt in `TestOCIRuntimeSeccompListenerIntegration` builds an OCI fixture,
uses the actual FS syscall tracer and standard kernel seccomp FDs, and uses a
minimal RPC server to record mount requests. It runs runc and crun in FS,
nested FS, and rootfs only modes. The fixture verifies registration, mount
request order, init and exec listeners, notification processing, and cleanup.
The mount RPC callback is fake and does not prove FUSE.

The `fs/oci` tests exercise PVC seeding in a temporary CSI shaped directory,
repeated preparation, special directory configuration, nested security
settings, cgroup preparation, and kmsg. Relative OCI `root.path` is resolved
from the bundle. Rootfs only mode does not register FS or install a seccomp
listener; it still requests special mounts through FS. The full daemon test
now proves temporary PVC handoff, special mount I/O, and retention across
container recreation with both runtimes. It does not prove Kubernetes volume
lifecycle or the production snapshotter handoff.

The host installer Bats suite covers opt-in selection, return to the bundled
runtime, invalid paths before stopping the existing service, and same-version
artifact replacement. The nested installer test covers release selection and
repair of a missing `.runtime` file. Both Helm installation modes render the
configured path. `go test -race ./...` in `fs/` and the real FUSE regression
with upstream runc and crun passed after these installer changes.

The real FUSE regression now also starts an isolated containerd 1.7 CRI
service, imports a locally built static image, and configures the `sysrunc`
handler's `BinaryName` to the FS-owned adapter. Through `crictl`, it creates
a Pod sandbox and application container with each upstream runtime, starts the
application, and requires its immediate `/proc/cpuinfo` read to report a real
FUSE mount and content. The same suite separately drives containerd's runc v2
shim through `ctr`. No image registry, modified runc, or fake mount RPC is
involved. The initial CRI attempt hung because the temporary smoke script
launched an older packaged `sysrunc-fs`; using the daemon built from current
source made both runtimes pass. This underscores that runtime and FS builds
must be validated together. The test does not run kubelet, CSI, or the
production snapshotter.

Run focused tests from `fs/`:

```sh
go test ./oci ./seccomp ./cmd/sysrunc-oci-prep ./cmd/sysrunc-oci-hook ./cmd/sysrunc-oci-runtime -count=1
```

Run the **full daemon and real FUSE** regression test from `fs/` as root in a
private mount namespace. It mounts a private tmpfs over `/run/sysrunc` for
its sockets and requires a working `/dev/fuse`:

```sh
SYSRUNC_OCI_FUSE_INTEGRATION=1 \
SYSRUNC_OCI_PRIVATE_MOUNT_NS=1 \
SYSRUNC_OCI_CRICTL=/path/to/crictl \
SYSRUNC_OCI_RUNTIMES='/usr/sbin/runc /path/to/crun' \
unshare -m -p -f --mount-proc --propagation private \
  go test -race -timeout 2m -v ./seccomp \
  -run '^TestOCIRealFuseIntegration$' -count=1
```

Run the opt in listener test in a private mount namespace after stopping the
full daemon, since both use `/run/sysrunc` sockets:

```sh
SYSRUNC_OCI_INTEGRATION=1 \
SYSRUNC_OCI_RUNTIMES='/usr/sbin/runc /path/to/crun' \
unshare -m --propagation private go test -race -v ./seccomp \
  -run TestOCIRuntimeSeccompListenerIntegration -count=1
```

## Work remaining for the final goal

1. Verify further virtual sysctl keys and other mount, sysinfo, and read
   interception paths; define behavior for host network namespace sharing.
2. Validate Kubernetes PVC lifecycle, the production snapshotter handoff, and
   failure recovery. Temporary PVC handoff, special mount I/O, and recreation
   retention now pass with both runtimes.
3. Recheck the opt-in wrapper on the host with crun and investigate the
   systemd FD store barrier delays under heavy Pod recreation. The isolated
   containerd/CRI handler and real FUSE pass with both runtimes; the dedicated
   218 CKM L1 and outer host Kubernetes cases with upstream runc passed.
4. Decide whether foreground `--no-subreaper` needs support for FS
   containers; it currently returns a clear error. Real-FUSE OCI console
   input and resize, plus host Kubernetes `exec -it` input and live resize,
   passed on 218 as recorded below.
5. Repeat installed-host unclean recovery on another node. Broker-backed FS
   SIGKILL and broker SIGKILL with all 35 existing FS Pods passed on 218
   below. An already open disconnected FUSE descriptor still requires its
   process to reopen it after FS recovery.
6. Validate the opt-in `sysrunc.io/seccomp-profile` webhook path on other
   Kubernetes nodes and runtimes. The dedicated 218 CKM L1 runc case passed
   below. This profile uses an allow default and replaces runtime default
   seccomp restrictions.

The experiment proves that the common OCI adapter can register and mount
Sysrunc FS with two upstream runtimes. It is not yet a production replacement
for the current runtime integration.

## 218 dedicated CKM: seccompProfile integration (2026-12-11)

Source commit `65a1ab9` was built locally as
`docker.io/library/sysrunc-seccomp:it-218-65a1ab9` (image ID
`sha256:dbccdc1984cb1467eca550d19e878ce4388d613c138b3c285aaddf5b628e9fe2`)
and imported into the dedicated CKM's inner containerd. This was not a
published image. The host cluster context was `default` at
`https://218.23.2.48:6443`. The dedicated outer Server Pod was
`k3k-console-164315/k3k-ckm-sysrunc-fresh-1125-server-7b6d8cdf4f-pjlgs`,
UID `71ed8a66-f391-459c-9fab-4b1c8b527e91`, with
`runtimeClassName: sysrunc` and `hostUsers: false`. The inner Helm release
was `default/w7panel-sysrunc` revision 83, with installer and admission on
`ghcr.io/w7panel/sysrunc:v0.1.12` before the test. The outer Helm release
was not changed. Existing test PVCs were retained.

The inner installer was temporarily switched to the local image with
`SYSRUNC_OCI_UPSTREAM_RUNTIME=/bin/runc`; admission used the same local
image. The loaded `sysrunc` CRI handler selected
`.../releases/d60eca700a9da1ada7610911df4d86dd160a8202a2806b5367069ec3fd2dd6e9/bin/generic/sysrunc-oci-runtime`,
whose adjacent `.runtime` file contained `/bin/runc`. The upstream K3s
`/bin/runc` was version 1.4.2, SHA256
`a31400938497ed9697be9fec1323acdac4f5fc5340d98ee893fc99c27148c0e3`.
FS generated `/var/lib/kubelet/seccomp/sysrunc-fs.json` with listener path
`/run/sysrunc/sysfs-seccomp.sock` and notify rules for `mount`, `umount2`,
`sysinfo`, `openat`, `openat2`, `statx`, and `getdents64`. The FS state check
`sysrunc-oci-prep --check-fs` passed.

Disposable inner Pod `default/sysrunc-seccomp-218-1211` had both
`sysrunc.io/fs: "true"` and `sysrunc.io/seccomp-profile: "true"`,
`runtimeClassName: sysrunc`, and `restartPolicy: Always`. Admission set its
application container `securityContext.seccompProfile` to
`Localhost/sysrunc-fs.json`; the Pod UID was
`b1cdab6d-e5c6-4b6a-ac99-dc3b62a476e9`. It became Ready with zero
restarts. Its CRI sandbox `46964093bb40e98a04fe4f482ca21d64d5cfa2c947f1744da388c6f9ad309777`
reported `runtimeHandler: sysrunc`. Inside the container, `/proc/self/status`
reported `Seccomp: 2`, `/proc/self/mountinfo` listed `fuse sysruncfs` mounts,
virtual `/proc/cpuinfo`, `/proc/meminfo`, and `/proc/sys/kernel/hostname` were
readable, and local nginx HTTP returned 200. FS logged `getdents64 fast path
served /proc/sys/kernel through seccomp notify` after the container listed
that virtual directory. The new Pod had no PVC and was deleted after testing.

The installer switch restarted inner K3s and briefly interrupted the outer
Server Pod's readiness. The installer logged one snapshotter exit while
restarting; the snapshotter process and socket recovered. Restoring the
original installer triggered another inner K3s restart and existing inner
Pods restarted. The outer Server Pod returned to 2/2 Ready and the existing
Running test Pods returned to Ready. In the existing `sysrunc-l2-rootfs-1125`
Pod, `/root` remained writable and the PVC-backed markers
`rootfs-1125-persist` and `ckm-218-pod-recreate-20261201-unique-6f8c` were
still readable. The original installer and admission
images and bundled `sysrunc` handler path were restored after the test. The
outer Helm release and all existing PVCs remained intact.

## 218 outer node: seccompProfile integration (2026-12-11)

**Fail.** The same locally built image was imported into the outer
`server1` containerd and temporarily used by the host installer and
admission. The host Helm release was `default/w7panel-sysrunc` revision 35,
originally `ghcr.io/w7panel/sysrunc:v0.1.12`. The installer selected the
unchanged K3s runc 1.4.2 at
`/var/lib/rancher/k3s/data/18fd43a317b2366d41914bc17e9effe1cf7af9d12a97fcf5ec8909cb9cc4fdeb/bin/runc`,
SHA256 `d8f59265a83f7c411df82d81e2d073568d6c50c0478a12af9038d3e759b723e3`.
After the host K3s restart, its loaded `sysrunc` handler had
`BinaryName = "/usr/bin/sysrunc-oci-runtime"`; that wrapper had SHA256
`9283adb8f9041df3eeb82e1f962a067bdcbb9ade0ef3878bf3fd46345556738c`
and its adjacent `.runtime` selected the above runc. Host FS generated
`/var/lib/kubelet/seccomp/sysrunc-fs.json` with the expected listener path
and seven notify syscalls.

New outer Pod `default/sysrunc-seccomp-l0-218-1211`, UID
`5f50220e-aea8-48d1-8d1f-6946db368bf4`, used `runtimeClassName:
sysrunc`, `hostUsers: false`, and both FS and seccomp annotations. Admission
injected container level `Localhost/sysrunc-fs.json`. It never became Ready:
the kubelet event was `FailedCreatePodSandBox`, ending with `OCI runtime
create failed: /usr/bin/sysrunc-oci-runtime did not terminate successfully:
exit status 1`. Other newly recreated outer `sysrunc` Pods hit the same
sandbox error. The available kubelet error does not contain the wrapper's
stderr, so the exact internal failure remains undetermined. The host FS
journal also reported `Remove retained seccomp listener: systemd fd store
barrier timed out` while old containers were being removed; its relationship
to the sandbox failure is unproven.

The host installer restarts K3s and deletes existing outer `sysrunc` Pods
during an upgrade, including the dedicated CKM Server Pod. The failed test
Pod was deleted, then installer and admission were returned to
`ghcr.io/w7panel/sysrunc:v0.1.12`, with loaded `BinaryName` restored to
`/usr/bin/sysrunc` and its original SHA256
`81144b253d4958ba483d0b6f42a548c56b503f3b5e6c34e3b020c849779f26`.
The temporary `.runtime` selection and kubelet seccomp profile were removed.
The outer node returned to Ready. The replacement dedicated CKM Server Pod,
`k3k-ckm-sysrunc-fresh-1125-server-7b6d8cdf4f-7bscv`, UID
`e726cfba-7473-47ec-90cc-13c880ea96b9`, became 2/2 Ready; its current
CRI sandbox reported `runtimeHandler: sysrunc`. Its inner Running test Pods
recovered, and the existing rootfs PVC still contained both historical
markers with `/root` writable. Four standalone outer FS/systemd fixture Pods
deleted by the installer were recreated from their checked-in fixture YAMLs
using their existing PVCs, and all became Ready. The paired `/dev/fuse`
checker passed for both `hostUsers: false` and unset modes, with one device
mount and one FUSE `/proc/cpuinfo` mount each. No PVC was deleted.

### Outer host retest with the OCI adapter

The later local image `docker.io/library/sysrunc-seccomp:it-218-host-timeout`
(image ID `sha256:5c4d66a90055f36184a359837a7ba4aa4d99df60fda1363342ffc854009b383c`)
was imported into the outer `server1` containerd, not published. It includes
the nested runtime fixes and a 30-second timeout for systemd FD store calls
and barriers. The installer initially failed when `sysrunc-fs` startup exceeded
its former 5-second D-Bus timeout. A manual `sysrunc-fs` restart restored the
service, and the installer later completed with the new image, logging
`Sysrunc update completed`; the node returned to `sysrunc-runtime=running`.
The installed `sysrunc-fs`, hook, and prep SHA256 hashes matched the local
build: `ed3ac935c3521377ae3c9fd90f5d2e4bd9ca27ddef72801a12ebed76dd2c48d6`,
`9444c0fde8d8cfd6a2faa0690a1f21eee376f5ebe88692c9783225d61e4b9563`,
and `24004ead51bb1ea0eed9facbed57d30cc49c9e19bc08c38fca5dda20bed72daa`.
The loaded `sysrunc` handler selected `/usr/bin/sysrunc-oci-runtime`, whose
`.runtime` file selected the unchanged K3s runc above. The generated kubelet
seccomp profile had listener path `/run/sysrunc/sysfs-seccomp.sock`.

Fresh outer Pod `default/sysrunc-seccomp-l0-host-timeout-218`, UID
`7579751b-ae7d-46b9-819b-206c299450da`, used `runtimeClassName: sysrunc`,
`hostUsers: false`, and both FS and seccomp annotations. Admission injected
`Localhost/sysrunc-fs.json`. Its CRI sandbox
`8bff0dd45fd3c283c4871fa19b2cb99391e0bb1df2fd5a9e711a442b42bac353`
reported `runtimeHandler: sysrunc`. The Pod reached Ready with zero restarts.
Two successive exec checks found `Seccomp: 2`, real `fuse sysruncfs` mounts,
readable virtual `/proc/cpuinfo` and `/proc/sys/kernel/cap_last_cap`, an
independent `/dev/fuse` mount, and working local nginx HTTP. The paired
`check-fuse-device.sh` fixture passed for both `hostUsers: false` and unset,
with exactly one independent `/dev/fuse` and one FUSE `/proc/cpuinfo` mount
per Pod. Initial fixture starts hit `openat2: resource temporarily unavailable`
under host load, then retried and became Ready.

During concurrent Pod recreation, the host FS still logged a 30-second
`systemd fd store barrier timed out` for another container. This is an
unresolved load-sensitive reliability issue; the successful new Pod and
paired FUSE fixtures do not establish that every concurrent start succeeds.

After the host upgrade, the dedicated CKM Server Pod was replaced by
`k3k-ckm-sysrunc-fresh-1125-server-7b6d8cdf4f-m67k8`, UID
`a0cad1ad-070c-4e26-9d52-34c9021e607b`. It reached 2/2 Ready with
`hostUsers: false`, and its outer CRI sandbox reported `runtimeHandler:
sysrunc`. Its inner installer and admission were Ready. The inner
`sysrunc-seccomp-inner-final-1211` Pod was Ready; its sandbox reported
`runtimeHandler: sysrunc`, both loaded `runc` and `sysrunc` handlers used the
OCI adapter with unchanged `/bin/runc`, and an exec found `Seccomp: 2`, a
real `sysruncfs` mount, readable virtual sysctl, and working HTTP. The
existing `sysrunc-l2-rootfs-1125` Pod returned to 2/2 Ready, `/root` remained
writable, both PVC markers (`rootfs-1125-persist` and
`ckm-218-pod-recreate-20261201-unique-6f8c`) were readable, and HTTP
returned 200. The inner workload used the previous local
`it-218-nested-sysfs` build; the host timeout-only rebuild was installed on
the outer node. No PVC was deleted.

### Host FD store confirmation retest (2026-12-11)

A later local host image, `docker.io/library/sysrunc-seccomp:it-218-fdstore-query`
(`sha256:5bc56b5fe694cde2c8998c17d04ea2353390be4356f11e888a6a7b75ac220ef2`),
replaced the systemd FD store barrier with a D-Bus query that verifies the
specific retained descriptor before allowing container startup. It was imported
into the outer node's containerd and installed by the host DaemonSet; it was
not published. The installed `/usr/bin/sysrunc-fs` SHA256 was
`a994ee2165b0fed7c36d505182549fc45533f4c12b848ac5bcc835b230e960fc`,
matching the local build. The installer logged `Sysrunc update completed` and
the node returned to `sysrunc-runtime=running`. The loaded handler used
`/usr/bin/sysrunc-oci-runtime`, and its `.runtime` selected unchanged K3s runc
SHA256 `d8f59265a83f7c411df82d81e2d073568d6c50c0478a12af9038d3e759b723e3`.

Fresh outer Pod `default/sysrunc-seccomp-l0-fdstore-218`, UID
`515a3de2-c4d9-4d31-a0f1-bc1a5519ec38`, was Ready with zero restarts.
Admission injected `Localhost/sysrunc-fs.json`; its matching CRI sandbox
`66a48d1da11ef4b93c050751aa1096cf55e3314c143e1697190bf7b92a6c9248`
reported `runtimeHandler: sysrunc`. Inside the container, `Seccomp: 2`, real
`fuse sysruncfs`, virtual `/proc/sys/kernel/cap_last_cap`, an independent
`/dev/fuse` mount, and nginx HTTP 200 all passed. The paired FUSE fixture
passed in both `hostUsers:false` and unset modes, with exactly one independent
`/dev/fuse` and one FUSE `/proc/cpuinfo` mount each.

The installer recreated the dedicated CKM Server as
`k3k-ckm-sysrunc-fresh-1125-server-7b6d8cdf4f-67ct6`, UID
`06ea597f-3b19-4084-8776-d78fd145e7a0`. It reached 2/2 Ready with
`hostUsers:false`, and its matching outer CRI sandbox reported `sysrunc`.
The inner `sysrunc-seccomp-inner-final-1211` Pod was Ready; its current CRI
sandbox reported `sysrunc`, and the container showed `Seccomp: 2`, real
`sysruncfs`, virtual sysctl, and HTTP 200. The rootfs Pod was 2/2 Ready,
`/root` was writable, both historical PVC marker contents remained readable,
and HTTP returned 200. No PVC was deleted.

The host FS nevertheless logged one `Remove retained seccomp listener:
systemd fd store did not confirm ...: context deadline exceeded` during the
concurrent cleanup of older containers. This cleanup query blocked on systemd
D-Bus despite successful new Pod startup. A follow-up local image,
`it-218-fdstore-cleanup`, sends `FDSTOREREMOVE` without synchronously querying
systemd; added descriptors still require positive D-Bus confirmation. The
follow-up build passed `go test ./seccomp ./cmd/sysrunc-fs -count=1` and
`go test -race ./seccomp -count=1`. Its live host retest is recorded below.

The `it-218-fdstore-cleanup` image ID was
`sha256:78179014e6563855dcdd48377220bebe549e218443bd3bf498e365580f2da513`.
The second host installer completed and restored the node's `running` label;
its installed FS SHA256 `b065a7729e4c0df2ab4c98de3963142424ea46fbc4b8767950c30d6a6647b8e9`
matched the local build. Fresh outer Pod `sysrunc-seccomp-l0-cleanup-218`, UID
`2a0ed618-4c98-420c-b459-fca23a38e7aa`, was Ready with zero restarts and
injected `Localhost/sysrunc-fs.json`. Its current sandbox
`df7adc261cca5e5631f62946274e1b45317b9b6d5e0398eeef023a413e2126d2`
used `sysrunc`; `Seccomp: 2`, FUSE, `/dev/fuse`, virtual sysctl, and HTTP 200
passed. However, host FS logged `Cannot retain seccomp listener ...: systemd
fd store did not confirm ...: context deadline exceeded` for another
concurrently created container. The second image therefore did not close the
busy-host registration failure.

The next candidate, `it-218-fdstore-retry`, keeps the descriptor identity
check but allows up to 90 seconds of D-Bus retries. It also avoids holding
the FD store map mutex while awaiting systemd, so one slow registration does
not serialize all other registrations. Unit and race tests passed. Its live
host result follows.

The `it-218-fdstore-retry` image ID was
`sha256:53c2eaeebb3b062331c9d18d4d708448fba52e25cd80098dcdfc56d99b399dc0`.
The third host installer logged `Sysrunc update completed`, the node returned
to `sysrunc-runtime=running`, and installed `/usr/bin/sysrunc-fs` SHA256
`aceed8c8f12f2c1ae086ff087f490a276c3f834b588b279ebae09714713c2450`
matched the local build. The image was imported into outer containerd and
used by the installer and admission, not published.

Fresh outer Pod `sysrunc-seccomp-l0-retry-218`, UID
`7d23f62b-e3a7-4962-ad9b-1a077c1506b5`, became Ready. Its first container
start hit a host systemd cgroup scope timeout and retried once; this happened
before seccomp listener registration. The running container then passed
`Seccomp: 2`, real `sysruncfs`, independent `/dev/fuse`, virtual
`/proc/sys/kernel/cap_last_cap`, and HTTP 200. A second fresh outer Pod,
`sysrunc-seccomp-l0-retry-stable-218`, UID
`794bb35e-8276-494b-980f-756be502c4e9`, reached Ready with zero restarts.
Admission injected `Localhost/sysrunc-fs.json`, its current CRI sandbox
`faa68607e553deddc67072be9e95f9abc4f13c764e61672613981e0e5dd15f27`
used `sysrunc`, and the same seccomp, FUSE, device, sysctl, and HTTP probes
passed. The paired FUSE fixture passed for both `hostUsers:false` and unset
modes, each with exactly one `/dev/fuse` and one FUSE `/proc/cpuinfo` mount.
No FD store or retained listener error appeared in the host FS journal from
the third service start at 07:42 UTC through the final checks around 07:52 UTC.

The third installer recreated dedicated CKM Server Pod
`k3k-ckm-sysrunc-fresh-1125-server-7b6d8cdf4f-xsk28`, UID
`8fd5497e-07bb-478a-8706-1fc1b83110f9`. It reached 2/2 Ready with
`hostUsers:false`; its matching outer CRI sandbox used `sysrunc`. The inner
seccomp Pod's current sandbox also used `sysrunc`; its container passed
`Seccomp: 2`, real FUSE, virtual sysctl, and HTTP 200. The inner rootfs Pod
was 2/2 Ready, `/root` remained writable, both historical PVC markers were
readable, and HTTP returned 200. No PVC was deleted.

### Same build in the dedicated CKM inner K3s (2026-12-11)

The final `it-218-fdstore-retry` image was also imported into the dedicated
CKM's inner containerd, then selected by its installer DaemonSet and admission
Deployment. The inner installer replaced the release with
`4aeb403f6e60672bdb03a48c1c0f79589fbb9dabcc2f857139d533e326675412`.
Its running `sysrunc-fs` binary had SHA256
`aceed8c8f12f2c1ae086ff087f490a276c3f834b588b279ebae09714713c2450`,
matching the outer host and local build. The loaded inner `sysrunc` handler
points to that release's OCI adapter, whose `.runtime` file selects the
unchanged `/bin/runc` 1.4.2 (SHA256
`a31400938497ed9697be9fec1323acdac4f5fc5340d98ee893fc99c27148c0e3`).

The inner installer initially logged `Sysrunc daemon exited` during K3s and
FS replacement; the CKM Server's `k3s-server` container restarted. The
current Server Pod returned to 2/2 Ready, the installer was 2/2 Running, and
the new FS process, state socket, seccomp listener socket, and snapshotter
socket were present. Its FS log contained no error entries after recovery.
The inner `sysrunc-seccomp-inner-final-1211` Pod returned to 1/1 Ready with
current sandbox attempt 6 using `runtimeHandler: sysrunc`; an exec showed
`Seccomp: 2`, real `sysruncfs`, virtual sysctl, and HTTP 200. The existing
`sysrunc-l2-rootfs-1125` Pod was 2/2 Ready, `/root` remained writable, both
historical PVC markers remained readable, and HTTP returned 200. No PVC was
deleted. Admission tests (`go test ./... -count=1` in `admission/`) and FS
profile and OCI tests (`go test ./cmd/sysrunc-fs ./oci -count=1` in `fs/`)
passed.

## 218 host default-runc systemd and annotated rootfs (2026-12-11)

The host default CRI handler's `runc.options.BinaryName` selected the OCI
adapter, whose `.runtime` file selected the existing unchanged K3s runc. The
four direct-init Oowy Ubuntu 22.04 and Rocky Linux 10 Pods without
`runtimeClassName` passed with both omitted `hostUsers` and `hostUsers: false`.
Each remained Ready, systemd targets were active, cgroup2 was writable, and
the current CRI sandbox reported an empty `runtimeHandler`. Both images also
passed the original cloud-init shell entrypoint with `hostUsers: false`.

The later opt-in default-handler snapshotter and Pod annotation forwarding
allowed both images to pass `sysrunc.io/fs`, localhost seccomp, and a dedicated
PVC-backed `sysrunc.io/rootfs-rw-layer`. The admission webhook injected the
rootfs sidecar and app profile without setting a RuntimeClass. Both images
showed `Seccomp: 2`, real `fuse sysruncfs`, systemd PID 1, active targets, and
an empty CRI handler. `/root` markers survived Pod recreation with new UIDs
and unchanged PVCs. The detailed UIDs, checks, and expected first-start
retries are in `skills/sysrunc-runtime-validation/references/oowy-default-runc.md`.
An ordinary new nginx Pod with no Sysrunc annotations also started through
the same default handler and returned HTTP after the snapshotter change.

These results use locally installed host binaries, a locally compiled
admission binary, and a manually updated K3s containerd template. They do
not validate a packaged installer image or multi-node rollout. Rootfs tests
required `nodeSelector` instead of `nodeName` with the `local-path` PVC's
`WaitForFirstConsumer` binding. One Rocky attempt needed an extra retry after
`openat2: resource temporarily unavailable`; this load-sensitive startup
path remains a reliability risk.

On a later read-only check of 218 K3s logs on the same day, the failure was
still present in the running cluster. At 11:19 UTC, the disposable Rocky Linux
rootfs Pod failed a container start while runc created the projected
ServiceAccount mountpoint: `securejoin.OpenInRoot ... openat2 ... resource
temporarily unavailable` after a 2 ms retry deadline. The same signature
appeared at 12:14 and 12:20 UTC in ordinary `kube-system/helm-install-*` Pods.
The rootfs test Pod eventually recovered, but the evidence now covers new
Pods beyond the annotated Oowy fixtures. The host default handler still uses
the Sysrunc snapshotter. `/proc/self/mountinfo` showed `fuse.fuse-overlayfs`
as `/` in both the unannotated plain nginx test Pod and the annotated Rocky
Linux rootfs Pod. An earlier 07:50 UTC event had the same signature in
`sysrunc-fuse-device-userns`, before the default-handler rootfs test; the
failure therefore predates that test and is not specific to its PVC. A causal
link between that mount and the transient `openat2` errors has not yet been
isolated; keep the default snapshotter opt-in until repeated startup under
load passes without this failure. The 218 node and the Oowy test Pods were
otherwise Ready when inspected; no live configuration was changed by this
read-only check.

### `/var/run` mountpoint retry experiment on 218

The failure was reproduced without starting a container. A static probe in an
existing unannotated nginx Pod whose `/` was `fuse.fuse-overlayfs` called
`openat2` 20,000 times per path with `RESOLVE_IN_ROOT | RESOLVE_NO_MAGICLINKS`.
`/var/run/secrets/kubernetes.io/serviceaccount` returned 28 `EAGAIN` values;
on a second run, `/var/run` returned 19, `/var/run/secrets` 176, and the full
ServiceAccount path 37. `/var`, `/run/secrets/kubernetes.io/serviceaccount`,
and `/etc/passwd` each returned zero. The same full path on an existing
native-overlay Ubuntu test Pod returned zero `EAGAIN` after its missing test
directory was created. Both images have the usual `/var/run` symlink to
`/run`. This reproduces one failure path through that symlink on the FUSE
rootfs; it does not prove FUSE is required for the error or that every
startup failure has the same cause.

`sysrunc-oci-prep` now rewrites OCI mount destinations below `/var/run/` to
`/run/` only when the image rootfs has `/var/run -> /run` (or `../run`) and a
real `/run` directory. The original `/var/run` path remains accessible through
the image symlink. On 218, a locally built prep binary was atomically placed
at `/usr/bin/sysrunc-oci-prep`, with the previous binary preserved at
`/var/lib/sysrunc-default-runc-test-20261211/sysrunc-oci-prep-before-varrun-test`
(old SHA-256 `b1bc05f5bb3b246321c6010ba2d251f2e03bbd974a21980ffcc2e75f2b6075be`).
The initial test build had SHA-256
`b0c1dc89adb5d569ad0f2f2c0f84a23fd6a3dcb0973ce258d8769f6672c7d7bd`;
the final source added a check that `/run` is a real directory and the rebuilt
binary has SHA-256 `080ce6291491f568e51e88289a174282f0b9fcfa30de27ec43086e239b5155bc`.

With the initial test build, an unannotated nginx Pod without RuntimeClass
started Ready with zero restarts, retained access through
`/var/run/secrets/kubernetes.io/serviceaccount`, and showed the actual bind
mount at `/run/secrets/kubernetes.io/serviceaccount`. A five-replica nginx
Deployment on the same handler rolled out to 5/5 Ready, zero restarts, then
was scaled to zero. Both Oowy images using `hostUsers: false`, FS, seccomp,
and independent rootfs PVCs reached 2/2 Ready and retained `/root` markers
after Pod deletion and recreation with new UIDs. Their first app starts had
the expected sidecar-spec retry. The first PVC provisioning also timed out
once at `local-path` before succeeding; Pod deletion took longer than the
30-second grace period and recorded one `FailedKillPod` deadline event before
the old Pods disappeared. These lifecycle delays remain separate reliability
issues to investigate. Systemd remounts `/run`, hiding the ServiceAccount
mount in both new and older Oowy test Pods; this behavior predates the
mount-destination rewrite, so token visibility is not part of the systemd
pass claim. The published installer image has not been validated with this
source change.

The final binary hash was confirmed on the host. A fresh unannotated nginx
Pod created after that replacement reached Ready with zero restarts, mounted
its projected volume at `/run/secrets/kubernetes.io/serviceaccount`, and read
the token namespace through the original `/var/run` path. Its Kubernetes UID
was `fa3cb9f9-ae9c-4710-9bba-196d3f524a2d`, and its current CRI sandbox
reported `runtimeHandler: ""`. The recreated Oowy Pod UIDs were
`ac358649-0281-4967-a753-9aa0d5a6b82d` (Ubuntu) and
`181cb58e-7545-49b7-9f1d-b1a82bdbac13` (Rocky Linux), both with current
CRI sandbox handler `""`. The first UIDs were
`cc800c1c-8be6-48e2-9121-3ca6e47dcd11` and
`be933964-fa41-46e8-a006-74ca1e2d9eb9`, respectively. The three current
Pods remained Ready with unchanged app restarts and start times on a later
read.

At 13:14 UTC, an existing `helm-install-gpu-operator-bxb58` Pod still logged
the same `openat2` mountpoint error. `crictl inspectp` showed its sandbox
used `snapshotter: overlayfs` and `runtimeOptions: {systemd_cgroup: true}`;
its creation timestamp predates the default-handler adapter install. The new
read-only-rootfs Pod using the **same** `rancher/klipper-helm` image used
`snapshotter: sysrunc` and
`runtimeOptions.binary_name: /usr/bin/sysrunc-oci-runtime`. Its live OCI
bundle had the ServiceAccount mount destination `/run/...`, and it became
Ready. The old Pod continues to use the runtime options captured at sandbox
creation, so its later failures do not exercise the new prep binary. They
also show that the `openat2` signature can occur on native overlayfs under
this host's load. Do not attribute subsequent failures to the new default
handler without checking the failing Pod's sandbox runtime options and
snapshotter.

The original Ubuntu business template uses `sysbox/rootfs-rw-layer`.
Sysbox's existing mutating webhook rejects that annotation on a Pod without
its RuntimeClass. A server-side dry run confirmed the denial. Migrating the
Ubuntu template to default runc therefore requires changing the annotation
key to `sysrunc.io/rootfs-rw-layer`; the test above used that key. A local
attempt to translate the old key in Sysrunc admission was removed because
Sysbox admission can reject the Pod before Sysrunc mutates it.

## 218 locally imported installer image and Oowy recheck (2026-12-14)

The current source was built as `docker.io/library/sysrunc-runtime-agnostic:it-218-20261214`
(image ID `sha256:2d0eb8df8b0c8f0dd1768d91a76d06a78a7dda703f504826d56149002f901a59`),
imported into 218 containerd, and used by a temporarily patched installer
DaemonSet and admission Deployment. The image was not pushed. The installer
finished, the host adapter, prep, and admission binaries matched the image,
and the selected upstream remained the existing K3s runc (SHA-256
`d8f59265a83f7c411df82d81e2d073568d6c50c0478a12af9038d3e759b723e3`).

The Ubuntu 22.04 and Rocky Linux 10 disposable Pods were recreated with the
same respective PVCs and new UIDs. Both had `hostUsers: false`, no
RuntimeClass, the injected rootfs sidecar and localhost seccomp profile,
an empty current CRI `runtimeHandler`, and the Sysrunc snapshotter. Each
recovered from one first-start sidecar-spec error and reached 2/2 Ready.
The markers under `/root` survived recreation. A later read confirmed stable
app start time and restart count, systemd PID 1, cgroup2, active targets,
`Seccomp: 2`, a real `sysruncfs` mount, and nonidentity UID mapping. A new
unannotated nginx Pod used the same default handler and snapshotter, served
HTTP, and read its ServiceAccount path. Exact UIDs, marker values, and the
reusable two-image acceptance procedure are in
`skills/sysrunc-runtime-validation/references/oowy-default-runc.md`.

This is a single-node, locally imported image check. Helm release values
still name the prior image, so a Helm upgrade may replace the temporary test
configuration. The dedicated PVCs remain available for further checks.

Four fresh direct-init Pods under that image setup separately passed Ubuntu
22.04 and Rocky Linux 10 with omitted `hostUsers` and `hostUsers: false`.
Each new CRI sandbox reported an empty `runtimeHandler`, the OCI adapter as
`binary_name`, and the Sysrunc snapshotter. PID 1 systemd, writable cgroup2,
both systemd targets, and the expected identity or nonidentity UID map passed.
All four remained Ready after more than 30 seconds with zero restarts and
unchanged app start times. Their UIDs and maps are in the acceptance skill.

The dedicated Rocky Linux rootfs Pod was additionally recreated with the
business Deployment's cloud-init shell command and its existing PVC. The
new UID was `5570b387-339a-4c0c-a844-29f57b3829fb`. After the expected
first sidecar-spec start error, the app retried and reached 2/2 Ready. It
remained stable beyond 30 seconds with systemd, cgroup2, active targets,
`Seccomp: 2`, `sysruncfs`, a nonidentity UID map, and its original `/root`
marker. This closes the difference between the earlier direct-init Rocky
fixture and the user's Deployment entrypoint on the current local image.

The installer test suite later exposed a fresh-template idempotence bug:
the first installation wrote the Sysrunc handler in a different location
from subsequent updates, so an identical second run restarted K3s. The
template generator now writes the base K3s configuration and both first
installation and update append Sysrunc settings through the same path.
Twenty Bats tests pass, including fresh opt-in and bundled-runtime paths
that require no second restart. This source fix was made **after** the image
above was built and has not been installed on 218; the running node already
had a template and did not exercise the fresh-template branch.

A second local image, `docker.io/library/sysrunc-runtime-agnostic:it-218-20261214b`
(image ID `sha256:2e6ab6d9853b0de19af6ad119749ee75bc60d07064f6111af902a909de6234d3`),
was built without pushing. Its installer script passed `bash -n` inside the
image and matched the working tree at SHA-256
`e4568304f63522b848e3b53a86b3d84ec313ad9175039ca782bbbb0ee98cdd99`.
The adapter and prep binaries matched the earlier image. This verifies that
the fix is packaged locally; it has not been imported into or run on 218.
Reinstalling on the current 218 node would exercise the existing-template
path, not the new fresh-template path.

The TAPD seccompProfile requirements were also checked directly on 218.
The host-generated `sysrunc-fs.json` contained the fixed listener path and
seven notify syscalls. API server dry run injected `Localhost/sysrunc-fs.json`
for a Pod without RuntimeClass or `hostUsers`; a Pod already declaring
`RuntimeDefault` seccomp was denied with a conflict. A live no-userns nginx
Pod, UID `c461bbba-90f3-4e33-be9e-93be54057a77`, used the empty default
CRI handler and OCI adapter with Sysrunc snapshotter. It showed `Seccomp: 2`,
real `sysruncfs`, a virtual hostname read, an identity UID map, and working
HTTP. It remained Ready with zero restarts and unchanged start time beyond
30 seconds. The detailed reusable check is in the Oowy acceptance skill.

## 218 sidecar-first admission first-start check (2026-12-14)

The rootfs sidecar had been appended after app containers. Kubelet creates
regular containers in spec order, while the snapshotter needs the sidecar OCI
spec to create the app snapshot. Both Oowy tests previously recorded one
`sysrunc sidecar oci spec unavailable` app start before retrying. Admission
now places the canonical sidecar first while preserving app order. The new
admission binary was packaged in local, unpushed image
`docker.io/library/sysrunc-runtime-agnostic:it-218-20261214c` (image ID
`sha256:8408d293d436dd5298819bea9c520b68661d63d6f16b6830ab129db4bcc84866`),
imported into 218, and used only by the admission Deployment. Its running
binary SHA-256 was `8ec3ac1b81b7484197ebe52777c0833381cd08a5f1301a8db37b8fcf0c347384`.
The host installer and OCI runtime were not replaced.

After a server-side dry run showed `sysrunc-rootfs,oowy-rockylinux`, both
dedicated Oowy Pods were recreated with unchanged PVCs. Ubuntu UID
`6a15372d-3cca-4446-a9b8-3fafc5a2129b` and Rocky UID
`bbbc44af-cd33-49d7-a47c-9d02b9b903bc` each reached 2/2 Ready on the
first app start, with zero restarts and no sidecar-spec failure event for the
new UID. After more than 30 seconds, restart counts and start times remained
unchanged. Both retained their `/root` markers and passed systemd, writable
cgroup2, active targets, seccomp mode 2, `sysruncfs`, and virtual hostname
checks. Current CRI sandboxes had empty runtime handlers, the OCI adapter,
and Sysrunc snapshotter. This two-Pod check supports the ordering fix on 218;
broader startup reliability still needs a published rollout check.

Admission validation was tightened after the ordering change. A rootfs
annotation entry named `sysrunc-rootfs` could previously pass validation and
then be replaced with the canonical pause sidecar; init containers are also
invalid rootfs targets because they start before that regular sidecar. Unit
tests cover both rejections. The updated admission binary was packaged in
local, unpushed image `docker.io/library/sysrunc-runtime-agnostic:it-218-20261214d`
(image ID `sha256:06f202f801325db86e8538eda5430d9b49155c0fd04123e065d7b98b845455f8`)
and the 218 admission Deployment was rolled to it. Its running binary matched
SHA-256 `55f3e03044ab5229f258e7813735beec36dab13f683cdece2e2654544c9a8ed0`.
API server dry run denied the reserved target with a clear error and still
returned `sysrunc-rootfs,oowy-rockylinux` for a valid request. No host
runtime or installer binary was changed for this check.

## 218 hostNetwork virtual sysctl boundary (2026-12-14)

Two disposable FS-enabled, `hostNetwork: true` probes reached Ready without
restarts. They shared node `server1`'s network namespace
`net:[4026531833]` and read `/proc/sys/net/core/somaxconn` as `32768`.
The host value, read with `nsenter -t 1 -n`, was also `32768`; the FS daemon
PID 104869 used that same network namespace. The probes were deleted after
the read check; neither had a PVC.

At this initial read-only check, the write path was **not accepted yet**.
`ProcSysNetCore.Write` calls
`writeCntrData(..., writeMaxIntToFs)` for `somaxconn`. `writeFs` opens the
backing `/proc/sys/net/core/somaxconn` from the FS process and writes when the
requested value exceeds the current backing value. On this installation that
means a larger request may raise the node's network sysctl, regardless of the
requesting Pod's network namespace. No write was performed on 218 to avoid
changing the host value. Any hostNetwork acceptance must define the intended
write semantics and test them in an isolated network namespace or with a
mock backing file before using a live node.

### 218 hostNetwork write guard (2026-12-15)

The FS now rejects writable opens of `/proc/sys/net/*` when the FUSE request
PID shares `/proc/1/ns/net` (or its network namespace cannot be verified).
`writeCntrData` checks the same boundary before opening a backing sysctl.
This prevents the virtual sysctl's backing write from raising a host network
limit. Read-only opens and writes from a distinct Pod network namespace are
allowed. The rejection happens at `Open`, so the caller sees `EPERM` instead
of the FUSE write path's `EIO`.

The local image
`ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:218-20261215-hostnet-sysctl-open`
was imported into 218's containerd, not pushed to CCR. Helm release
`default/w7panel-sysrunc` revision 39 used that image. Its installed and
running `sysrunc-fs` SHA-256 was
`3dfd5068fd296bdad049f26faa119764cb07bd2d9122816e8d4a3c3729937226`.
The installer logged `Done.`; FS recovery completed with 119 attempts and
zero failures. Sysrunc, FS, snapshotter, and K3s were active.

Both disposable probes used AppArmor `Unconfined` to exercise the FS path.
In `default/sysrunc-hostnet-sysctl-unconfined-218`, writing the existing value
`32768` to `/proc/sys/net/core/somaxconn` failed at open with
`Operation not permitted`. In `default/sysrunc-private-net-sysctl-guard-218`,
the same write succeeded and read back `32768`. The value read in the host
network namespace via `nsenter -t 1 -n` remained `32768`. No changed sysctl
value was written on the host.

After recovery, the four Ubuntu 22.04 and Rocky Linux 10 resource probes on
default runc and `sysrunc-crun` stayed Running. Each exposed two processor
entries in `/proc/cpuinfo` and `MemTotal: 3145728 kB` in `/proc/meminfo`.
The dedicated `ckm-sysrunc-crun-k3s-1214` inner K3s node was Ready.

### 218 post-upgrade regression check (2026-12-15)

The same revision 39 image was checked again after the FS recovery scan.
Writing the existing `ip_unprivileged_port_start` value through the
`/proc/sys/net/ipv4` handler returned `Operation not permitted` in the
host-network probe. Its host value stayed `1024`. The private-network probe
wrote its existing value `0` and read back `0`. This covers a second network
sysctl path without raising either namespace's value.

In a roughly 15-second idle sample, app cgroup CPU usage grew by 72,379 µs
for the unbounded Ubuntu rootfs Pod, 71,722 µs for the unbounded Rocky rootfs
Pod, 7,701 µs for the limited Ubuntu probe, and 135,811 µs for the limited
Rocky probe. PID 1 systemd showed 0.0% CPU in all four, and Ubuntu's
`systemd-resolved` was active at 0.0% CPU. There was no one-core busy loop
in this sample. The host FS journal had no error entries after the recovery
window at `06:47:00Z` through this check.

## 218 fresh default-runc FS and seccomp recheck (2026-12-14)

The webhook and FS path were rechecked with a fresh, disposable nginx Pod
`sysrunc-fresh-seccomp-1214-218` (UID
`bfe69fca-bff7-4ab3-9c54-738c93a45d09`). It omitted both
`runtimeClassName` and `hostUsers`, and used `sysrunc.io/fs: "true"` plus
`sysrunc.io/seccomp-profile: "true"`. Server-side dry run injected
`Localhost/sysrunc-fs.json`; its current CRI sandbox reported an empty
`runtimeHandler`, `binary_name=/usr/bin/sysrunc-oci-runtime`, and
`snapshotter=sysrunc`. The live container showed `Seccomp: 2`, a real
`sysruncfs` FUSE mount, an identity UID map, a readable virtual hostname,
and working nginx HTTP. After more than 30 seconds it remained Ready with
zero restarts and unchanged `startedAt` (`2026-12-14T03:51:03Z`). Events
showed only normal pull, create, and start. The Pod had no PVC and was
removed after the check.

## Chart opt-in validation recheck (2026-12-14)

The default-runc Helm value checks previously lived inside the installer
DaemonSet rendering guard. With `installer.enabled=false`, Helm could render
an admission-only release that enabled `defaultRuncSystemd` without an
upstream runtime path. The checks now run even when the installer DaemonSet
is disabled, and require an absolute upstream path. Offline `helm template`
passed for the complete host opt-in and for a valid admission-only render;
it rejected a missing or relative upstream path, a nested-mode opt-in, and
rootfs opt-in without the snapshotter. This is a render check, not a new
node installation.

## 218 incompatible RuntimeClass annotation denial (2026-12-14)

The previous Pod webhook match condition only selected Sysrunc annotations
when `runtimeClassName` was absent. A server-side dry run of a Pod with
`runtimeClassName: sysbox-runc`, `sysrunc.io/fs: "true"`, and
`sysrunc.io/seccomp-profile: "true"` therefore succeeded without injecting
the requested profile. The condition now matches Sysrunc annotations on any
Pod, and the mutator rejects those annotations when an explicit, incompatible
RuntimeClass is present. The admission unit tests cover rejection and leave
an unannotated Pod using another RuntimeClass unchanged.

The admission-only fix was built into local, unpublished image
`docker.io/library/sysrunc-runtime-agnostic:it-218-20261214e` (image ID
`sha256:c44349db2205ef951cffe13eebce7d6e2d0814329ac918ead24b535a2310ffbb`),
imported into 218, and used by the admission Deployment. The running binary
SHA-256 is `81282b6c57fba58b8d2bbf9d47b68b75f2d6233431ea679dc9016d232931ef5c`.
After the new Pod acquired the leader lease and refreshed the webhook
configuration, the same dry run was denied with `Sysrunc annotations require
the sysrunc or default runtime`. A normal no-RuntimeClass FS/seccomp dry run
still injected `Localhost/sysrunc-fs.json`. The existing Ubuntu and Rocky
Linux dedicated rootfs Pods remained 2/2 Ready with zero restarts. The host
installer and OCI runtime were not changed; Helm release values still point
to an older image and could overwrite this locally imported admission image.

## 218 direct Pod system disk annotation denial (2026-12-14)

The Pod webhook also omitted `sysrunc.io/rootfs-disk-*` and
`sysrunc.io/rootfs-specialmounts` from its match condition. Before the fix,
a server-side dry run of a direct Pod with disk size and storage but no claim
name succeeded without a rootfs sidecar. The condition now includes all
three disk annotations and special mounts. A nonempty special mounts value
without an enabled rootfs rw-layer is rejected explicitly. Unit tests cover
both cases.

The admission-only change was built into local, unpublished image
`docker.io/library/sysrunc-runtime-agnostic:it-218-20261214f` (image ID
`sha256:5d1b5e4e043194d595afaf8c4be989d82a1fe03429665378ebbb69ee4020ef3b`),
imported into 218, and used by the admission Deployment. Its running binary
SHA-256 matched the local build:
`f1bb77226a0f3128843941449d8a6c6a807101a1fddfd64231224c79b3fb1679`.
After the webhook
configuration refreshed, the same incomplete disk dry run was denied with
`sysrunc.io/rootfs-disk-volume is required on Pod templates`; a special
mounts-only dry run was denied with `requires an enabled
sysrunc.io/rootfs-rw-layer`. The earlier incompatible RuntimeClass dry run
remained denied, and a normal default-runc FS/seccomp dry run still injected
`Localhost/sysrunc-fs.json`. These were server-side dry runs: no test Pod or
PVC was created. The installer and host runtime were not changed.

The valid direct-Pod path was checked separately. Server-side dry run with
all three system disk annotations generated the PVC volume, a
`rootfs-rw-layer` entry for the app, and a first-position `sysrunc-rootfs`
sidecar. A live nginx Pod `sysrunc-direct-disk-live-1214-218` then used its
own `local-path` claim `sysrunc-direct-disk-1214-218`, with neither
`runtimeClassName` nor `hostUsers` set. Its first UID was
`f9c98c8a-b692-410e-87d0-0196c9cadca9`; it reached 2/2 Ready without a
restart, served HTTP, and wrote `/root/sysrunc-direct-disk-marker`. After
more than 30 seconds it remained Ready with unchanged start times. Only
the named Pod was deleted and recreated with the same bound PVC. New UID
`347afc08-eb18-4e2b-9948-d6c813e21e18` reached 2/2 Ready with zero
restarts, served HTTP, and retained marker `direct-disk-1214-218` after
more than 30 seconds. Both current and prior CRI sandboxes had empty
`runtimeHandler`; the new sandbox used
`binary_name=/usr/bin/sysrunc-oci-runtime` and `snapshotter=sysrunc`.
This tests the rootfs-only system disk path; it does not claim an FS mount
or seccomp listener for that Pod. Keep the test PVC and Pod for inspection.

## 218 Deployment system disk on default runc (2026-12-14)

The workload webhook previously forced `runtimeClassName: sysrunc` whenever
it auto-created a system disk, including when the default OCI adapter and
Sysrunc snapshotter were enabled. A server-side dry run of an annotated
Deployment on 218 reproduced that mismatch. The workload mutator now leaves
the field absent when both default-runc options are enabled; its legacy
path still supplies `sysrunc`. Unit tests cover both paths.

The admission-only fix was built into local, unpublished image
`docker.io/library/sysrunc-runtime-agnostic:it-218-20261214g` (image ID
`sha256:ac7e34f41b9fad604eff3c47ca296208ac23b08a25db29fcbaa80319ad6a52f4`),
imported into 218, and used by the admission Deployment. The running binary
matched the local SHA-256
`b51d7f6cba2466221ae2644aa5f73dc7c524207d76ab0c7e064aa2b120878417`.
The same server-side dry run then kept `runtimeClassName` absent and generated
the rootfs entry; it created no PVC.

A named test Deployment `sysrunc-deployment-disk-1214-218` then caused the
workload webhook to create and bind dedicated PVC
`sysrunc-deployment-disk-pvc-1214-218`. Its first Pod UID was
`fdb2acf9-0197-4215-8799-29285f1d3fc8`; the Pod reached 2/2 Ready with
zero restarts, served nginx HTTP, and wrote
`/root/sysrunc-deployment-disk-marker`. After more than 30 seconds its
start times and restart counts were unchanged. Deleting only that Pod let
the Deployment create a new Pod, UID
`8aa638af-91ce-4586-8bd7-407f4af58c60`. The replacement reached 2/2
Ready with zero restarts, served HTTP, and retained marker
`deployment-disk-1214-218` after more than 30 seconds. Both sandboxes used
an empty `runtimeHandler`; the replacement selected
`binary_name=/usr/bin/sysrunc-oci-runtime` and `snapshotter=sysrunc`.
Keep the test Deployment and PVC for inspection. No host runtime or
installer binary was changed.

## 218 Oowy Deployments with default runc (2026-12-14)

Two dedicated one-replica Deployments exercised the original Oowy images
with their cloud-init shell entrypoints, `hostUsers: false`, no RuntimeClass,
and Pod template FS/seccomp annotations. The workload webhook created
separate `local-path` PVCs, `sysrunc-oowy-ubuntu-disk-218` and
`sysrunc-oowy-rocky-disk-218`, and generated rootfs entries. The Pod webhook
injected `sysrunc-rootfs` first and `Localhost/sysrunc-fs.json` into each
app. Server-side dry runs had kept RuntimeClass absent and created no PVC.

Both first Pods reached 2/2 Ready with zero restarts and remained stable
past 30 seconds. Each had systemd PID 1, writable cgroup2, active
`basic.target` and `multi-user.target`, `Seccomp: 2`, a real `sysruncfs`
mount, a nonidentity UID map, and a readable virtual hostname. Their
current CRI sandboxes had empty `runtimeHandler`,
`binary_name=/usr/bin/sysrunc-oci-runtime`, and `snapshotter=sysrunc`.
The adapter's `.runtime` file selected the existing K3s runc at
`/var/lib/rancher/k3s/data/18fd43a317b2366d41914bc17e9effe1cf7af9d12a97fcf5ec8909cb9cc4fdeb/bin/runc`,
SHA-256 `d8f59265a83f7c411df82d81e2d073568d6c50c0478a12af9038d3e759b723e3`.

| Image | First Pod UID | Recreated Pod UID | Retained `/root` marker |
| --- | --- | --- | --- |
| Ubuntu 22.04 | `2493a2e0-9d37-428c-87d7-07ed030e51da` | `8ca1303d-2ce1-42a1-8485-51f596153947` | `ubuntu-deployment-1214-218` |
| Rocky Linux 10 | `54af27cd-ff5e-4005-9e11-9d5edfd7f082` | `74eb4593-9cc3-44de-baf6-6be47800d701` | `rocky-deployment-1214-218` |

Only the test Pods were deleted; their Deployments created new Pods using
the same respective PVCs. Both replacements reached 2/2 Ready on the first
app start with zero restarts, retained the markers, and passed the same
systemd, seccomp, FUSE, UID map, and CRI assertions. Their start times and
restart counts remained unchanged past 30 seconds; events showed only
normal scheduling, pull, create, and start. Keep these named Deployments
and PVCs for inspection. The admission image remains a local, unpublished
build, so this is a single-node source-build check.

## 218 Oowy Deployments with omitted hostUsers (2026-12-14)

The exact Ubuntu 22.04 and Rocky Linux 10 cloud-init Deployment entrypoints
were repeated with both `hostUsers` and `runtimeClassName` omitted, using
dedicated Deployments `sysrunc-oowy-ubuntu-no-userns-218` and
`sysrunc-oowy-rocky-no-userns-218`. Their distinct `local-path` claims
`sysrunc-oowy-ubuntu-no-userns-disk-218` and
`sysrunc-oowy-rocky-no-userns-disk-218` bound successfully. Server-side dry
runs kept both fields absent and generated the expected rootfs entry using
each new PVC. The live Pod webhook placed `sysrunc-rootfs` first and set
the app's `Localhost/sysrunc-fs.json` profile.

| Image | First UID | Recreated UID | Retained marker | Initial 20-second app CPU |
| --- | --- | --- | --- | ---: |
| Ubuntu 22.04 | `9ba663a1-4997-4c66-9eed-4952f92d7355` | `04540007-6636-4a0b-a6fe-ced9e79eb3eb` | `ubuntu-no-userns-1214` | 17,822 µs |
| Rocky Linux 10 | `e5217eb4-d1a5-4004-ade4-ef763fc5ee06` | `5171cbdc-07ea-4822-9a74-e594245d23bd` | `rocky-no-userns-1214` | 17,980 µs |

Each first Pod reached 2/2 Ready with zero restarts. PID 1 was systemd,
`basic.target` and `multi-user.target` were active, cgroup2's
`init.scope/cgroup.procs` was writable, `Seccomp: 2` and a real `sysruncfs`
mount were present, and the UID map was the identity map
`0 0 4294967295`. Both CPU samples had zero PID 1 CPU ticks. Current
CRI sandboxes matched each Pod UID, had an empty `runtimeHandler`, selected
`binary_name=/usr/bin/sysrunc-oci-runtime`, and used the Sysrunc snapshotter.

Only the named test Pods were deleted. Their Deployments recreated them
with the same respective PVCs; the new UIDs differed, both markers survived,
and the systemd, cgroup, seccomp, FUSE, UID-map, and CRI checks passed again.
Both replacements remained Ready beyond 30 seconds with zero app restarts
and unchanged start times (`05:27:40Z` Ubuntu, `05:28:15Z` Rocky Linux).
After recreation, a further 20-second sample used 22,948 µs (Ubuntu) and
23,174 µs (Rocky Linux) of app-cgroup CPU. Systemd PID 1 gained zero CPU
ticks in both; Ubuntu's `systemd-resolved` also gained zero ticks, and
Rocky Linux's process list showed no busy systemd service.
No PVC or business workload was changed. This remains a single-node
source-build check using the old installed host FS binary.

## 218 systemd CPU investigation (2026-12-14)

TAPD story `1162789787001016458` is reproducible on an older default-runc
rootfs test Pod. `default/oowy-ubuntu-default-runc-rootfs-218` (UID
`53ca12ec-0552-4b69-bdf0-b905b25f40ad`, `hostUsers: false`, no
RuntimeClass) remained Ready, but its `systemd-resolved` process consumed
999 CPU ticks (100 Hz) in 10 seconds. Its container cgroup accumulated
10,004,283 microseconds in the same interval: approximately one full core.
The host process was PID 54557, and its cgroup identified the same Pod UID
and app container `6803503c13c4...`. PID 1 `systemd` itself was idle.

The old Pod's `/proc/sys/kernel/random/boot_id` returned `Transport endpoint
is not connected`. Host `sysrunc-fs` logged `FUSE recovery incomplete` for
that container every second, with `unsupported mount propagation: parent of
/sys/devices/system/cpu/online is shared`. A Sysbox Ubuntu Pod on the same
node also used approximately one full core in `systemd-resolved`, so the
symptom is not exclusive to the default-runc adapter.

Two freshly recreated Oowy Deployment Pods, Ubuntu 22.04 UID
`7475f007-5040-4608-a136-0306d0f3322b` and Rocky Linux 10 UID
`b7ad7fa7-186c-4e15-9127-9c45755c96d4`, were both 2/2 Ready with
zero restarts and retained their dedicated PVC markers. Over 20 seconds,
their app cgroups used 30,635 and 17,314 microseconds respectively;
systemd PID 1 used zero CPU ticks in each. A further 10-second Ubuntu sample
used 8,069 microseconds for the cgroup and zero ticks for
`systemd-resolved`; its `boot_id` remained readable. This is a pass for the
fresh-Pod observation window, **not** a long-running or FS-restart pass.
No PVC was deleted.

Follow-up profiling located the busy loop. A five-second host `perf record`
of the default-runc process (PID 54557) captured 20,038 samples; the main
stack was `epoll_wait -> fuse_file_poll -> __fuse_simple_request`.
`/proc/54557/fd/7` was `/proc/sys/kernel/hostname`, registered in epoll FD
4 for error/hangup events. Opening that hostname in the process's mount
namespace failed with `Transport endpoint is not connected`. A three-second
profile of the Sysbox process (PID 210575) showed the same poll hotspot,
and its own mount namespace had the same hostname read failure. The
disconnected FUSE FD causes repeated epoll error wakeups. Existing FDs
cannot be repaired by remounting a path.

Sysrunc's virtual `fuse.File` now returns `ENOSYS` for FUSE_POLL, so the
kernel uses its regular-file poll mask without recurring FUSE_POLL RPCs.
The generic Bazil fallback remains unchanged for other FUSE files. An
isolated real-FUSE regression on the 218 host used the production
`fuse.File.Poll` method, opened a virtual file, registered
`EPOLLERR|EPOLLHUP`, aborted its FUSE connection, and confirmed epoll did
not report permanent error readiness. The privileged
`TestMountRecoveryPrivileged` passed in 2.61 seconds. `go test ./...` in
`fs/` also passed locally. The source-level and host-kernel regression was
followed by the installed-host check below; long-running behavior after an
FS daemon restart remains untested.

The regression was checked against the previous fallback on the same 218
kernel: with the old `FUSE_POLL` reply, it failed after disconnect with
`count=1 events=[{8 6 0}]` (`EPOLLERR`). With `ENOSYS`, it passed. A static
`sysrunc-fs` binary was rebuilt locally with the scoped change, SHA-256
`59874a5a9b192550ab7ff83e05fa54b052d5412480ce803a48b60289bd94369d`;
it is an unpublished build, not the installed 218 host binary. It replaced
the earlier unscoped candidate at `/tmp/sysrunc-fs-poll-218` on 218, with
matching SHA-256.
The installed `/usr/bin/sysrunc-fs` SHA-256 is
`96897eefa8a739c2ca20b039082c0b76a3d074fc4e6c56f6873804a9789168d3`;
a byte-identical backup was staged at `/tmp/sysrunc-fs-before-poll-218`.
The host service initially remained on the original executable. The
approved live replacement and its consequences are recorded below.

A restart of `systemd-resolved` in the old dedicated Pod failed with
`226/NAMESPACE` because its FUSE mounts were already disconnected. The Pod
was then recreated from its saved original manifest with the same PVC.
The replacement became 2/2 Ready, `systemd-resolved` was active, `boot_id`
was readable, and a ten-second sample used 4,276 microseconds of app-cgroup
CPU with zero `systemd-resolved` CPU ticks. The failing old UID and perf
records remain documented here; no business Pod or PVC was changed.

While the host rollout awaited approval, six existing default-handler
systemd Pods were sampled again for 20 seconds without modifying them:

| Workload | `hostUsers` | App cgroup CPU increase |
| --- | --- | ---: |
| Ubuntu baseline | omitted | 23,641 µs |
| Rocky Linux baseline | omitted | 12,469 µs |
| Ubuntu baseline | `false` | 9,647 µs |
| Rocky Linux baseline | `false` | 14,101 µs |
| Ubuntu annotated Deployment | `false` | 8,737 µs |
| Rocky Linux annotated Deployment | `false` | 13,017 µs |

Their process lists showed PID 1 systemd and no busy systemd service.
This is another idle-window observation with the *old installed FS binary*;
it does not prove behavior after a live FS restart. The two annotated
Deployments remained 1/1 available.

The named dedicated CKM `ckm-sysrunc-fresh-1125` was checked as a possible
isolated live-restart target. Its outer Server Pod
`k3k-ckm-sysrunc-fresh-1125-server-7b6d8cdf4f-h9phh` was 2/2 Ready,
but the inner `w7panel-sysrunc-installer-bmlmq` was only 1/2 Ready and its
`sysrunc-fs` log ended with `FS checkpoint is not a clean same-boot restart;
preserve mounts and recover manually`. Existing inner FS test Pods were
`Unknown`. No checkpoint or inner service was modified; this CKM cannot
currently supply a valid end-to-end FS restart result.

### Approved 218 host FS restart and new-Pod check

With explicit approval, the 218 host `/usr/bin/sysrunc-fs` was atomically
replaced with the locally built binary (SHA-256
`59874a5a9b192550ab7ff83e05fa54b052d5412480ce803a48b60289bd94369d`)
and `sysrunc-fs.service` was restarted at `2026-12-14 05:44:01 UTC`.
The byte-identical old binary remains at `/tmp/sysrunc-fs-before-poll-218`.
The service and node were active/Ready after restart, and the installed hash
matched the candidate. The service repeatedly logged `FUSE recovery
incomplete` for existing sessions, including `unsupported mount propagation:
parent of /sys/devices/system/cpu/online is shared`. Two of the four old
dedicated test Pods returned `Transport endpoint is not connected` for
`/proc/sys/kernel/random/boot_id` despite showing Ready.

Only the four named Oowy **test Pods** were deleted; their Deployments
recreated them with the same PVCs. No PVC or business Pod was deleted.
All four replacements were 2/2 Ready, each container had zero restarts,
`runtimeClassName` remained absent, PID 1 was systemd, both systemd targets
were active, seccomp mode was 2, virtual hostname and `boot_id` were
readable, the `sysruncfs` mount existed, and the previous `/root` markers
were retained. The two `hostUsers: false` Pods had nonidentity UID maps;
the omitted-`hostUsers` Pods had identity maps.

| Image / `hostUsers` | New Pod UID | 20-second app CPU increase |
| --- | --- | ---: |
| Ubuntu 22.04 / `false` | `83b6838e-897b-4330-b91c-1edbd204b731` | 9,112 µs |
| Rocky Linux 10 / `false` | `fad76b49-0417-4f51-9b0f-5d87179fd821` | 10,371 µs |
| Ubuntu 22.04 / omitted | `fb4bb2d6-1800-4cb4-860a-6e9ee0df60f7` | 34,349 µs |
| Rocky Linux 10 / omitted | `55f76c4c-a858-40dd-9bd2-dbae1683a85e` | 10,130 µs |

Thus the four *new* systemd Pods did not show the one-core busy loop in this
short window after a real host FS restart. The old-session recovery defect
is still open. An existing, unmodified Sysbox Pod
`default/oowy-ubuntu-ydcrvtfk-798cbb6b8-6tw2s` still had a busy
`systemd-resolved` (host PID 210575): 541 CPU ticks over five seconds at
100 Hz, approximately one core. This patch cannot repair an already-open
disconnected FUSE FD in that process. No new business Pod failure was
identified from the status comparison, but this restart does **not** pass
existing-session recovery or establish long-running stability.

### 218 default container for rootfs Pods

The two Rocky Linux test Pods were Ready but `kubectl exec POD -- /bin/sh`
failed because Kubernetes selected the first container, `sysrunc-rootfs`.
That pause-image sidecar has no `/bin/sh`; explicit `-c oowy-rockylinux`
worked. The same default-selection problem applied to the two Ubuntu test
Pods. All four live Pods were annotated with
`kubectl.kubernetes.io/default-container` pointing to their app container,
and the four Deployment Pod templates received the same annotation.
The rollouts recreated only these test Pods with their existing PVCs.
Each replacement was 2/2 Ready with zero restarts, retained its `/root`
marker, and accepted `kubectl exec deployment/NAME -- sh -c ...` without
`-c`; virtual `boot_id` reads succeeded. The new UIDs were
`a8e71bf7-41ca-440e-8c83-fb40c18da052` and
`3af9777e-a102-47a7-8ff7-ecd2983ac4c2` for Rocky Linux, and
`ba454c44-8557-4ba1-82f9-8d6e92ee34a1` and
`0cd7ecd1-5065-4033-afb4-9d478cd6ab92` for Ubuntu.

The Pod mutator now sets the default-container annotation to the first app
container when it inserts a rootfs sidecar, while preserving an explicit
selection. Admission tests pass. This source change is not yet installed in
the 218 admission webhook; the four test Deployment templates carry the
live-cluster fix until a future admission image rollout.

### 218 Docker service inside the four Oowy rootfs Pods

The four dedicated Oowy Deployment Pods initially had no `docker` or
`dockerd` binary. Docker was installed **inside these test containers**:
Ubuntu 22.04 used Ubuntu `docker.io` 29.1.3 and Rocky Linux 10 used Docker
CE 29.10.2. No host Docker socket was mounted. Each Pod retained its own
PVC-backed rootfs. On Ubuntu with `hostUsers: false`, `apt-get` could not
create `/var/lib/apt/lists/partial` or a new directory under `/tmp` on the
FUSE rootfs (`File exists` despite the path being absent); putting apt's
list directory on the Pod's `/run` tmpfs allowed installation.

For all four Pods, `systemctl start docker.service` succeeded, `pidof
dockerd` returned a process inside the app, and `docker version` returned
both client and server. The default Docker 29 `overlayfs` snapshotter could
start the service, but a local child image failed at `docker run` with
`failed to mount ... fstype: overlay ... invalid argument` on the outer
FUSE overlay rootfs. Each **test** daemon was then configured with an
independent `/var/lib/docker-vfs` data root, `vfs` storage, the legacy
image store (`containerd-snapshotter: false`), and initially disabled bridge/iptables.
After restart, `docker info` reported `driver=vfs` and that data root.

| Image | `hostUsers` | Docker service | Local `docker run --network none` |
| --- | --- | --- | --- |
| Ubuntu 22.04 | `false` | active, 29.1.3 | `nested-docker-ok` |
| Ubuntu 22.04 | omitted | active, 29.1.3 | `nested-docker-ok` |
| Rocky Linux 10 | `false` | active, 29.10.2 | `nested-docker-ok` |
| Rocky Linux 10 | omitted | active, 29.10.2 | `nested-docker-ok` |

The child image was imported from a minimal local shell and shared
libraries, avoiding an external image registry. Docker Hub's BusyBox pull
timed out, so registry pulls remain untested. All four
Pods stayed 2/2 Ready with zero restarts and readable virtual `boot_id`
after the Docker test. The Docker packages and daemon configuration remain
inside these dedicated test rootfs layers for inspection; no business Pod
or host Docker daemon was changed.

### 218 nested Docker default-bridge networking (2026-12-14)

In the four dedicated Pods above, the test daemons were reconfigured to use
the default bridge and iptables while retaining `data-root=/var/lib/docker-vfs`,
`storage-driver=vfs`, and `containerd-snapshotter=false`. `dockerd --validate`
passed before each restart, `docker.service` returned active, and `docker info`
still reported the independent `vfs` root. Local BusyBox and Bash images were
imported into each daemon, so these checks did not depend on Docker Hub.

| Image | `hostUsers` | Child bridge route | DNS `example.com` via `10.43.0.10` | External HTTP from child |
| --- | --- | --- | --- | --- |
| Ubuntu 22.04 | `false` | `172.17.0.2` via `172.17.0.1` | passed | `archive.ubuntu.com:80`, HTTP 403 |
| Ubuntu 22.04 | omitted | `172.17.0.2` via `172.17.0.1` | passed | `archive.ubuntu.com:80`, HTTP 403 on retry |
| Rocky Linux 10 | `false` | `172.17.0.2` via `172.17.0.1` | passed | `archive.ubuntu.com:80`, HTTP 403 |
| Rocky Linux 10 | omitted | `172.17.0.2` via `172.17.0.1` | passed | `archive.ubuntu.com:80`, HTTP 403 |

The first Ubuntu `hostUsers: false` probe also received HTTP 404 using a
different URL. The first Ubuntu omitted-field request returned HTTP 408; a
subsequent HTTP/1.1 request returned 403. These status lines confirm a remote
HTTP response and working child DNS, TCP, and bridge/NAT paths, but do not
establish access to specific URL content. `1.1.1.1:443` timed out from both
an outer test Pod and a host-network Docker child, so it was excluded as a
network acceptance target. BusyBox `wget` exited 139 in both outer and child
containers, so HTTP was tested with Bash `/dev/tcp` instead. Docker Hub pull
remains unverified. After the probes, all four test Pods remained 2/2 Ready
with zero restarts; each nested Docker service stayed active. No business Pod
or host Docker daemon was changed.

### 218 CCR Nginx pull and child port 80 (2026-12-14)

Each of the same four dedicated Oowy Pods pulled
`ccr.ccs.tencentyun.com/afan-public/nginx:latest` through its **own** Docker
daemon. All pulls completed with registry digest
`sha256:29cf9892ca1103e0b8c97db86f819fac1d9457b176bc77dd4f18ed2da4dd159f`.
Each daemon then started a named `sysrunc-nginx-netcheck` child on its default
bridge with `-p 18080:80`; all four remained running at `172.17.0.2`, with
`0.0.0.0:18080->80/tcp` published in `docker ps`.

| Image | `hostUsers` | `curl` path to child port 80 | Result |
| --- | --- | --- | --- |
| Ubuntu 22.04 | `false` | local `curl` → Kubernetes port-forward → outer Pod `18080` → child `80` | HTTP 200 |
| Ubuntu 22.04 | omitted | local `curl` → Kubernetes port-forward → outer Pod `18080` → child `80` | HTTP 200 |
| Rocky Linux 10 | `false` | outer Pod `curl http://172.17.0.2:80/` and `curl http://127.0.0.1:18080/` | HTTP 200 for both |
| Rocky Linux 10 | omitted | outer Pod `curl http://172.17.0.2:80/` and `curl http://127.0.0.1:18080/` | HTTP 200 for both |

The Ubuntu outer images have no `curl` binary, so their HTTP checks used a
temporary Kubernetes port-forward and local `curl`; both port-forwards were
stopped afterward. This verifies CCR pull, child startup, port 80 response,
and published-port routing. All four outer Pods remained 2/2 Ready with zero
restarts. The named Nginx children were running at the time of this check;
they later exited normally when their test Docker daemons were restarted for
the crun comparison below.

### 218 alternate Docker child OCI runtime: crun (2026-12-14)

The same four dedicated Oowy Pods were tested with crun as their **nested
Docker child runtime**. Docker registered `crun` alongside its existing
runc runtime; the daemon retained the `vfs` data root, default bridge, and
legacy image store. `dockerd --validate` passed before each restart. Rocky
Linux 10 installed distribution crun 1.30.1 at `/usr/bin/crun` (SHA-256
`d0bab5276d4e214109aa6563533c463778b931b68eeb99d0da56bc8ba39e7e9c`).
Ubuntu 22.04's distribution crun 0.17 failed Docker's OCI create with
`unknown version specified` in both user namespace modes. The official
upstream static crun 1.30.1 asset was therefore used in those two test Pods
at `/usr/local/bin/crun-1.30.1`; its SHA-256
`86d1e6a0e76945975d3aebfab39cbc6a26eea15f1c3fc66b6776d19e5dc346a0`
matched the upstream release `CHECKSUMS` file.

All four daemons then started the same locally pulled CCR Nginx image with
`docker run --runtime crun -p 18081:80`. Each named
`sysrunc-nginx-crun-check` had `HostConfig.Runtime=crun`, remained running,
and published `18081->80/tcp`. From inside each outer Pod, `curl` to the
child's inspected bridge address `172.17.0.2:80` and to
`127.0.0.1:18081` both returned HTTP 200. The Docker services stayed active;
all four outer Pods remained 2/2 Ready with zero restarts, a real `sysruncfs`
mount, and `Seccomp: 2`. Separately, local probe images launched with
`--runtime crun` resolved `example.com` through `10.43.0.10` in all four
Pods and received HTTP status lines from `archive.ubuntu.com:80` (HTTP 200
in Ubuntu `hostUsers: false` and Rocky omitted-field; HTTP 403 in the other
two). The crun Nginx children remain for inspection.

This verifies an alternate OCI runtime **inside** the FS-enabled Oowy Pods.
Their outer Kubernetes sandboxes still use the default handler's adapter with
K3s runc; this result is not a host CRI crun validation.

## 218 outer Kubernetes with crun (2026-12-14)

The 218 host was given a **separate test handler** without changing the
existing default `runc` handler. Official static crun 1.30.1 was installed at
`/usr/local/bin/crun-1.30.1`, SHA-256
`86d1e6a0e76945975d3aebfab39cbc6a26eea15f1c3fc66b6776d19e5dc346a0`.
A byte-identical copy of the installed OCI adapter was staged as
`/usr/bin/sysrunc-oci-runtime-crun`, SHA-256
`c3ea0783035a5e649c901e1ff9f80266ae3e997c50900db837730da5a822338b`,
with its adjacent `.runtime` file selecting the static crun. A node-local
`config-v3.toml.d/99-sysrunc-crun-test.toml` adds direct `crun` and adapter
`sysrunc-crun` handlers; the latter forwards Sysrunc annotations and uses
the Sysrunc snapshotter. Containerd `config dump` parsed the drop-in, K3s
was restarted once to load it, `crictl info` listed both handlers, and the
node returned Ready. RuntimeClass `sysrunc-crun` was created for the test;
the pre-existing `crun` RuntimeClass used the new direct handler.

The admission mutator now recognizes the explicit `sysrunc-crun` class for
FS, seccomp, and rootfs annotations; its workload mutator accepts the same
class for generated system disks. `go test ./admission/...` passed. A local,
unpublished admission image
`docker.io/library/sysrunc-runtime-agnostic:it-218-crun-admission` (image ID
`sha256:0bb2c17429309c507ff70d4970a81b720a4d25b73308073b936ff8b31fc3706a`)
was imported into 218 and used only by the admission Deployment. Its running
binary SHA-256 `a5aa0ca30344be7165e038f9d30ba08435cd78ef0539a53a309492e6167e6a3a`
matched the local build. The installer image and host FS/snapshotter binaries
were not changed.

Direct Nginx Pod `sysrunc-crun-direct-nginx-218` had current UID
`b4556749-0099-4f14-ad1b-dc1987ec3670`, sandbox handler `crun`, binary
`/usr/local/bin/crun-1.30.1`, and overlayfs snapshotter. Adapter Nginx Pod
`sysrunc-crun-adapter-nginx-218` had current UID
`8c261189-3c23-4b05-ac0f-3722f7ef0a42`, handler `sysrunc-crun`, binary
`/usr/bin/sysrunc-oci-runtime-crun`, and Sysrunc snapshotter. Both returned
HTTP 200 on port 80 and remained Ready with zero restarts. A separate
FS-enabled Nginx Pod, UID `bb463d3e-7080-4e6f-ae3e-6c963557681b`, used
the adapter handler, injected `Localhost/sysrunc-fs.json`, showed `Seccomp: 2`
and a real `fuse sysruncfs` mount, read virtual hostname, and served HTTP 200.

Four outer Oowy Pods then used the adapter handler, `sysrunc.io/fs: "true"`,
the injected seccomp profile, and their real cloud-init-to-systemd command:

| Image | `hostUsers` | Current Pod UID | UID mapping |
| --- | --- | --- | --- |
| Ubuntu 22.04 | omitted | `a0e7a867-59cb-468a-a3b0-fecb0036929a` | identity |
| Ubuntu 22.04 | `false` | `1b87b35f-7cfe-45f5-80db-9148bfc2d936` | `0 2387017728 65536` |
| Rocky Linux 10 | omitted | `fa05cdc3-9c72-4302-9215-c4e473bddf51` | identity |
| Rocky Linux 10 | `false` | `0287dbb5-466d-4d5d-ae76-f2a231ce2461` | `0 2877489152 65536` |

Each current CRI sandbox reported handler `sysrunc-crun`; PID 1 was systemd,
cgroup2 was writable, `basic.target` and `multi-user.target` were active,
`Seccomp: 2` and a real `sysruncfs` mount were present, and the virtual
hostname read succeeded. All four remained 1/1 Ready with zero restarts.
Docker was installed in the two `hostUsers: false` Oowy Pods. Each daemon
started with its own `vfs` data root and default bridge, pulled CCR Nginx
digest `sha256:29cf9892ca1103e0b8c97db86f819fac1d9457b176bc77dd4f18ed2da4dd159f`,
and ran a child using its normal Docker runc. From both outer crun Pods,
`curl` to the child's `172.17.0.2:80` and published `127.0.0.1:18080`
returned HTTP 200. This confirms Docker inside a Kubernetes Pod whose
**outer** sandbox uses crun; it does not claim Docker's child used crun.
In the Ubuntu `hostUsers: false` Pod, `systemctl show docker` reported
`ActiveState=active`, `SubState=running`, `MainPID=2794`, and
`FragmentPath=/lib/systemd/system/docker.service`; `ps` showed PID 1 as
`/sbin/init` and PID 2794 as `/usr/bin/dockerd -H fd://
--containerd=/run/containerd/containerd.sock` with parent PID 1. Thus this
Docker daemon was started and managed by the Pod's systemd service.

A separate `hostUsers: false` Nginx rootfs Pod used a dedicated 1 GiB
`local-path` PVC. The local-path provisioner's helper Pod stalled pulling
`rancher/mirrored-library-busybox:1.37.0`, so only this test PVC was bound to
a dedicated static local PV at
`/var/lib/rancher/k3s/storage/sysrunc-crun-rootfs-nginx-218`; the stalled
helper Pod was removed. The rootfs Pod reached 2/2 Ready, used the adapter
handler, had FUSE and seccomp mode 2, served HTTP 200, and wrote
`crun-rootfs-218-20261214` under `/root`. Recreating only the Pod with the
same PVC changed its UID from `7822d02a-9e69-418d-b452-51523e0a11a3` to
`4ab6f162-85d7-439b-b4b9-981b77336fdb`; the new Pod read the marker and
remained 2/2 Ready with zero restarts. The PVC and static PV remain for review.

This is a single-node, locally staged crun and admission-image check. The
node-local handler drop-in and RuntimeClass are not yet installed by Helm;
the admission Deployment image is a local test tag and can be overwritten by
a later Helm upgrade. The original four default-runc Oowy test Pods remained
2/2 Ready with zero restarts after the K3s reload.

### Outer `sysrunc-crun` Docker, `hostUsers` omitted (2026-12-15)

The two remaining dedicated outer crun Oowy probes had no Docker package;
this was an untested combination, not a post-upgrade Docker failure. Docker
was installed only inside `default/sysrunc-crun-oowy-ubuntu-no-userns-218`
(Ubuntu `docker.io` 29.1.3) and
`default/sysrunc-crun-oowy-rocky-no-userns-218` (Rocky Docker CE 29.10.2).
Both were configured with an independent `/var/lib/docker-vfs` data root,
`vfs` storage driver, and the legacy image store. `dockerd --validate`
passed before starting each systemd `docker.service`.

Their unchanged Pod UIDs were `a0e7a867-59cb-468a-a3b0-fecb0036929a`
and `fa05cdc3-9c72-4302-9215-c4e473bddf51`. Current host CRI sandboxes
were `SANDBOX_READY` with handler `sysrunc-crun`; `hostUsers` was omitted.
Both Pods had 14 `sysruncfs` mounts and `Seccomp: 2`. Docker was active with
local `dockerd` MainPIDs 3182 and 2377, respectively.

Each daemon pulled
`ccr.ccs.tencentyun.com/afan-public/nginx:latest` at registry digest
`sha256:29cf9892ca1103e0b8c97db86f819fac1d9457b176bc77dd4f18ed2da4dd159f`
and started its own Nginx child on bridge IP `172.17.0.2`, publishing
`18080:80`. The outer Pod's request to `127.0.0.1:18080` returned HTTP 200
(Python `urllib` on Ubuntu, `curl` on Rocky). Inside both Nginx children,
cluster DNS `10.43.0.10` resolved `example.com` and a direct HTTP request
to that host returned 200. Both outer Pods remained Running with zero
restarts. The Docker child runtime was `runc`; the **outer** Kubernetes
sandbox used `sysrunc-crun`. These no-PVC Pod package installations will be
lost if the Pods are recreated.

## 218 dedicated CKM inner Ubuntu Docker follow-up (2026-12-14)

The outer dedicated CKM Server Pod
`k3k-console-164315/k3k-ckm-sysrunc-fresh-1125-server-7b6d8cdf4f-h9phh`
(UID `d73cede3-6d96-4c13-9381-bb64df57af1d`) was 2/2 Ready with
`runtimeClassName: sysrunc` and `hostUsers: false`. Its inner K3s node was
Ready, but the inner installer Pod `w7panel-sysrunc-installer-bmlmq` was 1/2
Ready and old inner FS workload Pods were `Unknown`. The inner CRI `sysrunc`
handler selected the OCI adapter and Sysrunc snapshotter; the default `runc`
handler selected the same adapter with overlayfs.

A new inner Ubuntu 26.04 Pod using `runtimeClassName: sysrunc` never got a
sandbox: kubelet repeatedly timed out dialing
`/run/sysrunc/sysrunc-snapshotter.sock`. The socket was absent from
`/run/sysrunc`, and `/var/log/sysrunc-fs.log` ended with the fatal message
`FS checkpoint is not a clean same-boot restart; preserve mounts and recover
manually`. The installer log repeatedly reported `Sysrunc daemon exited`.
This confirms the existing inner FS recovery fault blocks this runtime path
before systemd or Docker can start.

For comparison, the same Ubuntu image with the inner default handler could
create a sandbox, but `/sbin/init` exited 255. With `tty: true`, its previous
container log showed `Failed to mount tmpfs ... on /run ... Operation not
permitted`, followed by `Failed to mount API filesystems` and `Exiting PID
1`. A separate default-handler attempt with `hostUsers: false` failed even
earlier: containerd could not create the network namespace because
`fork/exec /proc/self/exe: operation not permitted`. Inner application Pods
should omit that second user namespace as the validation skill specifies.

**CKM inner Docker acceptance remains failed/not run:** no inner Ubuntu
systemd Pod became Ready, so `docker.service`, image pull, bridge networking,
and HTTP 80 were not tested. Four uniquely named no-PVC probe Pods were
removed after collecting their UIDs, events, and logs; existing CKM workloads
and PVCs were not changed. The inner FS checkpoint and mounts were preserved
for a separate recovery investigation.

### 218 old CKM checkpoint recovery (2026-12-15)

The dedicated CKM above retained `/run/sysrunc/fs-restart.json` across a
Server recreation. Its boot ID differed from the current K3s boot namespace;
the two recorded processes had exited. The previous broker recovery path
rejected the checkpoint during parsing, before its stale-process check could
run. The fix parses this case only through the FD broker path and discards it
only when every recorded process is gone and the broker retained no listeners.
Ordinary restart parsing still rejects a different-boot checkpoint with
containers. The FUSE root cleanup still rejects nonempty or mounted paths.

The local, unpushed image
`ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:218-20261215-ckm-stale-checkpoint`
was imported into the old CKM's inner containerd and selected by its installer
DaemonSet. Its image ID was
`sha256:44872c536f2fea3a4bcc1486f70e6330d13e3dea9a7d6c27a7ba5d27aa9ca98f`.
The installed FS file SHA-256 was
`bc1a25658b77f9c6431f326b488a6e9019bf9531971af574dae7410324195de9`,
matching the local build. The current outer Server Pod was
`k3k-console-164315/k3k-ckm-sysrunc-fresh-1125-server-7b6d8cdf4f-gjdcd`
and returned to 2/2 Ready; the inner installer was 2/2 Running. FS logged
`discarding FS checkpoint from a previous K3s boot namespace` and then
`Listening on /run/sysrunc/sysfs.sock`; the snapshotter socket also existed.

Fresh inner Pod `default/sysrunc-ckm-stale-recovery-fs-218`, UID
`c11669c5-7b4e-4d51-a495-f30ed7d1e137`, became 1/1 Ready with zero
restarts. Its current CRI sandbox `f89e7a7117682` was `SANDBOX_READY`, with
`runtimeHandler: sysrunc`, the installed `sysrunc-oci-runtime` binary, and
snapshotter `sysrunc`. Inside it, `/proc/cpuinfo` and `/proc/meminfo` were
readable through `sysruncfs`, and `Seccomp: 2`. A BusyBox HTTP request from
the CKM Server to `10.52.0.59:80` returned the Nginx page. An existing FS
Pod also read `/proc/cpuinfo` through `sysruncfs` after the upgrade. This
closes the stale-checkpoint FS startup regression for the local build. Inner
Ubuntu systemd and Docker acceptance from the section above was not rerun;
the locally imported image is not a published artifact. The DaemonSet image
was changed directly for this test, without a Helm release upgrade.

## 218 fresh CKM K3s validation (2026-12-14)

To separate the prior CKM's damaged inner FS state from a fresh K3s boot, a
new `w7panel-ckm` `Ckm` CR named
`k3k-console-164315/ckm-sysrunc-crun-k3s-1214` was created with its own
20 GiB `local-path` system PVC `disk-4ir8m`. Its initial
`spec.runtimeClass: sysrunc-crun` did not work: the `w7panel-ckm` controller
only recognizes the literal `sysrunc` class when adding
`sysrunc.io/rootfs-rw-layer` to the K3s Deployment. Without that annotation,
K3s exited with `can not mkdir /var/lib/rancher/k3s/server: permission
denied`. The CR was changed to `spec.runtimeClass: sysrunc`; the name remains
the initially chosen test name. This check therefore does **not** establish
that a CKM Server can run under the outer `sysrunc-crun` handler.

With the supported `sysrunc` class, the controller injected the rootfs layer
and the Server Pod became 2/2 Ready with `hostUsers: false`. Its initial UID
was `425ee0a8-6434-4e4f-988b-0f02dae5a464`; the matching host CRI sandbox
reported `runtimeHandler: sysrunc`. The inner K3s v1.35.6+k3s1 node became
Ready, with CoreDNS, metrics-server, and local-path provisioner all 1/1
Running. An inner CCR Nginx Pod became 1/1 Ready with zero initial restarts,
returned HTTP 200 on localhost, and was reachable through its inner
`10.53.10.8:80` Service. The inner CRI sandbox for the PVC Nginx Pod used
the default handler (`runtimeHandler: ""`); no inner Sysrunc handler was
installed in this new CKM.

The inner `ckm-k3s-pvc-1214` claim bound to
`pvc-e2ccd8ea-7b42-4c73-bbca-862ea0da3b09`. A marker
`ckm-k3s-pvc-1214-ok` written under `/data` survived recreation of its Nginx
Pod: UID changed from `25a3e470-e512-4cc2-a1ea-2d8bb0df8825` to
`f8fecb85-9943-4e8a-a77e-a227fc874889`. Then only the new CKM Server Pod
was recreated on the same system PVC. Its UID changed to
`fc0a8904-8e74-4d3b-94a9-3d50a7516a56`; it returned to 2/2 Ready with
zero container restarts, and the CR reported `ready` / inner cluster `Ready`.
The inner node and all five Pods returned Ready, the Service still served the
Nginx page, and the inner PVC marker remained readable. Both system and
inner test PVCs were retained for review. This establishes fresh CKM K3s
boot, scheduling, networking, storage, and recovery after Server Pod
replacement under the outer `sysrunc` handler. Inner Sysrunc and Docker
were not installed or tested in this CKM.

## 218 K3s Server with injected writable rootfs and outer crun (2026-12-14)

The `w7panel-ckm` controller currently removes a manually added rootfs
annotation from its Deployment when `spec.runtimeClass` is `sysrunc-crun`.
To isolate whether the runtime can start K3s once the annotation is present,
an independent test Pod `k3k-console-164315/sysrunc-crun-k3s-rootfs-218` was
created with `runtimeClassName: sysrunc-crun`, `hostUsers: false`, and
`sysrunc.io/rootfs-rw-layer` for its `k3s-server` container. Its `system-rootfs`
volume uses a dedicated 5 GiB `local-path` PVC
`sysrunc-crun-k3s-rootfs-218`, with layer path `rootfs` and
`persistentSpecialMounts: true`. The Pod runs the same
`rancher/k3s:v1.35.6-k3s1` image as the dedicated CKM Server.

The Pod UID `0da0145a-9bb9-4ace-a0f4-ae5b67549922` became 2/2 Ready with
zero restarts. The host CRI sandbox was `SANDBOX_READY` and reported
`runtimeHandler: sysrunc-crun`. K3s started its API server, scheduler,
containerd, and Flannel; its inner node `sysrunc-crun-k3s-rootfs-218` was
Ready. Creating `/root` and writing
`/root/sysrunc-crun-k3s-rootfs-marker` succeeded, and
`/var/lib/rancher/k3s/server` was present. After importing cached pause and
CoreDNS images from the separate CKM test Pod, inner CoreDNS became 1/1
Running. An inner `ccr.ccs.tencentyun.com/afan-public/nginx:latest` Pod became
1/1 Running with zero restarts; requesting its `10.63.79.82:80` Service from
the K3s container returned the Nginx welcome page.

The inner local-path provisioner and metrics-server were still in
`ImagePullBackOff` because pulls from Docker Hub timed out. This does not
affect the observed K3s startup and Nginx networking result, but inner PVC
provisioning and full system-component readiness were not established in this
independent Pod. The Pod and rootfs PVC were retained for inspection. This
check does **not** prove that a `w7panel-ckm` CR using `sysrunc-crun` works
without changing its controller's runtime-class recognition and annotation
generation.

### Inner K3s service and system component follow-up (2026-12-15)

After the outer K3s test Pod had restarted, the replacement inner Nginx Pod
UID `725878db-6850-470e-8149-d046397ad4ec` was 1/1 Ready with zero
restarts. A request from the outer K3s container to the inner Service IP
`10.63.79.82:80` returned the Nginx welcome page. Its outer container uses
the outer cluster's DNS, so the inner Service name did not resolve there;
inside the inner Nginx Pod, CoreDNS resolved
`nginx-crun-rootfs-218.default.svc.cluster.local` to `10.63.79.82` and a
request to that name returned HTTP 200.

Docker Hub access timed out for the two missing inner system images. The
same tags were available from `registry.cdn.w7.cc`, so only this independent
test cluster's `local-path-provisioner` and `metrics-server` Deployment images
were set to that registry. The local-path helper's BusyBox image was pulled
from the same registry and tagged under its original Docker Hub name in the
inner containerd image store. CoreDNS, local-path provisioner, and
metrics-server then all showed 1/1 Available; `kubectl top node` returned
164m CPU and 781Mi memory for the inner node.

A new inner `local-path` PVC `default/sysrunc-inner-storage-218` bound to a
64 MiB PV. Pod `default/sysrunc-inner-storage-218` wrote
`sysrunc-218-storage-ok` to its mounted volume. After deleting and recreating
only that Pod, the new Pod UID `63b939de-4a66-473b-b885-e4933d66ff0e`
became Ready and read the same marker; the PVC was kept. The outer
`sysrunc-crun-k3s-rootfs-218` remained 2/2 Running and the host FS service
remained active. The mirror image edits and containerd tag are test-cluster
state, not a durable K3s registry configuration. The separate CKM controller
annotation gap was still unresolved at this point.

### CKM CR with outer `sysrunc-crun` (2026-12-15)

The CKM controller's literal-`sysrunc` check was broadened to recognize
`sysrunc-*` OCI adapter RuntimeClasses in an isolated `w7panel-ckm` checkout.
The corresponding API, Deployment generation, and pinned reconciliation tests
passed. A test image
`ccr.ccs.tencentyun.com/afan-public/w7panel-ckm:218-20261215-sysrunc-crun-adapter`
(digest `sha256:65d0ef5e6fc23f6a0afcddfa697838be4bb0e15eca95e151165a6dd910d94f59`)
was installed on 218's `default/w7panel-ckm` Deployment; its new Pod held
the `w7panel-ckm.leader.w7panel-ckm` lease.

Only the dedicated `k3k-console-164315/ckm-sysrunc-crun-k3s-1214` CR was
switched from `sysrunc` to `sysrunc-crun`. The CKM-managed Deployment retained
`sysrunc.io/rootfs-rw-layer`, set `K3S_SNAPSHOTTER=native`, and created
Server Pod UID `83c13bb6-95d9-474e-870a-1c2e1bf98841`. It became 2/2
Ready with zero restarts and `hostUsers: false`; the host CRI sandbox was
`SANDBOX_READY` with runtime handler `sysrunc-crun`. The CR reported
`ready/Ready`, its inner K3s node was Ready, and CoreDNS, local-path
provisioner, and metrics-server were each 1/1 Available. The original inner
PVC marker `ckm-k3s-pvc-1214-ok` survived the Server replacement, and the
inner `10.53.10.8:80` Nginx Service returned the welcome page. This closes
the CKM controller annotation gap noted above for the tested adapter class.
The controller image is a 218 test tag, not a released CKM version.

## 218 Oowy `/proc` CPU and memory view (2026-12-14)

Four new, named Oowy systemd Pods were created on `server1`: Ubuntu 22.04 and
Rocky Linux 10 under both the default runc handler and `sysrunc-crun`. Each
used `hostUsers: false`, `sysrunc.io/fs: "true"`, the Sysrunc seccomp profile,
and limits of 2 CPUs and 3 GiB memory. These were FS-only probes; they did
not request a rootfs layer or PVC. The current host CRI sandboxes confirmed an
empty runtime handler for the default pair and `sysrunc-crun` for the crun
pair. All four Pods remained 1/1 Ready with zero restarts after at least one
minute.

| Image | Handler | Pod suffix | `/proc/cpuinfo` processors | `/proc/stat` CPU rows | `/proc/meminfo` MemTotal |
| --- | --- | --- | ---: | ---: | ---: |
| Ubuntu 22.04 | default runc | `oowy-ubuntu-proc-resource-218` | 2 | 2 | 3,145,728 kB |
| Rocky Linux 10 | default runc | `oowy-rockylinux-proc-resource-218` | 2 | 2 | 3,145,728 kB |
| Ubuntu 22.04 | `sysrunc-crun` | `oowy-ubuntu-crun-proc-resource-218` | 2 | 2 | 3,145,728 kB |
| Rocky Linux 10 | `sysrunc-crun` | `oowy-rockylinux-crun-proc-resource-218` | 2 | 2 | 3,145,728 kB |

Each fresh Pod had `sysruncfs` mounts for all three `/proc` files,
`cpu.max=200000 100000`, and `memory.max=3221225472`; `MemTotal` equals the
3 GiB limit. `getconf _NPROCESSORS_ONLN` returned 2 and `free -m` showed
3072 MiB. However, `nproc` returned 72 and `/proc/self/status` showed
`Cpus_allowed_list: 0-71`: process affinity still exposes the host CPU set,
although the CPU quota and the virtual `/proc` view report 2 CPUs.

Existing, older FS mounts did not all pass this check. The Rocky Linux
business Pod `default/oowy-rockylinux-fidlvfwa-7cf48d5cdb-8q482`, whose
limits are also 2 CPUs and 3 GiB, returned `Transport endpoint is not
connected` for `/proc/cpuinfo`, `/proc/meminfo`, and `/proc/stat`. The older
dedicated Ubuntu and Rocky rootfs Pods also returned that error for
`/proc/cpuinfo`. The running `sysrunc-fs` service logged repeated
`FUSE recovery incomplete` errors, including `unsupported mount propagation:
parent of /sys/devices/system/cpu/online is shared` and a failed detach of
`/proc/cpuinfo`. Thus the fresh resource rendering passed, but recovery of
existing FUSE mounts remains a separate failure. The business Pods were left
untouched; all four new test Pods remain for inspection.

### 218 FUSE recovery follow-up (2026-12-15)

The failed reads above were reproduced before changing the node binary. The
installed `sysrunc-fs` was active, but recovery repeatedly failed with
`detach disconnected mount /proc/cpuinfo: no such file or directory`. Its
mount helper ran in the host PID namespace after entering a container mount
namespace, where the container's `/proc/self/fd` did not resolve the helper's
host PID. The helper now pins the host procfs FD directory before namespace
entry. An isolated host-PID-helper/child-PID-target regression test reproduced
that lookup failure and passed with the pinned directory.

The next live check exposed shared `/proc` and `/sys` parents in systemd
service mount namespaces, followed by nested, disconnected FUSE children.
Recovery now changes only shared parents under `/proc` or `/sys` to slave in
the target namespace, repairs safe leaf FUSE mounts first, then rescans and
repairs their parents. Other shared parents and unsupported child propagation
remain rejected. The FUSE worker preserves the unsupported-error type across
its IPC response, and the recovery runner retries a bounded number of times
when a pass made partial progress.
The recovered `systemd-resolved` namespace now has private `/proc` and `/sys`
parents; later mount events from their former shared peer groups will not
propagate into that namespace. This is the scoped tradeoff used to keep
replacement mounts from propagating outward.

`go test ./...` in `fs/` passed. The privileged recovery integration test,
including a disconnected FUSE file bind-mounted over `/proc/meminfo`, a shared
`/proc` parent, and nested FUSE mounts, passed locally and on 218's host
namespace. The separate cross-PID-namespace regression and pinned-FD detach
test also passed on 218. The final locally built static `sysrunc-fs` binary,
SHA-256 `22dc06f06f155046ef962baf860cdea480ab84cf490ba2bffefdf4fe99afac85`,
was staged only on 218 and the service restarted at `2026-12-15T04:26:34Z`;
the original node binary, SHA-256
`59874a5a9b192550ab7ff83e05fa54b052d5412480ce803a48b60289bd94369d`,
was backed up as `/usr/bin/sysrunc-fs.backup-20261215-procfd`.

After the restart, the pre-existing Rocky business Pod retained UID
`4044a90a-1762-40be-ad1f-1028169f06da` and its app start time
`2026-12-14T02:37:48Z`; it read 2 processors, 2 `/proc/stat` CPU rows, and
`MemTotal: 3145728 kB`. The old dedicated Ubuntu and Rocky rootfs Pods also
read their `/proc` files again without recreation. The original
`systemd-resolved` process PID 3843960 in a shared child mount namespace
remained alive and read `/proc/cpuinfo`, `/proc/meminfo`, and `/proc/stat`
after layered recovery. All four resource-limit test Pods stayed Ready with
zero restarts and retained their 2 CPU / 3 GiB virtual `/proc` values across
the FS restart. No `FUSE recovery incomplete` entry appeared after
`04:27:00Z` in the checked journal window. `nproc` and CPU affinity still
expose 72 host CPUs; this change addresses FUSE recovery, not CPU affinity.
This is a manually staged single-node source build, not a published installer
or Helm rollout. An installer reconciliation could replace the binary.

### 218 Ubuntu/Rocky resource view recheck (2026-12-15)

The four 2 CPU / 3 GiB Oowy probes above remained Ready with zero restarts.
Ubuntu 22.04 and Rocky Linux 10 under both default runc and `sysrunc-crun`
again reported two `/proc/cpuinfo` processors, two `/proc/stat` CPU rows,
`/sys/devices/system/cpu/online=0-1`, `MemTotal: 3145728 kB`,
`cpu.max=200000 100000`, and `memory.max=3221225472`. `/proc/loadavg` and
`/proc/pressure/cpu` were readable and cgroup scoped. `nproc` and
`Cpus_allowed_list` still showed the host's 72 CPUs, so affinity based CPU
discovery remains a separate gap. The two existing writable-rootfs probes
without CPU or memory limits showed 72 CPUs and 63457612 kB, consistent with
their unbounded cgroups.

One default-runc Ubuntu probe initially exposed 34 host device rows through
`/proc/diskstats` even though the file was FUSE mounted. Its cgroup `io.stat`
existed but was empty; the renderer incorrectly fell back to host diskstats.
The renderer now treats an empty `io.stat` as a valid empty cgroup view.
`go test ./...` passed in `fs/`. The corrected static `sysrunc-fs`, SHA-256
`8c20b92fd0395eb944e4e1176a0a0e707adebee5ea7ecd9d0cb3ac3a90dae8e0`,
was staged on 218 and the service restarted. Its predecessor remains at
`/usr/bin/sysrunc-fs.backup-20261215-diskstats`. After recovery completed,
the Ubuntu probe had zero diskstats rows for zero `io.stat` rows; Rocky and
the two crun probes had two scoped device rows each. All four again read two
processors and 3 GiB, as did the pre-existing Rocky business Pod. Immediately
after the FS restart, three probes briefly returned disconnected FUSE reads
while mount recovery ran; a subsequent read succeeded without Pod restarts.

### 218 virtual `/proc/stat` boot time (2026-12-15)

The resource probes' `/proc/stat` CPU lines and `/proc/uptime` were scoped to
the container, but `btime` still came from the host. Before the fix, Ubuntu
and Rocky reported host boot time `1797011076` while their virtual uptime was
about 63,956 seconds. `/proc/stat` now renders `btime` from the container
creation time when that time is available, leaving the host value only as a
fallback. The `fs/` `go test ./...` suite passed, including both boot-time
paths.

Static `sysrunc-fs` SHA-256
`52bf4d76dc8f968e1d2b2d3c5f856a541726b61aa933c5335c1b0150fb42f388`
was staged on 218; the prior binary is retained at
`/usr/bin/sysrunc-fs.backup-20261215-btime`. After service restart and mount
recovery, Ubuntu 22.04 and Rocky Linux 10 under default runc and
`sysrunc-crun` each showed `date +%s - btime` within one second of
`/proc/uptime`, two CPUs, and `MemTotal: 3145728 kB`. The four Pods remained
Ready with zero restarts, the FS service was active, and its error journal
had no entries from `04:46:00Z` through the check at `04:48:25Z`.
`nproc` still reflects the host CPU affinity and needs a separate decision.

### 218 dynamic CPU and memory accounting (2026-12-15)

The default-runc Ubuntu and `sysrunc-crun` Rocky resource probes were each
given a two-second `yes` CPU load. Ubuntu's cgroup `cpu.stat` usage rose by
2,008,292 µs and its virtual `/proc/stat` busy time rose by 201 ticks; Rocky
rose by 2,022,693 µs and 202 ticks. With 100 ticks per CPU second, both
virtual CPU views tracked the cgroup usage closely.

A temporary 16 MiB `/dev/shm` file raised Ubuntu `memory.current` from
31,674,368 to 50,339,840 bytes while `/proc/meminfo` MemFree fell from
3,113,656 to 3,096,780 kB. Rocky rose from 46,952,448 to 64,364,544 bytes
while MemFree fell from 3,099,180 to 3,081,944 kB. After removing the file,
both readings moved back toward their baseline. The temporary files and CPU
load processes were cleaned up.

The same probes still exposed host values for `/proc/stat` `processes` and
`procs_running`: Ubuntu showed about 399.7 million cumulative processes and
17 runnable tasks while its scoped `/proc/loadavg` showed `0/1`. The former
requires cumulative namespace fork accounting; the existing current-task
sampler cannot supply that value accurately. These non-CPU `/proc/stat`
fields remain an explicit virtualization gap rather than being replaced with
current task counts under a cumulative field name.

### 218 outer Ubuntu/Rocky `/proc` live recheck (2026-12-15)

At 13:24 HKT, the two writable-rootfs Oowy workloads under default runc,
`default/sysrunc-oowy-ubuntu-default-218-5656794c6f-j5jpp` and
`default/sysrunc-oowy-rocky-default-218-6f6df4768d-cjgcf`, remained 2/2
Running. Neither app container has a CPU or memory limit: both read
`cpu.max=max 100000`, `memory.max=max`, 72 `/proc/cpuinfo` processors, 72
`/proc/stat` CPU rows, `/sys/devices/system/cpu/online=0-71`, and
`MemTotal: 63457612 kB`. This matches the host node's Kubernetes capacity
of 72 CPUs and 63457612 KiB memory; an unbounded workload is expected to
see the node capacity. Both app containers had 14 `sysruncfs` mounts.

For a bounded comparison, the Ubuntu 22.04 and Rocky Linux 10 resource
probes under both default runc and `sysrunc-crun` remained 1/1 Running. Each
still had `hostUsers: false` and a 2 CPU / 3 GiB limit. All four read two
processors, two `/proc/stat` CPU rows, `online=0-1`,
`MemTotal: 3145728 kB`, `cpu.max=200000 100000`, and
`memory.max=3221225472`, with 14 `sysruncfs` mounts. Each virtual
`/proc/stat` boot time agreed with virtual `/proc/uptime` at the checked
second. The incomplete fields persisted: `nproc=72` and
`Cpus_allowed_list: 0-71`, while `/proc/stat` `processes` was about
402 million and `procs_running` was 11–17 despite a scoped
`/proc/loadavg` value of `0/1`. Thus CPU quota and memory views passed,
but CPU affinity and those process counters are not fully virtualized.

### 218 scoped `/proc/stat` task states (2026-12-15)

The FS renderer now samples tasks belonging to the caller's cgroup and PID
namespace and writes their current `R` and `D` counts to `/proc/stat` as
`procs_running` and `procs_blocked`. It preserves the distinct `R+D` count
used by `/proc/loadavg`. A unit test covers all three task states and rejects
a task in another PID namespace. `go test ./...` in `fs/` and `make build`
passed. The locally built static FS binary, SHA-256
`b248e7f9dd6de687cd8df10e84ecbd7b8ef95a7991077ff8499137d3075e3da8`,
was staged only on 218. The prior binary is backed up at
`/usr/bin/sysrunc-fs.backup-20261215-procstat`.

After the service restart, the four limited Ubuntu/Rocky Pods under default
runc and `sysrunc-crun` recovered their FUSE reads without Pod restarts.
Their idle `procs_running` and `procs_blocked` values were both zero; a
one-second `yes` load in default-runc Ubuntu and crun Rocky raised each
`procs_running` value to one, then the load was cleaned up. Both still read
two CPUs and `MemTotal: 3145728 kB`. The pre-existing Rocky business Pod and
two unbounded writable-rootfs Pods also read `/proc/stat`, `/proc/cpuinfo`,
and `/proc/meminfo` after recovery. The dedicated CKM's inner K3s node was
Ready, and the FS journal had no errors after the recovery window. Three
limited Pods briefly saw disconnected FUSE reads during the restart itself;
subsequent reads recovered without Pod recreation.

The cumulative `/proc/stat` `processes` field still carries the host value:
the cgroup task sampler cannot determine all prior forks. `nproc` and
`/proc/self/status` still report the host affinity of 72 CPUs. Neither gap
is closed by the current task-state change. This is a manually staged
single-node source build, not a published installer or Helm rollout.

### Cumulative fork counter feasibility check (2026-12-15)

The bounded Ubuntu probe was checked for a possible replacement for the host
`/proc/stat processes` value. `/proc/sys/kernel/ns_last_pid` did not advance
within a shell invocation even after a new child with a higher namespace PID
started and one second passed (child PID 2550; reads both returned 2542).
Moreover, the last allocated PID is not a cumulative fork counter after PID
reuse or wrap. Neither that sysctl nor the current cgroup task count can
correctly replace `processes`; the host counter remains an explicit gap.

A local test installer image was built from this commit as
`ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:218-20261215-procstat-d434d0b`
(image ID `sha256:4cc5be7605d794792430ab86dc2b6b19f7d3c8ce93d3ccc6167b0dfba936f6fd`).
Its packaged `sysrunc-fs` hash matches the binary staged on 218. The image
has not been pushed to CCR. A chart render with explicit
`ociAdapter.upstreamRuntimePath`, `defaultRuncSystemd: true`,
`defaultRuncRootfs: true`, admission, and snapshotter values kept the current
default-handler settings; a Helm upgrade using only the release's stored
values would omit these settings. The installer compares all packaged binary
hashes and would run its host installation path, including service changes,
on a full image rollout.

### 218 local installer rollout and resource recheck (2026-12-15)

With approval for the 218 test upgrade, the image above was imported into
the node's K3s containerd `k8s.io` namespace and installed in the
`default/w7panel-sysrunc` Helm release at revision 36. The image remains
local to the test node; it has not been pushed to CCR. The new installer Pod
`w7panel-sysrunc-installer-rjm9m` used image ID
`sha256:4cc5be7605d794792430ab86dc2b6b19f7d3c8ce93d3ccc6167b0dfba936f6fd`,
completed without restarts, and reported that the K3s containerd config was
unchanged, so a K3s restart was unnecessary. The host
`/usr/bin/sysrunc-fs` SHA-256 was
`b248e7f9dd6de687cd8df10e84ecbd7b8ef95a7991077ff8499137d3075e3da8`.
Host `sysrunc-fs`, `sysrunc-snapshotter`, `sysrunc`, and `k3s` services were
all active; the admission Pod was Ready with zero restarts. The default
`sysrunc` handler still selected `/usr/bin/sysrunc-oci-runtime`, whose
`.runtime` file selected the bundled K3s runc binary. The installer
recreated pre-existing `sysrunc` Pods; the Rocky business Pod returned as
`oowy-rockylinux-fidlvfwa-7cf48d5cdb-9jxh7`, 2/2 Ready with zero restarts,
and read two CPUs and `MemTotal: 3145728 kB` through `/proc`.

The two existing default-runc resource probes were still marked Ready during
the FS recovery scan, but their `/proc/cpuinfo`, `/proc/stat`, and
`/proc/meminfo` FUSE reads briefly failed with `Transport endpoint is not
connected`. Their cgroup limit files remained readable. These disposable
Pods had no PVC and were recreated from their saved original manifests before
the recovery scan's completion was checked. New UIDs were
`39846a22-7dd9-40d4-9263-0e5865582222` (Ubuntu) and
`9f069f24-0700-443a-aa4e-4de56924991c` (Rocky). Both became Ready with
zero restarts and working `sysruncfs` mounts. This first rollout observation
alone cannot establish whether recreation was necessary.

All four 2 CPU / 3 GiB probes then passed the same checks: Ubuntu and Rocky
under default runc and `sysrunc-crun` each showed two `/proc/cpuinfo`
processors, `MemTotal: 3145728 kB`, `cpu.max=200000 100000`, and
`memory.max=3221225472`. Idle `procs_running` and `procs_blocked` were zero;
a one-second `yes` load raised `procs_running` to one in each probe, and the
load was stopped. The crun probes kept their previous UIDs and zero restarts.
The two unbounded writable-rootfs Oowy Pods remained 2/2 Ready, with 14
`sysruncfs` mounts each and `cpu.max=max 100000` / `memory.max=max`; their
node-capacity `/proc` values remain expected for workloads without limits.

The dedicated CKM `k3k-console-164315/ckm-sysrunc-crun-k3s-1214` remained
`ready/Ready`. Its Server Pod UID
`83c13bb6-95d9-474e-870a-1c2e1bf98841` was 2/2 Ready with zero restarts;
the inner K3s node and all five inner Pods were Ready. The inner Nginx
Service `10.53.10.8:80` returned its page, and the inner PVC marker
`ckm-k3s-pvc-1214-ok` remained readable. The local installer rollout thus
passed fresh resource probes and CKM health checks. A controlled restart
below tests whether old Pod mounts recover without recreation.

### 218 controlled FS restart with existing Pod UIDs (2026-12-15)

The same installed `sysrunc-fs` was restarted at 05:55:49 UTC, without a
binary or Pod change. At 05:56:12 UTC, the existing Ubuntu and Rocky
default-runc probes both returned `Transport endpoint is not connected` for
`/proc/cpuinfo` and `/proc/meminfo` while the startup recovery scan was still
running. The FS journal recorded mount repairs for their container IDs and
reported `FUSE recovery counters` at 05:56:39 UTC: 53 candidates, 96
successful repairs, four failed attempts, and 23 unsupported attempts.
At 05:56:54 UTC, after that scan, both probes read two CPUs,
`MemTotal: 3145728 kB`, and `procs_running 0`. Their UIDs remained
`39846a22-7dd9-40d4-9263-0e5865582222` and
`9f069f24-0700-443a-aa4e-4de56924991c`, with zero restarts. This proves
the observed disconnected reads were transient during recovery; the earlier
claim that these Pods required recreation was incorrect. Pod Ready status
alone is not sufficient during the scan.

The journal also recorded transient repairs failing at `/sys/kernel/debug`
and `/sys/kernel/tracing` for the Ubuntu resource probe and an existing Oowy
Ubuntu Pod. It had no further `FUSE recovery incomplete` entries after the
scan; both Pods subsequently resolved those paths and read `/proc` files.
The two unbounded writable-rootfs Ubuntu/Rocky Pods still had active Docker
services with the configured `vfs` driver and read their node-capacity
`/proc` values. The dedicated CKM Server remained Running with zero
restarts; its inner K3s node was Ready and the inner Nginx Service returned
its page. The test shows eventual FUSE recovery for these workloads, while
reads during the recovery window can fail and callers need to retry.

### 218 post-upgrade systemd and nested Docker recheck (2026-12-15)

After the installer rollout and controlled FS restart, the four long-lived,
default-runc baseline Oowy Pods (Ubuntu 22.04 and Rocky Linux 10, with
`hostUsers` omitted or `false`) each used zero PID 1 systemd CPU ticks in a
10-second sample. Both unbounded writable-rootfs Oowy Pods also used zero
PID 1 ticks over 10 seconds. Ubuntu's `systemd-resolved` in each of those
three checked Pods used zero additional ticks; Rocky had no
`systemd-resolved` process. These short samples do not show the reported
one-core busy loop in the new-mode test workloads.

The two writable-rootfs Pods retained active Docker services using the
separate `vfs` data root. Their previously created `crun` Nginx children
remained running after the FS restart, and both the child bridge address
`172.17.0.2:80` and published port `127.0.0.1:18081` returned HTTP 200
from each outer Pod. Each Docker daemon also reported `DefaultRuntime=runc`.
In each Pod, a new named `sysrunc-nginx-runc-recheck` child started from the
already pulled CCR Nginx image with the default runtime; `docker inspect`
reported `HostConfig.Runtime=runc` and `State.Running=true`. Its bridge
address was `172.17.0.3`, and both `172.17.0.3:80` and published
`127.0.0.1:18082` returned HTTP 200. The two new test children remain for
inspection.

### 218 CKM Ubuntu systemd degraded diagnosis (2026-12-15)

The dedicated CKM `k3k-console-164315/ckm-sysrunc-fresh-1125` ran an
Ubuntu 26.04 systemd Pod with Sysrunc FS and a dedicated writable rootfs PVC.
The original OCI adapter mapped `/dev/kmsg` to `/dev/null` so nested kubelet
could open it. `systemd-journald` tried to add that device to epoll and failed
with `EPERM`. A local test image now bind-mounts a read-only journald drop-in
at `/etc/systemd/journald.conf.d/90-sysrunc-kmsg.conf` containing
`ReadKMsg=no`; the fresh Pod `sysrunc-ckm-ubuntu-rawio-218` has an active
journald and remains 2/2 Ready. The image was locally imported into the CKM,
not published to CCR. Its installed `sysrunc-oci-prep` SHA256 is
`820bc37800eb4d62d4579c6f2886bfa37968e803a0318e5ddd1fc015400af018`.

The adapter also now removes `CAP_SYS_RAWIO` when the process is in a user
namespace, including one inherited from the outer CKM. The fresh Pod's
debugfs, tracefs, and configfs mount units were skipped by systemd because
their `ConditionCapability=CAP_SYS_RAWIO` was unmet. They are no longer
failed units. `systemctl is-system-running` still reports `degraded` because
three image services fail: `netplan-configure.service` cannot send a udev
reload request (`No such file or directory`), and `ssh.service` has no host
keys (`sshd: no hostkeys available`), causing `ssh.socket` to hit its service
start limit. These failures are separate from journald and the three kernel
filesystem mounts. The Pod initially reported the expected sidecar OCI spec
error, retried, and became Ready.

To confirm the remaining `degraded` state was test-image setup, the dedicated
Ubuntu Pod generated its missing SSH host keys, started `ssh.service`, and
masked `netplan-configure.service` because this Pod's network is supplied by
Kubernetes CNI rather than netplan or udev. After resetting the failed-unit
state, `systemctl is-system-running` returned `running`, journald and SSH
were active, and `systemctl --failed` listed zero units. A marker
`/root/sysrunc-ckm-systemd-marker` with value `systemd-ready-20261215`
survived recreation of the named Pod with the same dedicated PVC: old UID
`5381717c-8df6-462c-a2b2-7190f052d360`, new UID
`2d5bf139-3822-4347-8125-f6716cbfb249`. The recreated Pod became 2/2
Ready after the expected first sidecar OCI-spec retry, retained a real
`sysruncfs` mount, and again reported `running` with zero failed units.

### 218 CKM inner Docker procfs mount fix (2026-12-15)

The dedicated CKM Server Pod
`k3k-console-164315/k3k-ckm-sysrunc-fresh-1125-server-7b6d8cdf4f-8t7fv`
(UID `41c9b0fd-140f-438c-bfc9-b80d3561bd68`) and its inner K3s node
recovered to Ready after the local installer upgrade. The inner Ubuntu 26.04
Pod `default/sysrunc-ckm-ubuntu-docker-218` (UID
`86f32a57-36d8-4980-aa97-f21577b9eb6a`) was 2/2 Ready with an active
`docker.service` and a real `sysruncfs` mount. The final local, unpublished
installer image was
`ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:218-20261215-ckm-proc-fix`
(image ID `sha256:015928753e2237af9f088265cbbef179ecfe17273d5878ac1a319fa4fa5fc118`).
The installed `sysrunc-fs` SHA256 was
`91b3c3fae610778459224f59a4ba9051085a1f7830afd73c0825f401764d9aa6`.

Before the fix, Docker's child runc reported `error mounting "proc" to
rootfs at "/proc": operation not permitted`. Seccomp tracing showed that
the procfs mount itself succeeded. Sysrunc FS then tried to chown the new
mount for display ownership; the nested user namespace returned `EPERM`,
which the tracer incorrectly reported as a failed mount. The fix treats
`EPERM` from this optional, post-mount chown as mount success. It preserves
errors from the mount operation and other chown failures.

With the final image installed, `docker pull
ccr.ccs.tencentyun.com/afan-public/nginx:latest` resolved digest
`sha256:29cf9892ca1103e0b8c97db86f819fac1d9457b176bc77dd4f18ed2da4dd159f`.
`docker run --rm --network none` exited zero. A new Nginx child
`sysrunc-ckm-nginx-final-218` used Docker's `runc` and remained Running at
`172.17.0.2`; its own `curl http://127.0.0.1:80` returned 200, and the
Ubuntu Pod reached both `172.17.0.2:80` and published
`127.0.0.1:18081` with HTTP 200. Inside the child, DNS resolved
`ccr.ccs.tencentyun.com` and HTTPS to its `/v2/` endpoint returned the
expected unauthenticated 401. The child saw 14 `sysruncfs` proc submounts
and could read `/proc/cpuinfo`. `/proc` itself displayed owner
`65534:65534` because the optional chown was denied; this is a visible
ownership limitation of the nested user namespace. `go test ./...` in `fs/`
passed against the final source.

Docker data also survived recreation of the Ubuntu Pod with its same 6 GiB
rootfs PVC. A marker at `/var/lib/docker/sysrunc-ckm-docker-marker` retained
`docker-persistent-20261215`; the Pod UID changed from
`86f32a57-36d8-4980-aa97-f21577b9eb6a` to
`34b502a5-a4d5-4f0d-b13a-d8e241d710e3`. The new Pod became 2/2 Ready
after one sidecar OCI-spec retry, `docker.service` was active, and the CCR
Nginx image still had the same digest. From that retained image, a new child
`sysrunc-ckm-nginx-recreated-218` started and returned HTTP 200 both on its
own port 80 and through the Ubuntu Pod's published `127.0.0.1:18081` port.
The recreated child remains for inspection.

The `/proc` ownership difference is present without the Sysrunc OCI adapter
or Docker. On the same 218 host cluster, ordinary default-runc Ubuntu Pod
`default/oowy-ubuntu-default-runc-userns-218` (UID
`841dc2e6-c73d-48d4-8b0c-122c4d598c5a`, `hostUsers:false`) showed
`/proc` owned by `65534:65534`, with UID map `0 2912419840 65536`;
`chown 0:0 /proc` returned `EPERM`. Its default-runc peer
`default/oowy-ubuntu-default-runc-no-userns-218` (UID
`5cffae1a-b3ec-4f7f-94ca-6adf2395c087`, `hostUsers` omitted) showed
`/proc` owned by `0:0` and the initial UID map. The CKM Server and its
Ubuntu Docker Pod also showed `65534:65534` before the Docker child was
created. This establishes the observed ownership as user-namespace procfs
behavior rather than a new FS mount regression; functional proc reads and
the Docker workload remain the acceptance checks.

### 218 outer Ubuntu systemd with `hostUsers:false` (2026-12-15)

The separate outer-host test Pod `default/sysrunc-outer-ubuntu-bootstrap-218`
used `runtimeClassName: sysrunc`, explicit `hostUsers:false`,
`sysrunc.io/fs:true`, the Ubuntu 26.04 systemd image
`registry.cdn.w7.cc/oowy/systemd:ubuntu-26.04` (digest
`sha256:b8e27e5f4c54d72f3ea59a3de65c2c923dcb24a03240f98f370d8b12b0b4d7cc`),
and dedicated PVC `sysrunc-outer-ubuntu-bootstrap-rootfs-218`. Its bootstrap
generates SSH host keys and masks `netplan-configure.service`, which cannot
configure a CNI Pod. The first instance was 2/2 Ready but systemd was
`degraded`: journald failed because the `/dev/kmsg` shim was `/dev/null`
without `ReadKMsg=no`, and debugfs, tracefs, and configfs mounts failed
because PID 1 still had `CAP_SYS_RAWIO` in its user namespace. That instance
had UID `2d5bb42a-711a-4b58-82bf-38da8060e304` and wrote
`/root/sysrunc-outer-systemd-marker` to the rootfs layer.

The host Helm release `default/w7panel-sysrunc` was upgraded from revision
39 to 40 using the locally imported, unpublished
`ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:218-20261215-ckm-proc-fix`
image (image ID `sha256:015928753e2237af9f088265cbbef179ecfe17273d5878ac1a319fa4fa5fc118`).
The installed OCI adapter was SHA256
`93e2e24f27cdaf4940da2275c82be92e7f606cbb85bda20c94a3de4606af02e155f`
and prep binary SHA256
`0c425c5eb939f1840888685d543ab22d916bdc641755e25369004562fbf3df8e`.
The loaded host containerd config selected `/usr/bin/sysrunc-oci-runtime`
for `sysrunc`; its `.runtime` file selected the unchanged K3s runc 1.4.2.
The installer completed and node `server1` returned Ready with label
`sysrunc-runtime=running`.

The recreated named Pod had new UID
`15bac327-5484-498a-9e5c-091e7355c60f`; CRI reported a current
`SANDBOX_READY` sandbox using handler `sysrunc`. It became 2/2 Ready with
zero restarts. PID 1 was systemd, `systemctl is-system-running` returned
`running`, `systemctl --failed` listed zero units, and journald, SSH,
`basic.target`, and `multi-user.target` were active. The journald drop-in
contained `ReadKMsg=no`; the three kernel mount units had
`ConditionResult=no`. The container had writable cgroup2 `init.scope`, a
real `sysruncfs` mount at `/proc/cpuinfo`, readable virtual `/proc/cpuinfo`
and `/proc/meminfo`, and the original rootfs marker. DNS resolved
`ccr.ccs.tencentyun.com`; an in-Pod TLS request to its `/v2/` endpoint
returned HTTP 401, the expected unauthenticated registry response. The
runtime-validation `check-systemd.sh` passed its 30-second UID, restart-count,
and `startedAt` stability check. This passes the requested outer
`hostUsers:false` Ubuntu workload and PVC recreation; other hostUsers modes
were not revalidated in this run.

The checked-in `skills/sysrunc-runtime-validation/fixtures/systemd-ubuntu-26.yaml`
was also exercised as an independent outer-host test by changing only its
Pod name, PVC name, and rootfs path to `sysrunc-systemd-ubuntu-26-fresh-218`.
It used a new local-path PVC
`sysrunc-systemd-ubuntu-26-fresh-218-rootfs`; the older fixture PVC was not
reused. The first Pod UID `95c4ae62-8fb8-48c5-88fb-98c3116b3412` passed
`skills/sysrunc-runtime-validation/scripts/check-systemd.sh` with zero
restarts and 30 seconds of stable systemd `running`. It wrote
`fixture-rootfs-persist-20261215` under `/root`. After
deleting and recreating only that Pod, the UID changed to
`dac520a7-0c60-4528-bdbf-ec1f73d0009b`; the new Pod was 2/2 Ready with
zero restarts, retained the marker, and again passed the checker and its
30-second stability window. CRI reported the current sandbox as
`SANDBOX_READY` with handler `sysrunc` and matching Pod UID. The fresh Pod
and PVC remain available for inspection.

After moving the fixture and checker into `sysrunc-runtime-validation`, its
own `scripts/check-systemd.sh` passed again against the recreated outer Pod
with the same UID and zero restarts. The runtime-validation skill now owns
this experiment-branch test; the older Sysrunc-in-Sysrunc skill is used only
on `main` per `AGENTS.md`.

A fresh Rocky Linux 10 default-handler Pod
`default/oowy-rocky-default-runc-userns-fresh-218` was also created on the
outer host with `hostUsers:false`, no `runtimeClassName`, and direct
`/sbin/init`. Its UID was `c02567c6-f73d-49e5-b558-fe76498387f9`;
the matching current CRI sandbox was `SANDBOX_READY` with empty
`runtimeHandler`. Containerd recorded `sysrunc` as its snapshotter and
`/usr/bin/sysrunc-oci-runtime` in the runc runtime options. The Pod was 1/1
Ready with zero restarts and unchanged `startedAt` after more than 30
seconds. PID 1 was systemd, `is-system-running` returned `running`, no units
failed, journald and `sshd` were active, cgroup2 `init.scope` was writable,
and the three kernel mount units each had `ConditionResult=no`. Its UID map
was nonidentity. Older Rocky Pods created before host revision 40 still
reported `degraded` from those three mount units; this fresh Pod verifies
the behavior of the updated adapter without modifying business workloads.

The matching Ubuntu 22.04 default-handler Pod
`default/oowy-ubuntu-default-runc-userns-fresh-218` used `hostUsers:false`
and no `runtimeClassName`. Its first direct-init instance (UID
`2dd39bc6-a2de-4497-85c6-afcdfc5303f7`) became Ready but systemd was
`degraded` solely because `ssh.service` reported `sshd: no hostkeys
available`; the image contained no `/etc/ssh/ssh_host_*` files. Journald,
both main targets, cgroup2, and all three expected kernel-mount condition
skips were healthy. The same named Pod was recreated with the startup command
`ssh-keygen -A; exec /sbin/init`. Its new UID
`4286bea2-7ff0-4dc9-b605-6126d4ebc36a` remained 1/1 Ready with zero
restarts and unchanged `startedAt` after more than 30 seconds. Systemd was
`running` with zero failed units; SSH, journald, `basic.target`, and
`multi-user.target` were active, the UID map was nonidentity, and delegated
cgroup2 was writable. The current CRI sandbox matched that UID, was
`SANDBOX_READY` with empty `runtimeHandler`, and containerd recorded the
`sysrunc` snapshotter and `/usr/bin/sysrunc-oci-runtime` in the runtime
options. This is an image host-key initialization issue, not a remaining
adapter failure. The runtime-validation acceptance reference now records
the bootstrap step for fresh Ubuntu 22.04 tests.

### 218 fresh FS systemd and resource probes (2026-12-15)

The older default-runc resource probes remained Ready and rendered the correct
2 CPU / 3 GiB `/proc` values, but `systemctl is-system-running` returned
`degraded`: both retained failed debugfs and tracefs mount units, Rocky also
retained a failed configfs mount, and Ubuntu retained a failed SSH service.
Their PID 1 capability masks still contained `CAP_SYS_RAWIO`; a failed unit
from startup does not clear when FS recovers later. The Ubuntu image lacked
SSH host keys at startup. This result must not be reported as a passing
systemd acceptance check merely because `/proc` reads work.

Fresh disposable Pods from
`skills/sysrunc-runtime-validation/fixtures/oowy-proc-systemd-userns-218.yaml`
used the same two images, the default CRI handler, `hostUsers:false`, FS and
seccomp annotations, and 2 CPU / 3 GiB limits. Ubuntu generated SSH host
keys before `exec /sbin/init`. Rocky UID
`5c3de7d7-478a-4816-8d35-3e31ff50559c` and Ubuntu UID
`c3197f3a-98f4-43b0-a5a2-b2bbfd5f5d60` both had a current
`SANDBOX_READY` CRI sandbox with an empty `runtimeHandler`. The loaded runc
handler used the `sysrunc` snapshotter and
`BinaryName=/usr/bin/sysrunc-oci-runtime`; its adjacent runtime file selected
the unmodified K3s runc at
`/var/lib/rancher/k3s/data/18fd43a317b2366d41914bc17e9effe1cf7af9d12a97fcf5ec8909cb9cc4fdeb/bin/runc`.
The installed FS and adapter SHA-256 hashes were
`91b3c3fae610778459224f59a4ba9051085a1f7830afd73c0825f401764d9aa6`
and `93e2e24f27cdaf4940da227f606cbb85d88b902fa1f934610b398f3b7119720e`.

Both fresh Pods showed PID 1 capability mask `000001fffffdffff`, a
nonidentity UID map, 14 `sysruncfs` mounts, two `/proc/cpuinfo` processors,
two `/proc/stat` CPU rows, online CPUs `0-1`, and
`MemTotal: 3145728 kB`. Their cgroups reported `cpu.max=200000 100000`
and `memory.max=3221225472`. On the first check and again after more than
30 seconds, each remained Ready with zero restarts and the original
`2026-12-15T10:01:45Z` container start time. Systemd was `running` with
zero failed units; `basic.target` and `multi-user.target` were active. The
fresh probes remain available for inspection. This is a local 218 node test
of the current installer image, not a published artifact or multi-node
rollout.

### 218 private-network sysctl writes with `hostUsers:false` (2026-12-15)

The fresh FS-enabled Rocky systemd probe read
`net.core.somaxconn=32768`, `net.ipv4.ip_unprivileged_port_start=0`, and
`net.ipv4.ping_group_range=65534 65534`, but a same-value write to
`somaxconn` was denied at open. Its AppArmor profile was
`cri-containerd.apparmor.d//&unconfined (enforce)`. The host profile file
`/etc/apparmor.d/cri-containerd.apparmor.d` explicitly denies writes to
`/proc/sys/[^k]**`, including `/proc/sys/net/*`. The denial therefore did
not exercise the FS write handler.

A disposable Pod from
`skills/sysrunc-runtime-validation/fixtures/private-net-userns-sysctl-218.yaml`
used the default handler, `hostUsers:false`, FS and seccomp annotations, and
AppArmor `Unconfined`. Its UID was
`c5cbfc08-3bd9-4d1e-9028-fe159b38d13a`; the matching current CRI sandbox
was `SANDBOX_READY` with an empty `runtimeHandler`. The restricted and
unconfined probes had the same effective capability mask and `Seccomp: 2`.
The disposable Pod's nonidentity UID map and network namespace
`net:[4026549056]` differed from the host network namespace
`net:[4026531833]`, and `/proc/sys` was mounted by `sysruncfs`.
Reading, writing the same value, and reading back passed for all three keys:
`somaxconn=32768`, `ip_unprivileged_port_start=0`, and
`ping_group_range=65534 65534`. The host values remained respectively
`32768`, `1024`, and `0 2147483647`. The Pod stayed Ready with zero restarts
and unchanged `2026-12-15T10:06:40Z` start time after more than 30 seconds.
`Unconfined` is only a probe setting to isolate the FS write path, not an
acceptance requirement for business Pods. Same-value writes passed on this
218 node.

The same disposable Pod then tested a real virtual-value change on
`/proc/sys/net/ipv4/neigh/default/gc_thresh1`. Its initial value was `2048`.
An exit-trapped command wrote `2049`, read back `2049`, and restored `2048`.
During a second 15-second changed-value window, the test Pod read `2049`,
while a separate Rocky FS Pod read `2048` and the host-network probe read
`2048`. A separate host check used `nsenter -t 1 -n -m` from the privileged
installer Pod and also read the raw host value `2048` while the test Pod held
`2049`. The auto-restore command exited successfully; the test Pod remained
Ready with zero restarts and its original UID. This confirms isolation of
this virtual key during an actual value change. Other mutable sysctl keys
remain untested.

### 218 systemd CPU after a controlled FS restart (2026-12-15)

The installed `sysrunc-fs` SHA-256 was
`91b3c3fae610778459224f59a4ba9051085a1f7830afd73c0825f401764d9aa6`.
It was restarted once on the 218 test node and became active at
`10:14:50Z`. The three current `hostUsers:false` probes were kept at their
existing UIDs: Rocky 10 `5c3de7d7-478a-4816-8d35-3e31ff50559c`, Ubuntu
22.04 `c3197f3a-98f4-43b0-a5a2-b2bbfd5f5d60`, and Ubuntu 26.04
`dac520a7-0c60-4528-bdbf-ec1f73d0009b`. Before the restart, each PID 1
gained zero ticks over 15 seconds. Their app cgroups used respectively
23,625, 10,142, and 15,224 microseconds; Ubuntu 22.04's
`systemd-resolved` also gained zero ticks.

During recovery, Ubuntu 26.04 briefly returned `Transport endpoint is not
connected` for `/proc/sys/kernel/random/boot_id`. The pre-existing Rocky
business Pod also briefly failed a `/proc/cpuinfo` read. Both recovered on
the same Pod UIDs without restarts; Rocky again read two CPUs and
`MemTotal: 3145728 kB`. The FS journal reported final recovery counters at
`10:17:25Z`: 68 scan candidates, 158 attempts, 121 successes, 30
unsupported, and zero failures. The three new probes stayed Ready with zero
restarts and unchanged app start times. After their virtual files recovered,
a second 15-second sample again showed zero PID 1 ticks in all three, zero
`systemd-resolved` ticks in Ubuntu 22.04, and only 22,446, 11,010, and
12,812 microseconds of app-cgroup CPU respectively. Their systemd state was
`running`.

Two **older dedicated test Pods** still had `systemd-resolved` processes
holding stale FUSE descriptors after their paths were repaired:
`oowy-ubuntu-default-runc-rootfs-218` (UID
`a5e0a3a7-60e0-4648-ba6f-6a4df2df841d`, host PID 3787129) gained 1000
CPU ticks in 10 seconds, and `oowy-ubuntu-varrun-rootfs-218` (UID
`6a15372d-3cca-4446-a9b8-3fafc5a2129b`, host PID 3843960) gained 1001.
The FS journal warned that those processes must reopen old descriptors.
After the mounts recovered, `systemctl restart systemd-resolved` succeeded
inside each named test Pod without recreating it. The replacement service
processes were active and each gained zero ticks in a new 10-second sample;
Pod UIDs, app start times, and zero restart counts were unchanged. Their
historical systemd `degraded` state from unrelated failed mount units
remains; the service CPU loop was removed.

One original `sysbox-runc` **business** Ubuntu Pod,
`oowy-ubuntu-ydcrvtfk-798cbb6b8-6tw2s` (UID
`c099a8fe-de33-469a-9170-e22d36f8b14a`), still had a busy old
`systemd-resolved` process (host PID 210575): 995 ticks in 10 seconds.
It was left untouched. The current FS and OCI adapter avoid the loop in the
fresh probes, but a rollout or FS restart cannot repair already-open FUSE
descriptors in old processes. The business Pod needs a separately controlled
service or Pod restart before claiming that the 100% CPU symptom is cleared
for all workloads on the node.

### 218 bounded parallel FUSE recovery scan (2026-12-15)

The controlled restart above scanned 68 checkpointed containers in
160.043 seconds. The FS metrics socket reported 158 repair attempts and
160.901 seconds of cumulative repair time. Inspection found that the
startup fallback scan visited containers serially and a global recovery
mutex serialized every repair, although the FUSE worker dispatches work to
separate per-container tasks. The scan now uses at most four workers,
repairs each application's primary mount namespace before its service
namespaces, and serializes repairs of the same container. A read lock permits
independent container repairs while checkpoint creation and shutdown retain
exclusive access. Shared pending policy and silent namespace maps have
their own locks.

`go test -race ./cmd/sysrunc-fs ./recovery ./worker` and `go test ./...` in
`fs/` passed. The first locally built static candidate, SHA-256
`b7dab7354e96719f2c2d64202a7c15aa2e690c45a00ea41381b195f92fe9e6e6`,
was staged only on 218. The previous installed binary was backed up at
`/usr/bin/sysrunc-fs.backup-20261215-parallel`. After service restart,
the same 68 candidates completed in 50.341 seconds, with 121 successful
repairs. The three recorded failures were `target process exited: no such
process`: worker IPC had converted the wrapped `ESRCH` error to plain text,
so the manager counted a stale target as a repair failure. The worker now
transmits that error type explicitly, with a regression test.

The final locally built static binary, SHA-256
`23000aa7a1ff81f85053f4ba0325fef64385ccfa9d9ead450dc6f6a4aea2e2c1`,
was staged on 218; the first candidate is backed up at
`/usr/bin/sysrunc-fs.backup-20261215-parallel-v1`. Its service became
active at `10:33:48Z`. The fallback scan again had 68 candidates and
finished in 49.850 seconds, with 155 attempts, 121 successful repairs,
32 unsupported attempts, two old-FD events, and **zero repair failures**.
The three dedicated `hostUsers:false` systemd probes and the Rocky business
Pod retained their UIDs, Ready state, zero app restarts, and readable
virtual `boot_id`, `/proc/cpuinfo`, and `/proc/meminfo` after the scan.
Rocky 10 and Ubuntu 22.04 limited probes and the Rocky business Pod still
read two processors and 3 GiB; the unbounded Ubuntu 26.04 probe read node
capacity as expected. The Ubuntu 26.04 skill checker also passed its
30-second stability window with the same Pod UID and rootfs PVC. The
`systemd-resolved` processes in the fresh Ubuntu 22.04 probe and two older
dedicated Ubuntu test Pods each gained zero CPU ticks in 10 seconds after
this restart.

The 160-to-50-second comparison is for one node and the same candidate
count; per-container mount topology and events can still vary between
restarts. A Pod can remain Ready while virtual-file reads fail during the
remaining scan window. This is a manually staged source build, not an
installer image, published release, or multi-node validation. The original
Sysbox business Pod's old-descriptor CPU issue remains separate.

### 218 Helm installer verification of parallel recovery (2026-12-15)

The locally built image
`ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:218-20261215-parallel-fc69a8d`
was imported into 218 containerd without publishing it to CCR. With the
revision 40 values preserved, Helm upgraded `default/w7panel-sysrunc` to
revision 41. The rendered installer and admission workloads used that image,
and the installer completed with node label `sysrunc-runtime=running`.
`sysrunc-fs`, `sysrunc-snapshotter`, and K3s were active. The installed FS,
OCI wrapper, and prep SHA-256 hashes were respectively
`daf806960707bcbfa75a6e12b48158126adb7a57048077062f12d2c481678789`,
`8a16dc2a770b18a86c95af021825d838d9d714a0267d315a0ab7eb5020732a3b`,
and `cdfb584842c476e4d0aa1222267453b42e9de1613f281cda3291b8896f036b8f`,
matching the image binaries. The loaded default `runc` handler retained the
Sysrunc snapshotter and `/usr/bin/sysrunc-oci-runtime`; its runtime file
selected K3s's unmodified runc. Both current Oowy systemd probe sandboxes
had an empty CRI `runtimeHandler`.

The installer's FS restart scanned 68 candidates in 48.088 seconds: 132
attempts, 102 successes, 25 unsupported attempts, two old-FD events, and
three failures. Those three logs said `FUSE container task stopped` while the
installer was deleting `runtimeClassName: sysrunc` Pods. The installer
deletion rule does not select the default-runc probes. Rocky 10 UID
`5c3de7d7-478a-4816-8d35-3e31ff50559c` and Ubuntu 22.04 UID
`c3197f3a-98f4-43b0-a5a2-b2bbfd5f5d60` retained their original container
start times, Ready state, and zero restarts after the install and another
30 seconds. Both remained `systemctl is-system-running=running` with no
failed units, active basic and multi-user targets, 14 `sysruncfs` mounts,
`Seccomp: 2`, a nonidentity UID map, two virtual CPUs, and virtual
`MemTotal: 3145728 kB` against `cpu.max=200000 100000` and
`memory.max=3221225472`. Ubuntu's `systemd-resolved` gained zero CPU ticks
over a five-second sample. Virtual `boot_id`, CPU, and memory reads succeeded
after recovery.

The installer deleted the dedicated Ubuntu 26.04 `sysrunc` RuntimeClass test
Pod; its PVC was retained. Reapplying the saved manifest with that PVC
created UID `335dccd7-57bc-4197-a765-2b5038c11db5`. The skill's
`check-systemd.sh` passed its 30-second window with zero restarts and the
original writable rootfs configuration. This validates the locally imported
installer image on one 218 node; it is not a published image or multi-node
rollout.

### 218 published recovery fixes and outer workload recheck (2026-12-15)

The next published image,
`ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:218-20261215-stopped-b9a362b`
(digest `sha256:a8172e71bf07d191c3d92b309da9dabf771414d94305383b87bd8ac93fdfce85`),
was installed as Helm revision 42. Its recovery scan had 68 candidates,
61.277 seconds, 160 attempts, 120 successes, 34 unsupported attempts, one
stopped task, and one failure. The failure was an `ENOENT` for PID 2835405
of the `sysrunc-crun-rootfs-nginx-218` sidecar; that PID disappeared, and a
later repair of the same container succeeded. Worker IPC now preserves
`ENOENT`, and the manager counts it as an exited target only after verifying
that `/proc/<pid>/stat` is also absent. The worker and manager regression
tests, `go test -race -timeout=5m ./worker ./cmd/sysrunc-fs`, and
`go test ./...` passed in `fs/`.

Image `ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:218-20261215-stale-03513ed`
(digest `sha256:434a1341890e151b8973b61ab83776c6236aaab7007a31074337c8b10ea054d6`)
was installed as Helm revision 43. The installed `/usr/bin/sysrunc-fs`
SHA-256 matched the image and local build:
`5e6d38ad89dd2fd61159a787447d201ba073d8d891379cc51687b529af61c0ce`.
The node returned Ready with `sysrunc-runtime=running`. Its completed scan
reported 68 candidates, 71.165 seconds, 138 attempts, 108 successes, 27
unsupported attempts, one stopped task, two old-FD events, and **zero
failures**. This run did not naturally reproduce the vanished-PID race, so
the specific `ENOENT` classification is established by regression tests;
the installed-node run establishes zero failures for this scan.

Across revision 43, the existing `hostUsers:false` Rocky 10 and Ubuntu 22.04
FS systemd Pods retained UIDs `5c3de7d7-478a-4816-8d35-3e31ff50559c`
and `c3197f3a-98f4-43b0-a5a2-b2bbfd5f5d60`, Ready state, zero restarts,
and original start times. Both reported `systemctl is-system-running=running`,
14 `sysruncfs` mounts, seccomp mode 2, two virtual processors, and virtual
`MemTotal: 3145728 kB`. The Ubuntu 26.04 RuntimeClass test Pod was deleted
by the installer. With its PVC retained, it was recreated as UID
`d7eb70fb-5940-4088-84cd-dd2697dc88b8`; the skill's systemd checker
passed its 30-second window with zero restarts.

The Rocky Docker recheck Pod used its retained dedicated PVC. After a
transient DNS UDP `EPERM` on its first pull, a retry pulled
`ccr.ccs.tencentyun.com/afan-public/nginx:latest`; its runc child returned
HTTP 200 through bridge networking and published port `18083`. After
revision 43, Rocky and Ubuntu Docker services remained active with the
`vfs` driver and running CCR nginx children. Rocky port `18083`, Ubuntu
port `18082`, and the Ubuntu child bridge address returned HTTP 200; CCR
`/v2/` returned the expected unauthenticated 401. These are outer 218
workload results. CKM inner K3s was outside this recheck.

### 218 post-install systemd acceptance retry (2026-12-15)

The Ubuntu 26.04 Pod reached Kubernetes Ready before systemd had finished
starting its targets, causing one immediate run of `check-systemd.sh` to
exit 1. The checker now waits up to 120 seconds for its systemd assertions,
while retaining the UID, app start time, and restart count observed at first
Ready for the final stability comparison. It still fails if the assertions
never pass. `bash -n` and `git diff --check` passed.

The dedicated Ubuntu 26.04 Pod was recreated again using its existing PVC.
The revised checker passed on new UID
`bde18945-d03e-49a5-8512-2219f7abf924`, with zero restarts over 30
seconds. A marker written to `/root/sysrunc-validation-marker` before
recreation retained its value `validation-218-20261215` afterward.
Over a separate 10-second sample, PID 1 in this Pod gained no reported CPU
time and its app cgroup used about 17 ms. The existing Ubuntu 22.04
`hostUsers:false` FS probe also had zero PID 1 and `systemd-resolved` CPU
time growth over 10 seconds, with about 11 ms of app-cgroup CPU. The fresh
systemd CPU-100% symptom was not reproduced in these samples. This does
not resolve the old open-FUSE-descriptor issue in the original business Pod.

Both bounded Rocky 10 and Ubuntu 22.04 probes still return `nproc=72` and
`Cpus_allowed_list: 0-71` while their cgroup CPU quota is two cores and
virtual `/proc/cpuinfo` has two processors. CPU affinity is a separate
kernel syscall and per-process procfs view; the current FUSE resource
renderers do not virtualize it. The scoped CPU quota and memory assertions
above remain valid, but these affinity-facing interfaces remain an open gap.

### 218 Rocky Docker cold-start and seccomp recheck (2026-12-15)

The first Rocky Docker pull failure was confirmed in its own journal at
`11:00:58Z`: the daemon's DNS UDP `connect` to `10.43.0.10:53` returned
`EPERM` about 15 seconds after `docker.service` started. A later pull in the
same Pod succeeded. The named disposable Pod was recreated twice with the
same rootfs PVC to test startup timing. On the first recreation, Kubernetes
marked it Ready while `docker.service` remained disabled and inactive;
starting the service explicitly followed by an immediate CCR Nginx pull
succeeded. After enabling `docker.service` in this dedicated test rootfs and
recreating the Pod again, systemd started Docker automatically and the
immediate CCR pull succeeded. The named Nginx child from the persistent
Docker data root was stopped by Pod replacement; restarting it returned
published-port HTTP 200 after its short startup delay. The app still had 14
`sysruncfs` mounts and seccomp mode 2. The DNS `EPERM` was not reproduced in
these two cold-start trials, so its cause remains unconfirmed.

The recreated Rocky Pod's `sysrunc.io/seccomp-profile: "true"` annotation
was also checked against the correct application container. The injected
`sysrunc-rootfs` sidecar is first and intentionally has no profile; the
`oowy-rockylinux` container has
`securityContext.seccompProfile: {type: Localhost, localhostProfile:
sysrunc-fs.json}`. A server-side CREATE dry run of the same manifest with
a different name produced the same container-specific result. Reading only
`.spec.containers[0]` would incorrectly report a missing profile.

### 218 old systemd-resolved CPU loop operational recovery (2026-12-15)

The pre-existing Sysbox business Ubuntu Pod
`oowy-ubuntu-ydcrvtfk-798cbb6b8-6tw2s` still had the old descriptor
symptom after revision 43: its `systemd-resolved` PID 440 gained 10 seconds
of CPU time in a 10-second wall-clock sample, while systemd PID 1 gained
none. The user had authorized free testing on 218. Restarting only
`systemd-resolved` in this Pod replaced it with PID 2653. The new process
gained zero reported CPU time over the next 10 seconds, and DNS resolution
of the CCR registry succeeded before and after that sample. Pod UID
`c099a8fe-de33-469a-9170-e22d36f8b14a`, Ready state, and container
restart counts were unchanged. The FS error-level journal since the
revision 43 restart was empty at this check.

This is an operational recovery for a process holding an old, disconnected
FUSE descriptor. The replacement mount cannot reconnect an already-open
descriptor, so the result does not establish that a future FS restart will
leave old processes healthy. The TAPD CPU story received a follow-up reply
with this distinction (comment `1162789787001014440`).

### 218 host real-FUSE OCI regression (2026-12-15)

The source integration test now exercises PTY input and a 40×100 terminal
resize, in addition to checking that the foreground OCI process receives a
TTY. A real-FUSE case sets OCI `linux.sysctl["net.core.somaxconn"] = "2048"`
and reads the same value through the virtual `/proc/sys` mount. The test
exposed a stale FS cache value of 4096 even though the kernel network
namespace had 2048. `ContainerMount` now copies successful OCI sysctl
values into the container cache and, for supported virtual keys, the proc
worker. The installed-node check follows below.

Local `go test ./...` passed. On 218, the updated source was staged under
`/tmp/sysrunc-oci-tty-20261215` and run from a host systemd unit in a private
mount and PID namespace. `go test -race -timeout 5m -v ./seccomp -run
'^TestOCIRealFuseIntegration$' -count=1` passed in 41.65 seconds. Both the
unchanged K3s runc 1.4.2 and crun 1.30.1 passed their standard and nested
system create, detached, foreground, signal, FD, TTY, and sysctl cases, plus
rootfs-only and FS with rootfs. The containerd shim and isolated CRI cases
also passed with both runtimes. The host unit
`sysrunc-oci-full-218d.service` exited successfully.

The installer-container chroot entrance had previously caused OCI `exec` to
return `ENOENT` even for a plain runc container without FS. The host systemd
entrance passed the same `exec` assertion; the chroot result was a test
entrance artifact, not an FS regression.

### 218 installed OCI sysctl cache and host systemd recheck (2026-12-15)

Commit `b843cb5` was built as a local, unpublished image
`docker.io/library/sysrunc-runtime-agnostic:it-218-b843cb5` (image ID
`sha256:da7b73cdd5138c2f8d916d4c9adc927205caa74b62320602e03e4a3082c86b91`),
imported into 218 containerd, and installed with the revision 43 Helm values
preserved as revision 44. The installed `/usr/bin/sysrunc-fs` SHA-256
`b4085c08ea654c121f1239e90a7d979826a7fbb3302c23bde80eb222c021db3c`
matched the local build. The node returned Ready with label
`sysrunc-runtime=running`; FS, snapshotter, and K3s were active. The FS
startup scan covered 68 candidates in 70.603 seconds: 144 attempts, 111
successes, 27 unsupported, two stopped tasks, four old-FD events, and zero
repair failures. The stopped tasks coincided with the installer's deletion
of `runtimeClassName: sysrunc` Pods. The error-level FS journal was empty
after the scan.

The existing outer `hostUsers:false` Rocky 10 and Ubuntu 22.04 default-runc
Pods retained UIDs `5c3de7d7-478a-4816-8d35-3e31ff50559c` and
`c3197f3a-98f4-43b0-a5a2-b2bbfd5f5d60`, Ready state, and zero restarts.
Both reported `systemctl is-system-running=running`, 14 `sysruncfs` mounts,
two virtual processors, `MemTotal: 3145728 kB`, and a readable virtual
`boot_id`. Ubuntu's `systemd-resolved` gained zero CPU ticks in a ten-second
sample. The old Sysbox Ubuntu business Pod's replacement `systemd-resolved`
also gained zero ticks in ten seconds; its historical systemd state remained
`degraded`.

The installer deleted the dedicated Ubuntu 26.04 RuntimeClass Pod. After
deletion finished, its saved manifest was reapplied with the same PVC. The
new UID `778a643d-e66f-4ded-9beb-1f6ca91bf8a0` passed the skill's
systemd checker for 30 seconds with zero app restarts and retained the
`/root/sysrunc-validation-marker` value `validation-218-20261215`. The
existing Rocky Docker recheck Pod retained UID
`5b4c4ca8-549b-4976-ba6d-8fed70212ce5`; Docker was active with the `vfs`
driver, its CCR Nginx child was running, and published port `18083` returned
HTTP 200.

A separate outer Pod `sysrunc-oci-sysctl-userns-218` (UID
`fd716392-ca3f-4f18-b916-9d1e5f44928b`) used default runc,
`hostUsers:false`, FS, seccomp mode 2, and OCI safe sysctl
`net.ipv4.ip_unprivileged_port_start=1024`. It was Ready with zero restarts,
read `1024` through its virtual `/proc/sys`, and the host read the same
value in that Pod's network namespace. The host network namespace retained
value `0`. This installed-node check covers the safe sysctl path; the
`net.core.somaxconn=2048` cache regression is covered by the real-FUSE
source integration test above.
The Pod's current CRI sandbox UID matched its Kubernetes UID and had an
empty `runtimeHandler`. The loaded default `runc` handler used the Sysrunc
snapshotter and `/usr/bin/sysrunc-oci-runtime`, whose `.runtime` file selected
K3s's unchanged runc binary.

### 218 systemd-resolved hostname snapshot and CPU recheck (2026-12-16)

The host traced the Ubuntu 22.04 probe's `systemd-resolved` opening
`/proc/sys/kernel/hostname` with `O_RDONLY|O_NONBLOCK|O_NOCTTY|O_CLOEXEC`.
The virtual proc snapshot fastpath previously accepted `O_NONBLOCK` but not
`O_NOCTTY`, so this open retained a FUSE descriptor. The fastpath now accepts
both flags and retains `O_NONBLOCK` on the injected memfd. Unit tests and a
real-FUSE C probe cover the exact flag combination. Local `go test ./...`
passed. On the 218 host, targeted real-FUSE cases passed with unchanged K3s
runc and crun 1.30.1, each in standard and nested-system OCI modes. A full
real-FUSE run reached the containerd shim crun case but timed out after five
minutes while `ctr run` waited for its child; it did not produce a full-suite
pass. The four targeted hostname cases then passed separately.

The candidate `sysrunc-fs` binary was installed directly on the 218 host,
SHA-256 `ecbd25226fddc6bc726325841f54e7de8e50724e618dd4f051327d855c45ebf2`.
It is not yet in the Helm revision 45 image. After restarting only
`systemd-resolved` in the disposable Ubuntu 22.04 Pod, its host PID 1837278
had no hostname FUSE descriptor; container PID 4379 stayed active. Over a
12-second sample before FS restart, PID 1 and `systemd-resolved` CPU ticks
did not grow, while DNS resolution of the CCR registry succeeded.

After a controlled host `sysrunc-fs` restart, recovery scanned 70 candidates
in 98.214 seconds: 160 attempts, 125 successes, 32 unsupported, three old-FD
events, and zero failures. The same Ubuntu Pod UID
`c3197f3a-98f4-43b0-a5a2-b2bbfd5f5d60` and the same
`systemd-resolved` PID 4379 remained. In the next 12 seconds, PID 1 and
`systemd-resolved` again gained zero CPU ticks; app-cgroup CPU usage grew
about 12 ms. DNS succeeded, `systemctl is-system-running` returned `running`,
and 14 virtual `sysruncfs` mounts exposed two CPUs and 3145728 kB MemTotal.
The hostname FUSE descriptor was still absent. The Rocky 10 Pod retained UID
`5c3de7d7-478a-4816-8d35-3e31ff50559c`, `running` systemd, the same
virtual CPU and memory limits, and zero restarts. The Rocky Docker recheck Pod
retained UID `5b4c4ca8-549b-4976-ba6d-8fed70212ce5`, active Docker, its
CCR Nginx child, and HTTP 200 on published port 18083.

This confirms that a newly opened hostname snapshot did not recreate the
observed CPU loop across this FS restart. Already-open descriptors from
older processes cannot be repaired by this fastpath change; they require
the affected service to reopen the file.

### 218 journald regression in the broad O_NOCTTY snapshot (2026-12-16)

Helm revision 46 installed the first O_NOCTTY candidate from local image
`sysrunc-runtime-agnostic:it-218-379db7b` (image ID
`sha256:94f16033ccc482abc86320218ec05e55fb0bb01e0169b1ef591ddfb00a66d26b`).
The installed `sysrunc-fs` SHA-256
`dac311d4e7a7c07e8a691bcfa51d54919cc1acf233aaf5cd14020962c9bf5166`
matched the image. The installer completed; its FS recovery scan had 70
candidates, 149 attempts, 114 successes, 28 unsupported, two stopped tasks,
five old-FD events, and zero failures. The original outer Ubuntu 22.04 and
Rocky 10 Pods stayed Ready, `running`, and at zero restarts. The Ubuntu
`systemd-resolved` retained PID 4379 and gained no CPU ticks in a 12-second
sample. Rocky Docker and its CCR Nginx child stayed active; port 18083
returned HTTP 200.

The installer deleted the dedicated Ubuntu 26.04 RuntimeClass test Pod. It
was recreated with the same PVC, and the marker
`validation-218-20261215` survived. That new Pod and another recreation
after FS recovery both reached Kubernetes 2/2 Ready but had four failed
journald units and `systemctl is-system-running=degraded`. The skill's
`check-systemd.sh` failed, including after its bounded retry window.
Restarting journald inside the test Pod still returned `EPERM`.

Host BPF tracing found journald's `epoll_ctl(EPOLL_CTL_ADD, fd 10)` returning
`EPERM`. Pausing the failing process showed FD 10 was
`/memfd:sysrunc-hostname`. Thus the broad O_NOCTTY snapshot broke journald:
it needs a pollable hostname FD, whereas the observed `systemd-resolved`
continues without one. The fastpath now allows O_NOCTTY hostname snapshots
only for `systemd-resolved` and leaves journald on its pollable FUSE FD.
`go test ./...` passed locally. Eight targeted host real-FUSE cases passed:
both runc and crun, standard and nested-system, each proving the resolved
memfd and journald FUSE FD with successful `epoll_ctl`. An installed-image
retest is still required for this correction.

### 218 final hostname FD correction (2026-12-16)

The corrected local image `docker.io/library/sysrunc-runtime-agnostic:it-218-edfbe08`
was imported into 218 and installed as Helm revision 48. The host
`/usr/bin/sysrunc-fs` SHA-256 was
`f4215a6da35091bf62d57bee05c69295ec7f4f67afde042cc2cabbb52904873c`,
matching the local build. The image was not published to CCR. The focused
real-FUSE tests passed eight cases: upstream runc and crun, standard and
nested-system modes, each checking the resolved hostname memfd and the
journald FUSE FD with working `epoll_ctl`. `go test ./...` in `fs/` passed.

The dedicated Ubuntu 26.04 Pod
`sysrunc-systemd-ubuntu-26-fresh-218` (UID
`be976975-3dd2-494d-ad12-2014bc939d05`) passed the skill's systemd
checker with `hostUsers:false`, `running` systemd, active journald, zero
failed units, zero restarts, 30-second stability, and the preserved PVC marker
`validation-218-20261215`. Across a controlled FS restart, recovery scanned
70 candidates in 123.931 seconds: 160 attempts, 125 successes, 32 unsupported,
three old-FD events, and zero failures. PID 1 and journald PID 108 gained no
CPU ticks in 12 seconds, and systemd remained `running`.

The existing outer Ubuntu 22.04 and Rocky 10 Pods retained UIDs
`c3197f3a-98f4-43b0-a5a2-b2bbfd5f5d60` and
`5c3de7d7-478a-4816-8d35-3e31ff50559c`, stayed Ready with zero
restarts and `running` systemd, and read virtual `/proc` limits of two CPUs
and 3145728 kB memory. Ubuntu resolved PID 4379 gained no CPU ticks over
12 seconds after the restart, and CCR DNS worked. The Rocky Docker test Pod
retained its UID and active Docker service; its CCR Nginx child returned HTTP
200 on port 18083. This installed 218 test does not prove that already-open
FUSE descriptors recover automatically; affected older processes still need
a controlled restart.

### Removal of the forked `runc/` source (2026-12-16)

The branch no longer contains `runc/`. FS imports `opencontainers/runc`
v1.3.7 and `opencontainers/cgroups` v0.0.4. `make build` produces a static,
seccomp-enabled upstream runc 1.3.7 binary at `dist/bin/generic/sysrunc`.
The Chart's empty `ociAdapter.upstreamRuntimePath` now selects that packaged
binary on a host or K3s `/bin/runc` when nested, through the FS OCI adapter.
`fs` tests, the full build, Helm host lint and nested rendering, and the host
and nested adapter Bats tests passed locally. This source change has not yet
been installed on 218.

gVisor (`runsc`) is now included in the branch's acceptance skill. The 218
host had no `runsc` binary or runsc shim. A static Debian runsc
0.0~20240729.0 binary (SHA-256
`ce52e04038baa76d6069afae5fc1bee60c153bbf0276f2c3c25506553526f38f`)
was placed on 218 with dedicated direct and FS-adapter CRI handlers using
the generic runc v2 shim. The direct `hostUsers:false` Pod failed sandbox
creation because the handler does not support user namespaces. With
`hostUsers` omitted, both direct and adapter Pods failed at runsc network
setup with `cannot run with network enabled in root network namespace`.
Admission rejected `sysrunc.io/fs: "true"` on the adapter test RuntimeClass,
so the FS workload path was not reached. No gVisor systemd, Docker, network,
or virtual `/proc` case passed. The next trial needs the gVisor containerd
shim and explicit admission compatibility before those assertions can run.
The three named probe Pods, their two RuntimeClasses, the temporary CRI
drop-in and binaries, and both stale failed sandboxes were removed. K3s was
restarted to unload the probe handlers; `server1` returned Ready and CRI no
longer listed either handler or sandbox. The existing Ubuntu, Rocky, Ubuntu
26.04, and Rocky Docker acceptance Pods were all Ready with zero restarts.

### 218 gVisor current release and containerd shim (2026-12-16)

The verified `release-20261207.4` x86_64 bundle (SHA-256
`bbec3ad65c71044ef77c5af01a6e963c8800ef9f3898c7310e59353f39c02959`)
supplied runsc, `containerd-shim-runsc-v1`, and its `gvisor-bin/` sidecars.
The test handler used `io.containerd.runsc.v1` on 218's K3s 1.37.1 and
containerd 2.3.4. `runsc features` reported the `user` namespace and enabled
ID-mapped mounts; `k3s crictl info` reported
`runtimeHandlers[runsc-sysrunc-new].features.user_namespaces: true`.
Installing the two main binaries alone was insufficient: sandbox creation
needed the bundled `gvisor_sentry` sidecar.

The `hostUsers:false` BusyBox Pod UID
`e28c7713-1fca-478c-b618-20405e33b67f` passed kubelet's runtime feature
check, then failed in runsc with `gofer: error setting namespace of type user
and path .../pinned-namespaces/user: invalid argument`. gVisor upstream
[issue #13303](https://github.com/gvisor/gvisor/issues/13303) and open
[PR #14996](https://github.com/gvisor/gvisor/pull/14996) describe this
specific CRI `hostUsers:false` failure. The newer bundle fixes the handler
advertisement gap observed with the 2024 binary, but does not make the Pod
start. The open PR describes the immediate cause: gofer tries to join the
pinned Pod user namespace and receives `EINVAL`. It proposes keeping gofer
in the host user namespace during bind-mount setup because a newly mapped
namespace cannot access the host-owned mount sources. The PR remains open
and unmerged as of 2026-12-16; GitHub lists `release-20261207.4` as the
latest release, matching the tested build. No `hostUsers:false` gVisor
workload passed.

With `hostUsers` omitted, a direct BusyBox Pod UID
`9d636d3a-fb36-4a8e-b482-2c8d1ebe8d6a` started with matching CRI handler
`runsc-sysrunc-new`. Its default gVisor network stack could not reach
cluster DNS or the Kubernetes service IP. A same-node default-runc BusyBox
control resolved `kubernetes.default.svc.cluster.local`. A separate runsc
handler with `[runsc_config] network = "host"` started a Pod with its own
CNI IP `10.42.0.145`; DNS resolved the Kubernetes service and an HTTPS
request reached CCR, receiving HTTP 401. This is gVisor's host network stack
inside the Pod network namespace, not Kubernetes `hostNetwork: true`. The
host-stack BusyBox container restarted once unexpectedly after the external
request, so longer stability remains unverified.

The host-stack handler was tried with the Oowy Ubuntu 22.04 and Rocky 10
images, both with `hostUsers` omitted, two CPU / 3 GiB limits, and small
resource requests because the test node had little allocatable memory.
Ubuntu UID `de26a722-7871-4a8d-9277-498514f4081a` ran PID 1 `systemd`
but `systemctl is-system-running` returned `offline` and
`/run/systemd/system` was absent; `getent hosts` resolved the cluster service,
and virtual `/proc` showed two CPUs and 3145728 kB memory. Rocky UID
`126c47f7-369d-410d-93f7-e9ce6fd5185f` exited 255 repeatedly without
application logs. These are direct runsc failures, not FS-adapter results.
Neither image passed systemd or Docker acceptance, and no gVisor rootfs or
FS virtualization assertion passed.

The test Pods and RuntimeClasses were removed. Five leftover runsc sandboxes
were removed by ID, and the dedicated CRI drop-ins, runsc bundle, and host
test archive were removed. K3s restarted and `server1` returned Ready; CRI
listed neither test handler nor any test sandbox. The existing Ubuntu,
Rocky, Ubuntu 26.04, and Rocky Docker acceptance Pods remained Running and
Ready after cleanup.

### 218 upstream runc source build and user namespace regression (2026-12-16)

After removing the bundled `runc/` source tree, the host image builds
upstream opencontainers/runc v1.3.7 as `/usr/bin/sysrunc`. The default CRI
handler still invokes `/usr/bin/sysrunc-oci-runtime`, whose adjacent
`.runtime` file selects that upstream binary. Helm release `w7panel-sysrunc`
revision 51 installed the locally imported image
`sysrunc-runtime-agnostic:it-218-no-runc-nsenter-20261216` on `server1`.
The installed FS SHA-256 is
`91182f023d61a48913d1c1658b29b775d0f24c0eb85b8d93df33c47e25e9c0ac`;
the upstream runtime SHA-256 is
`0deed4c500d6ee4549a4967f2cfc5f4bfc31b929f3d2e4c21d48fb7b1f063781`.
This is source and node validation, not a published image result.

The first source build exposed an nsenter protocol mismatch. The old fork's
`nsexec.c` wrote a preliminary zero byte before the PID JSON; upstream runc
v1.3.7 starts directly with JSON (`{`, byte 123). FS rejected that byte with
`unexpected nsenter preliminary setup byte 123`, so fresh FS enabled
`hostUsers:false` systemd Pods exited. `readNsenterPID` now accepts both
protocols, with regression tests for each. The targeted test, `make build`,
and `make test` passed before installing revision 51.

On revision 51, fresh Ubuntu 22.04 and Rocky 10 Pods
`sysrunc-no-runc-final-ubuntu-userns-218` and
`sysrunc-no-runc-final-rocky-userns-218` had no RuntimeClass and used
`hostUsers:false`, FS, and the Sysrunc seccomp profile. Both became Ready
without restart. PID 1 systemd reported `running`; basic, multi-user, and
journald units were active, with no failed units. The cgroup2 hierarchy was
writable, seccomp mode was 2, `sysruncfs` was mounted, `/proc` reported two
CPUs and 3 GiB, DNS resolved, and UID maps were nonidentity. Their UID,
restart count, and app start time were stable over 30 seconds.

Dedicated rootfs PVCs of the same two images also passed Pod recreation.
The first Ubuntu and Rocky Pod UIDs were respectively
`731f78b0-be09-4279-990f-1c54b46c7a2f` and
`de72dd62-c421-4f4b-9f62-5e0c962d5cac`. Each wrote a unique marker under
`/root`. After deleting only the named Pods and reapplying the same manifest
with both PVCs retained, the new UIDs were
`f9859d04-e299-4891-a352-ec86259f03b0` and
`61b289b7-9555-4ec9-ade3-1f05ef48511f`. Both became 2/2 Ready with zero
restarts. Both retained the expected marker, reported `running` systemd,
nonidentity UID maps, seccomp mode 2, `sysruncfs` on `/proc/cpuinfo`, two
CPUs, and 3145728 kB memory. The dedicated PVCs remain for inspection.

An existing Rocky Docker acceptance Pod
`sysrunc-oowy-rocky-docker-recheck-218` still had active `docker.service`
and Docker server 29.10.2. Its child container
`sysrunc-nginx-rocky-recheck-218` from
`ccr.ccs.tencentyun.com/afan-public/nginx:latest` was running with
`18083:80` published; curling `127.0.0.1:18083` from inside the outer
container returned the nginx welcome page. The outer container resolved
`ccr.ccs.tencentyun.com`, and Docker still held the CCR image. This is a
recheck of the existing Rocky Docker workload, not a fresh Docker install
inside the new rootfs Pods.

After revision 51, the existing `hostUsers:false` Ubuntu Docker Pod
`sysrunc-oowy-ubuntu-default-218-5656794c6f-j5jpp` also retained active
`docker.service` (server 29.1.3) and a running CCR nginx child published at
`18082:80`. Its outer `sysruncfs` `/proc/cpuinfo` was readable, DNS resolved
the CCR registry, and `curl 127.0.0.1:18082` returned the nginx welcome page.
The Rocky Docker Pod likewise retained an active service, readable
`sysruncfs` `/proc/cpuinfo`, CCR DNS, and a working published nginx endpoint
at `18083:80`. The Ubuntu workload has no CPU limit and correctly reported
72 host CPUs; the bounded Rocky workload reported two CPUs. These are
post-upgrade checks on existing Pods, not cold-start tests of Docker in the
newly created rootfs PVCs.

Both fresh rootfs PVC Pods subsequently passed a Docker cold start on the
same revision 51 build. Ubuntu installed distribution `docker.io` 29.1.3;
Rocky installed Docker CE 29.10.2 from Docker's official CentOS 10 repo.
`systemctl start docker` made both services active, and `docker info` showed
`/var/lib/docker` with the `overlayfs` storage driver. Each daemon pulled
`ccr.ccs.tencentyun.com/afan-public/nginx:latest` at digest
`sha256:29cf9892ca1103e0b8c97db86f819fac1d9457b176bc77dd4f18ed2da4dd159f`
and started a named nginx child. Ubuntu published `18084:80`; Rocky
published `18085:80`. Curling each endpoint from the outer container
returned the nginx welcome page. Both child containers resolved the CCR
hostname and reached its HTTPS `/v2/` endpoint, which returned the expected
unauthenticated HTTP 401. The outer Pod UIDs remained
`f9859d04-e299-4891-a352-ec86259f03b0` and
`61b289b7-9555-4ec9-ade3-1f05ef48511f`, 2/2 Ready with zero restarts;
both original `/root` persistence markers survived package installation.
These tests did not yet recreate the Pods after Docker installation to check
automatic daemon startup and child recovery from the persistent data root.

### 218 Docker child mount propagation and PVC deletion (2026-12-16)

The Docker data-root recreation exposed a failure on revision 51. Ubuntu's
Pod deleted, but Rocky UID `61b289b7-9555-4ec9-ade3-1f05ef48511f` remained
in deletion after its running nginx child had created an overlay mount under
the host PVC's `special/var/lib/docker/rootfs/overlayfs` directory. Kubelet
repeatedly reported `UnmountVolume.TearDown ... Resource busy` for PVC
`pvc-0c2bcdb1-36dd-4355-9afd-b8b686b09e30`. The outer `/var/lib/docker`
mount was `shared`. Only the named test overlay mount was manually unmounted;
the next kubelet retry removed the Pod and the PVC was retained. The
replacement Pods automatically started their enabled Docker services,
retained the CCR image and `/root` markers, and manually restarted the
persisted nginx children.

`RunContainerMountHelper` had set every persistent special mount to
`MS_SHARED`. The experiment now sets `/var/lib/docker` to `MS_SLAVE`, keeping
Docker's child mounts from propagating back into kubelet's PVC mount while
leaving the other special paths unchanged. The targeted recovery test and
full `make test` passed. Static FS SHA-256
`d5910cd07e43128f7c757cba46278daba57ddc3bac0ebaf81612d0ac674e8722`
was staged directly on 218 and `sysrunc-fs` restarted. Existing Ubuntu and Rocky Pods
recovered `sysruncfs` reads, `running` systemd, and active Docker services.

Fresh Ubuntu UID `db706380-b567-44e5-8d89-5e4dd8f5d665` and Rocky UID
`7c205a96-6e96-4b8e-89d1-f536524b7fd9` both reported
`/var/lib/docker` propagation `private,slave`, active Docker, preserved
markers, two virtual CPUs, and `running` systemd. Their persisted nginx
children restarted and returned the welcome page on ports 18084 and 18085.
The host PVC mount trees had no overlay submounts while those children ran.
Deleting both outer Pods with the children still running completed without
manual cleanup; kubelet logged successful `UnmountVolume.TearDown` for the
Rocky PVC. Recreating both with the same PVCs produced new UIDs
`24affd20-4757-4d72-8173-cc8690867912` and
`6df56054-c213-4487-acf9-81dc2b04abe8`. Both were 2/2 Ready with
`running` systemd, active Docker, `private,slave` Docker mounts, the
original markers, and the retained CCR image. As expected for children
without a Docker restart policy, the nginx children need an explicit
`docker start` after the outer Pod is recreated. Both were explicitly
started, and their published endpoints again returned the nginx page after
the brief startup window.

The corrected FS was then packaged in local image
`docker.io/library/sysrunc-runtime-agnostic:it-218-docker-propagation-20261216`
(`sha256:9862d3c7246eb6d59fe2ebf4b275027310fcb914eb230ed86b6f39de3004ffe7`),
imported into 218's K3s containerd, and installed through Helm revision 53.
The installer logged `Done.` and the host `/usr/bin/sysrunc-fs` SHA-256
matched the candidate. Both retained Ubuntu and Rocky rootfs Pods remained
2/2 Ready with zero restarts. In each, systemd was `running`, Docker was
`active`, the named nginx child returned its welcome page on the published
port, `/proc/cpuinfo` showed two processors, `/proc/meminfo` showed 3 GiB,
and `cpu.max` was `200000 100000`. The temporary offline webhook
`failurePolicy` was restored to `Fail` after the upgrade.

On the installed revision 53, the Docker child was running in each rootfs
Pod when both named Pods were deleted. Deletion completed without a forced
delete or manual unmount. The host PID 1 mount table then contained zero
mounts for either dedicated PVC, including zero Docker overlay submounts.
The PVCs were retained and the same manifest was applied again. Ubuntu UID
changed from `24affd20-4757-4d72-8173-cc8690867912` to
`8f666ab2-095a-4cd5-aefc-b6df38986e84`; Rocky UID changed from
`6df56054-c213-4487-acf9-81dc2b04abe8` to
`d65cd3c6-d6c8-4d71-aadf-b48837314e0b`. Both new Pods became 2/2 Ready
with zero restarts, `running` systemd and active Docker. The original
`/root/sysrunc-no-runc-final-marker` values and CCR nginx image remained.
After an explicit `docker start`, both retained nginx children returned HTTP
200 on ports 18084 and 18085. `/proc/cpuinfo` and `/proc/meminfo` still
reported two CPUs and 3 GiB in both Pods.
In a further ten-second idle sample on the recreated Pods, PID 1 systemd
CPU ticks did not increase (Ubuntu 218→218; Rocky 209→209), so the reported
100% systemd CPU symptom did not recur in this installed-image test.

### 218 outer crun recheck after Helm revision 53 (2026-12-16)

The node-local `sysrunc-crun` handler still selected
`/usr/bin/sysrunc-oci-runtime-crun`, whose `.runtime` file selected
`/usr/local/bin/crun-1.30.1` (`crun version 1.30.1`). Four fresh, FS-enabled
Oowy Pods used that RuntimeClass: Ubuntu 22.04 and Rocky Linux 10, each
with `hostUsers` omitted and `hostUsers: false`. The current CRI sandbox
for every Pod matched its Kubernetes UID, reported `runtimeHandler:
sysrunc-crun`, and used the Sysrunc snapshotter. All four became 1/1 Ready
with zero restarts, seccomp mode 2, 14 real `sysruncfs` mounts, a readable
virtual hostname, working DNS, and PID 1 systemd. Rocky reported `running`
systemd in both modes.

The first two fresh Ubuntu Pods became Ready but reported `degraded` because
their image contained no SSH host keys; `ssh.service` failed `sshd -t`.
Their UIDs were `725036df-5b50-4ff7-ac2a-9f7c6fa25fb9` (omitted
`hostUsers`) and `5076f329-b199-41c5-ac68-c02976a56d64` (`false`).
Recreating only those named Pods with `ssh-keygen -A; exec /sbin/init`
changed the UIDs to `2a8218b3-1dc1-4fe3-ae47-faf727df12e8` and
`991d4e8b-d5fe-4768-80b7-37e92f0d9104`. Both then reported `running`
systemd, active SSH, zero failed units, and zero container restarts. The
Rocky omitted/false UIDs were `e21dc5ce-10bc-437f-a447-e27181d9614f`
and `976fc61b-0416-48b6-90ca-b6d5121d2b45`.

The four older, dedicated crun Oowy Pods with Docker survived revision 53:
each still had active Docker, a running CCR nginx child, 14 `sysruncfs`
mounts, and HTTP 200 on its published localhost port. Each child resolved
`example.com` and returned HTTP 200 from `http://example.com/`. An initial
network probe used `wget` and exited 127 because the CCR nginx image does
not contain that tool; rerunning with its installed `curl` passed in all
four combinations. The fresh four-Pod matrix validates new crun sandbox
startup; the Docker checks validate recovery of the older crun Pods across
the Helm upgrade, not fresh Docker package installation in the new Pods.

### 218 standalone K3s Deployment and host mount propagation (2026-12-16)

The `default/sysrunc-standalone-k3s-218` Deployment uses its own `local-path`
PVC, `hostUsers:false`, `runtimeClassName: sysrunc`, the rootfs sidecar, and
`rancher/k3s:v1.35.6-k3s1` with the native snapshotter. It has no `Ckm` or
k3k `Cluster` owner. The initial Pod UID
`a7e16b6c-89ec-4977-b835-be54fc79f950` reached 2/2 Running with an inner
Ready node. An inner BusyBox Pod with the default projected service account
volume reached Running and read its namespace. Inner Docker Hub pulls timed
out, so the exact pause and BusyBox images were imported from the host K3s
containerd into the inner containerd before this check.

The first candidate kept the extra `/run/k3s` special mount shared. Host
PID 1 mountinfo then showed 10 mounts under this test PVC's
`system/special/run/k3s`, including inner native-snapshotter rootfs binds.
The test PVC had zero host mounts under `system/special/var/lib/kubelet`.
This is a failed propagation check even though the inner Pod ran. The fix
adds `/run/k3s` to the `MS_SLAVE` special paths. Helm revision 55 installed
`sysrunc-fs` SHA256
`6afe0f8a26e897f9b2e2c8bac990217f4865ba2145e7b20b49c218a585312b4c`
on the host and completed with node label `sysrunc-runtime=running`.
The replacement Pod UID `9a859026-2e2b-4aee-87d3-6e9353ebd4b6` used CRI
handler `sysrunc`, reached 2/2 Running, and retained the marker under
`/var/lib/rancher/k3s`. Its `/run/k3s` mount showed `master:1` without a
`shared:` tag. The inner node again became Ready, and a new BusyBox Pod
with a projected service account volume reached Running and read its
namespace. Host mounts under the test PVC's `system/special/run/k3s`
declined from 10 to 1 during old-Pod teardown; the sole remaining entry
was the old inner `sysrunc-inner-projected` sandbox's `shm` mount. The new
inner Pod added no host mount entries under that path. The old inner Pod
was `Unknown`, and inner `crictl pods --id` reported its sandbox as
`SANDBOX_NOTREADY`. Deleting only that stale inner test Pod through the
new K3s API cleared the final host mount: the count reached zero. Before
this cleanup, the outer kubelet had repeatedly reported `Resource busy`
while unmounting the old outer Pod's PVC. The PVC and new inner test Pod
were retained.

### 218 standalone K3s registry mirror recheck (2026-12-16)

The standalone fixture now has its own ConfigMap with the mirror endpoints
from `w7panel/etc/registries.yaml`. Its startup command copies the projected
configuration to `/etc/rancher/k3s/registries.yaml` before K3s starts. The
218 Deployment rolled from outer Pod UID
`9a859026-2e2b-4aee-87d3-6e9353ebd4b6` to
`e4b1a225-fe19-4ca5-83f6-e1ae47bfcdc6` and reached 2/2 Ready with zero
restarts. The persistent marker under `/var/lib/rancher/k3s` retained its
value `2026-12-16T07:46:01Z`. Generated inner containerd
`certs.d/docker.io/hosts.toml` contained the configured
`registry.cdn.w7.cc` and `mirror.ccs.tencentyun.com` endpoints.

The inner CoreDNS `1.14.4`, local-path-provisioner `v0.0.36`, and
metrics-server `v0.8.1` image pulls succeeded after 44, 63, and 45 seconds,
respectively. All three inner system Deployments became 1/1 Available, and
the inner node was Ready. The previous disposable inner Pod, which used
`restartPolicy: Never`, became `Unknown` across the outer restart; it was
deleted by name. A new BusyBox Pod with a projected ServiceAccount volume
became 1/1 Running and read `default` from its namespace file. Host PID 1
mountinfo showed zero entries under this test PVC's `system/special` path
while the new inner Pod ran. This verifies the mirror-backed pull and the
recreated outer Pod on the 218 test cluster; it does not identify which
configured endpoint served each image.

### 218 standalone inner Deployment recovery (2026-12-16)

A separate inner BusyBox Deployment with the default projected service
account volume reached 1/1 Available before an outer restart. The outer
Deployment rolled from UID `4a3ac6f5-7c54-4b48-bf9e-615faa27392e` to
`2be99259-e22f-4e6d-ba49-e7fbdd6cb25c` and returned to 2/2 Ready with
zero container restarts. Its persistent K3s marker retained
`2026-12-16T07:46:01Z`. The inner test Deployment recovered to 1/1
Available; its Pod kept UID `2f83f5c1-2eed-41be-8145-3db536d5d137`,
restarted its container once, and again read `default` from the projected
namespace file.

Inner CoreDNS and local-path-provisioner were briefly `Unknown` after the
outer restart, then both returned to 1/1 Available with one additional
container restart. Metrics-server restarted twice more while its request
for the inner API Service at `10.53.0.1:443` timed out; it subsequently
became 1/1 Available and `kubectl top nodes` returned metrics. The host PID 1
mountinfo count under the test PVC's `system/special` path remained zero
with the inner Deployment running. This test demonstrates eventual workload
recovery; the temporary metrics-server API timeout remains observable during
the outer restart.

### 218 standalone inner Service and DNS (2026-12-16)

The inner projected-volume test Deployment now serves the namespace file via
BusyBox `httpd` on port 8080, with a dedicated ClusterIP Service on port 80.
The rollout created Pod `sysrunc-inner-projected-218-6dc7d6cdd9-66gkl` at
`10.52.0.6`; its old Pod completed termination. From the new Pod,
`nslookup sysrunc-inner-projected-218.default.svc.cluster.local` returned
Service IP `10.53.120.62`, and `wget` through that Service returned
`default`. The host PID 1 mountinfo count under the test PVC's
`system/special` path remained zero. This checks inner CoreDNS and Service
routing as well as the projected volume.

With that Service running, the outer Deployment was recreated again. Its new
Pod UID `cdcec750-24b7-433e-a114-20ddc68a6d49` reached 2/2 Ready with
zero restarts. The inner test Deployment and all three system Deployments
were briefly `Unknown`, then returned to 1/1 Available. The test container
restarted once and again fetched `default` through its ClusterIP Service.
`kubectl top nodes` returned metrics, the persistent marker retained
`2026-12-16T07:46:01Z`, and host PID 1 mountinfo still had zero entries
under this test PVC's `system/special` path.

### 218 standalone inner PVC persistence (2026-12-16)

The inner `local-path` provisioner bound dedicated PVC
`default/sysrunc-inner-pvc-218` to PV
`pvc-3b406c86-f7fd-4547-a67c-7dbbf185adc0`. Its BusyBox Deployment
reached 1/1 Available and wrote `/data/marker` with value
`2026-12-16T08:27:36Z`. The outer standalone K3s Pod was then recreated,
changing UID from `cdcec750-24b7-433e-a114-20ddc68a6d49` to
`1fdd3020-34f9-4b74-96c7-4e6945bb2346`. The inner PVC remained Bound;
its Deployment and the four other inner Deployments recovered to 1/1
Available. The marker value and projected-volume Service response remained
unchanged. Host PID 1 mountinfo under the outer test PVC's `system/special`
path remained at zero entries.

An independent rollout of only the inner PVC Deployment changed its Pod
from `sysrunc-inner-pvc-218-56c875c4f8-ppl49` to
`sysrunc-inner-pvc-218-86dcf5b8c-84sdz` (UID
`f25e5265-e636-4afc-a2fa-e805159efe6d`). The new Pod became Ready and
read the same `/data/marker` value. Both the inner and outer test PVCs were
retained.

### 218 host PID 1 systemd CPU and stale CKM mounts (2026-12-16)

The host PID 1 `systemd` stayed near 87%–100% CPU before cleanup. Its
`/proc/1/mountinfo` contained 18,331 `rootfs/special` entries, mostly from
three older, named test CKMs: `ckm-sysrunc-fresh-1125` (11,146),
`ckm-sysrunc-it-1123` (3,858), and `ckm-sysrunc-security-1125` (3,104).
A host `perf record` sample showed PID 1 processing mount units, paths, and
dependencies. The standalone K3s test PVC contributed zero host
`rootfs/special` mounts throughout this check. The mount accumulation and
the CPU drop after cleanup strongly implicate the stale propagated mounts;
the sample does not isolate the cost of each individual mount.

Only these three dedicated test CKMs were paused with `spec.pause: true`.
Their old Server Pods had exited, but retained shared PVC bind copies and
mount stacks beneath the PVC source paths. For those identified copies,
the shared bind was first changed to `rprivate`, then normally unmounted
with `umount -R`. Remaining mounts beneath each named PVC's
`rootfs/special` source path were then normally unmounted deepest first.
No lazy unmount was used, no business CKM was selected, and the three PVCs
`disk-vi9jk`, `disk-z4tt2`, and `disk-2jhpx` were retained.

The three targeted CKMs each reached zero host mounts. Total host
`rootfs/special` entries fell to 223 and total PID 1 mountinfo entries to
1,443. The first six two-second PID 1 `top` samples after cleanup were
0%, 16%, 19.4%, 7%, 18%, and 10.5%. A later six-frame sample ranged from
3.5% to 20% after its initial frame. This is a substantial reduction, but
PID 1 still consumes measurable CPU and 223 special mounts remain from
other workloads; neither was changed by this cleanup.

A later 218 recheck confirmed `spec.pause: true` on all three named CKMs,
all three PVCs Bound, and zero host mountinfo entries containing those PVC
IDs. The standalone K3s Deployment was 1/1 Available, its inner projected
Service returned `default`, its inner PVC marker remained
`2026-12-16T08:27:36Z`, and all five inner Deployments were Available.
The standalone test PVC still contributed zero host mount entries.

The follow-up host check listed about 1,373 systemd mount units. A separate
10-second `perf record -p 1` after cleanup captured 72 samples with no lost
samples. The visible hot paths included `mnt_reset_table` / `mnt_free_table`
and path comparison or lookup. This supports continued mount-table work as
part of the residual PID 1 CPU, but the short sample cannot attribute that
work to one remaining CKM or prove that all residual CPU is caused by mounts.
The temporary host perf data file was removed after inspection. A current
`sysrunc-crun` FS nginx Pod also remained Ready with zero restarts,
`Seccomp: 2`, and 14 `sysruncfs` mounts.

### 218 crun FS/seccomp with a private user namespace (2026-12-16)

The dedicated `sysrunc-crun` CRI handler uses the Sysrunc OCI adapter with
`/usr/local/bin/crun-1.30.1` (SHA-256
`86d1e6a0e76945975d3aebfab39cbc6a26eea15f1c3fc66b6776d19e5dc346a0`).
The existing no-userns FS nginx Pod was Ready with zero restarts, its CRI
sandbox reported `sysrunc-crun`, and it had the injected
`Localhost/sysrunc-fs.json` profile, `Seccomp: 2`, and 14 `sysruncfs` mounts.

A fresh named Pod from
`skills/sysrunc-runtime-validation/fixtures/crun-fs-seccomp-userns-218.yaml`
set `hostUsers:false`, FS and seccomp annotations, and no rootfs PVC. A
server-side dry run injected `Localhost/sysrunc-fs.json`. The live Pod UID
`bdfddd55-0447-4eb0-851c-6a5989b8a8eb` reached Ready; its current CRI
sandbox was `SANDBOX_READY` with handler `sysrunc-crun`. Inside nginx,
`/proc/self/uid_map` mapped container UID 0 to host UID 3087073280,
`Seccomp` was 2, mountinfo had 14 `sysruncfs` entries, virtual
`/proc/sys/kernel/hostname` returned the Pod name, and local HTTP returned
200. After more than 30 seconds the UID and zero restart count were
unchanged, and the virtual read and HTTP 200 still passed. Host PID 1
`rootfs/special` mounts remained at 223. This proves the installed 218 crun
adapter and webhook path for this focused workload; it does not replace the
two-image systemd and Docker matrix. The disposable Pod was deleted after
the check; it had no PVC.

### 218 hostUsers false interactive exec matrix (2026-12-16)

The existing bounded Ubuntu 22.04 and Rocky Linux 10 resource Pods under
the default runc handler and `sysrunc-crun` were all Ready with
`hostUsers:false`. An interactive `kubectl exec -it` shell was opened in
each of the four app containers. Each shell received a command through
stdin, reported both stdin and stdout as terminals, printed its distinct
marker, and returned `stty size` as `24 80`. All four sessions exited zero.
Afterward, all four Pods remained Ready with zero app restarts. Their UIDs
were `39846a22-7dd9-40d4-9263-0e5865582222` (Ubuntu/default),
`9f069f24-0700-443a-aa4e-4de56924991c` (Rocky/default),
`9ce55822-171d-4a97-b9e3-5235ce7a6beb` (Ubuntu/crun), and
`60df357d-be05-4fa4-b88a-e72bf7f119fb` (Rocky/crun). This checks live
Kubernetes exec input and PTY setup, but does not exercise a live resize
event from the kubectl client. The separate OCI real-FUSE test above covers
the adapter's terminal resize path.

A PTY-driven `kubectl exec -it` check then changed the client terminal size
while the remote shell was still running. The default-runc Ubuntu Pod and
`sysrunc-crun` Rocky Pod each reported `24 80` before the resize and
`40 100` afterward in the same session, with exit status zero. This checks
the live Kubernetes resize stream through both installed handlers. The
reusable helper is
`skills/sysrunc-runtime-validation/scripts/check-tty-resize.py`; it was run
successfully on both named Pods. A resize was not repeated for the other two
image/runtime combinations because both handlers had already passed the
same interactive input check.

Two host PID 1 mountinfo snapshots taken ten seconds apart during the same
check contained 1,443 and 1,438 entries. The `rootfs/special` count stayed
at 223; there were no new mount IDs and five removed entries from normal
projected-volume, CNI, and containerd teardown. This narrow window found
no renewed special-mount propagation. The local snapshot files were removed.

### 218 isolated real-FUSE recovery and pidfd checks (2026-12-16)

`go test ./recovery -count=1` passed locally. The current source was compiled
as a `fs/recovery` test binary with SHA-256
`b8bf5ba057f0abf9ef1165becae67042bd94fbcd2f12de5b52c3ce1e2fb5c20e`.
The 218 offline-agent Pod had `/dev/fuse` and privileges, but its own root
did not contain `fusermount3` and its mount namespace lacked tracefs. The
first two attempts stopped on those prerequisites, before recovery
assertions. The host root and mount namespace had both prerequisites, so
the same binary was run through `nsenter -t 1 -m -p -r`. Its
`TestMountRecoveryPrivileged` case unshared a child mount namespace and
passed in 2.58 seconds. It covers disconnected FUSE faults, concurrent
fault deduplication, batch repair, retained mount flags, and stale open
descriptors in that isolated namespace. The host `sysrunc-fs` service was
not restarted.

Local `go test -race -v ./ipc` with the five exit-watcher cases passed:
cleanup after init exit, registration, checkpoint retry, explicit unregister,
and stale watcher versus reused container ID. The targeted seccomp test for
an unknown exec listener's separate init pidfd also passed under `-race`.
After the host kernel test, `sysrunc-fs` was active, the standalone K3s
Deployment was Available, and host PID 1 still had 223 `rootfs/special`
mounts. Test binaries were removed from local, Pod, and host `/tmp` paths.
These checks narrow the recovery risk but do not establish full daemon
restart behavior or pidfd cleanup for live Kubernetes containers.

### 218 controlled FS restart and live container cleanup (2026-12-16)

Before the restart, all 35 existing FS-annotated Pods were Ready. A fresh
`hostUsers:false` crun nginx Pod was added from the dedicated fixture; UID
`8d3f3c6e-0a20-42c4-85de-e44ed7375524`, app container ID beginning
`b74092ba3cd3`, and sandbox ID beginning `5de655ec405a`. It had zero
restarts, 14 `sysruncfs` mounts, and a readable virtual hostname. The host
FS PID was 3266574 and its systemd FD Store count was 90.

A controlled `systemctl restart sysrunc-fs` changed the FS PID to 1182573.
Recovery scanned 82 candidates in 9.675 seconds and recorded 202 attempts,
155 successes, 44 unsupported attempts, three old-FD events, zero stopped
tasks, and **zero repair failures**. The service was active, with no
error-priority journal entries in the restart window. All 35 baseline FS
Pods retained their UIDs, Ready states, and exact restart counts. The test
Pod also kept its UID and zero restarts, read its virtual hostname, and
returned HTTP 200 after recovery. The bounded default-runc Ubuntu and
crun Rocky probes still read two virtual CPUs and 3145728 kB MemTotal.

Those two older probes reported systemd `degraded`, but their failed mount
units date to their original starts on December 15 and 14, respectively;
Ubuntu's failed SSH unit also dates to December 15. Two newer
`hostUsers:false` Ubuntu/Rocky Pods remained systemd `running`, Ready, and
at zero restarts. In the newer Ubuntu Pod, `systemd-resolved` PID 318 gained
zero CPU ticks over ten seconds after the FS restart.

The disposable test Pod was then deleted. FS logged successful
unregistration of both `b74092ba3cd3` and `5de655ec405a`; the systemd FD
Store count fell from 90 to 88. The outer standalone K3s Deployment and all
five inner Deployments remained Available, while host PID 1 still had 223
`rootfs/special` mounts. Four post-restart PID 1 `top` frames were 0%, 6.5%,
31%, and 12.4% CPU; the prior sustained near-100% pattern did not recur in
that sample. Local status snapshots were removed. This checks
one graceful host daemon restart and live Kubernetes container cleanup; it
does not prove recovery from an unclean exit or repair of already-open FUSE
descriptors.

### 218 isolated seccomp FD Store exit and restart (2026-12-16)

The running host `sysrunc-fs` process had no
`SYSRUNC_FD_BROKER_SOCKET` environment variable. Its dirty checkpoint
therefore cannot be used for broker-backed crash adoption. The shared host
service was left running with its 35 FS workloads. Local `-race` tests passed
for dirty checkpoint validation, rejection of uncheckpointed mount data,
legacy checkpoint path migration, and broker FD retention across a client
close.

The current `fs/seccomp` test binary (SHA-256
`017543402ed93f66aa583a229e8a9aa950eb153e854c2346b7f83b93d2844a24`)
was run in a dedicated transient host systemd unit
`sysrunc-fdstore-probe-218.service`. That unit had a bounded restart policy,
`KillMode=process`, `FileDescriptorStoreMax=16`, and
`FileDescriptorStorePreserve=yes`. `TestSystemdFDStoreRestart` first created a
real seccomp notification, stored its listener, and exited with status 23
while the request was pending. The journal showed one scheduled restart.
The second process received the stored listener, answered the request with
value `424242`, and passed; its tracee also passed. The test wrote
`pending seccomp request survived service restart; store cleaned`, and the
final unit state was inactive/success with FD Store count zero and no tracee
process. The transient unit unloaded and all temporary binaries and files
were removed. Host `sysrunc-fs` remained active, the standalone K3s
Deployment remained Available, and all 35 FS-annotated Pods were Ready.

This validates the isolated systemd seccomp listener handoff after an
unclean manager exit. The shared host service had no broker at this stage.

### 218 isolated broker-backed FS crash recovery (2026-12-16)

`TestOCIRealFuseBrokerCrash` ran in private mount and PID namespaces through
the offline-agent Pod. It mounted private tmpfs instances at `/run/sysrunc`
and `/dev/shm`, then started its own FD broker, FS daemon, and OCI container
using real `/dev/fuse`. The test waited for a dirty checkpoint, sent SIGKILL
only to its own FS process, restarted FS, and read virtual files in the same
container. The host `sysrunc-fs` service was not interrupted.

The test passed with both `/usr/bin/sysrunc` (upstream runc) and
`/usr/local/bin/crun-1.30.1`. In each run the container kept its OCI PID,
the broker survived the FS crash, the post-restart virtual read succeeded,
and recovery metrics reported one scan candidate, one repair attempt, one
success, and zero failures. The two runs finished in 3.57 and 3.42 seconds.
The host FS service remained active and no test FS process remained afterward.
This proves broker-backed recovery in an isolated real-FUSE container for
both upstream runtimes; it does not prove an unclean restart of the shared
218 host service with its existing Kubernetes Pods.

The broker startup path now holds an advisory lock, rejects a live broker or
a non-socket path, and reclaims a stale Unix socket left by SIGKILL. The
three focused broker tests passed locally under `-race` and from a test binary
run on the 218 host. Before the host switch, `sysrunc-fs` used systemd FD
Store with 89 retained listeners and no broker socket. Switching it to
broker mode required a checked handoff of those listeners.

### 218 isolated systemd-to-broker listener migration (2026-12-16)

The FS startup path now accepts systemd activation listeners when
`SYSRUNC_FD_BROKER_SOCKET` is set. It validates their names and descriptor
types, confirms they match systemd's FD Store, copies every listener to the
broker, and only then removes the systemd copies. The existing systemd-only
path remains available.

The `TestSystemdFDStoreRestart` binary ran in a bounded transient systemd
unit with a real pending seccomp notification. With a separate test broker,
the first process exited with status 23; the restarted process migrated the
listener, answered the request with `424242`, and left both stores empty.
The same binary also passed the original systemd-only restart path. In a
third run the broker was deliberately absent: migration failed while systemd
still held one listener. Starting the broker and restarting that same unit
completed the pending request and emptied both stores. The transient units
and temporary files were removed; the shared host FS service was untouched.
This verifies listener handoff and retry, not the host unit configuration or
full FUSE recovery after a shared-service crash.

### 218 installed host broker and unclean FS restart (2026-12-16)

The experimental host units now start an independent broker before FS and
keep it running across ordinary `sysrunc.service` restarts. A transient
systemd dependency test found that the old `BindsTo=sysrunc-fs.service`
stopped the parent unit when FS was SIGKILLed, even though FS restarted.
Changing that dependency to `Wants=` kept both units active after the FS
restart. The broker's `Type=notify` readiness was also verified in a
transient unit on 218. `systemd-analyze verify`, the host installer Bats
suite, and targeted Go tests passed before the installed-host test.

The host's original FS binary and units were backed up. A source-built
`sysrunc-fs` binary (SHA-256
`3dedc97b8eefe0b03e65b5f244e86c644b9ac1bc45ec6ff46ada357b763219ce`)
and the three experimental units were installed directly on 218; this was
an installed-node source test, not a published image or Helm upgrade. Before
the switch, all 35 FS-annotated Pods were Ready, FS PID was 1182573,
systemd FD Store held 89 listeners, and host PID 1 had 223 `rootfs/special`
mounts. A controlled `systemctl restart sysrunc` started broker PID 4150031
and FS PID 4150053. Systemd FD Store fell to zero while the broker reported
89 listeners. The recovery scan had 80 candidates, 199 attempts, 153
successes, 44 unsupported attempts, two old-FD events, and zero failures.
All 35 Pods kept their exact UIDs, Ready states, and restart counts.

After a fresh dirty checkpoint showed 80 containers, only the FS main
process was sent SIGKILL. Systemd automatically restarted FS as PID 75736
(`NRestarts=1`); broker PID 4150031 and its 89 listeners stayed unchanged.
The new FS again scanned 80 candidates and reported 199 attempts, 153
successes, 44 unsupported attempts, two old-FD events, and zero failures.
All 35 Pods kept their UIDs, Ready states, and restart counts immediately
and after a 30-second stability window. Existing crun nginx, Ubuntu systemd,
and Rocky Linux systemd Pods read their virtual hostnames; nginx returned
HTTP 200; both systemd instances reported `running`. `sysrunc.service`
remained active, host `rootfs/special` mounts stayed at 223, and FS and
broker had no error-priority journal entries in the restart window.
Over a separate ten-second sample after recovery, PID 1 in both fresh
systemd Pods accumulated zero CPU ticks; this sample found no sustained
container-systemd CPU loop.

This proves one unclean restart of the installed host FS with existing
Kubernetes workloads and a live broker. It does not establish recovery after
the broker process itself dies, or validate a published installer image.

After the crash test, a new no-PVC `hostUsers:false` crun nginx Pod was
created from the skill fixture. Server-side dry run injected
`Localhost/sysrunc-fs.json`. Its current CRI sandbox reported handler
`sysrunc-crun` and matched Pod UID
`e14ba903-7556-4851-b224-5fc2121993d5`. The app had a nonidentity UID
map (`0 → 543948800`), `Seccomp: 2`, 14 `sysruncfs` mounts, a readable
virtual hostname, and HTTP 200. It remained Ready at zero restarts over a
30-second window. Broker listeners rose from 89 to 91, then returned to 89
after the named Pod was deleted and FS logged both unregistrations. This
also checks fresh registration and cleanup on the broker-enabled host.

### 218 local-image Helm upgrade after broker installation (2026-12-16)

The installed-node source test above was followed by a Helm installer-path
check. A local image, `docker.io/library/sysrunc-runtime-agnostic:it-218-broker-36c10a1`
(image ID `sha256:fd20d984e5807ce93bf6264186527b95928e3713645f091594e245f2131c383b`),
was built with the current `deploy/` files and the already-tested FS binary.
Its other six binaries were copied from the previously installed image and
matched the host, so the installer would not replace unrelated runtimes.
The image was imported into the 218 K3s containerd store. Helm upgraded
`default/w7panel-sysrunc` from revision 55 to 56 with the existing values and
only `installer.image.tag` changed. The installer and admission Pods both ran
the imported image ID. The installer completed, and the broker, FS, parent,
and snapshotter services stayed active. The broker and FS PIDs remained
`4150031` and `75736`; the installed FS SHA-256 remained
`3dedc97b8eefe0b03e65b5f244e86c644b9ac1bc45ec6ff46ada357b763219ce`.

All 35 pre-existing FS Pods retained their UIDs, Ready states, and restart
counts immediately and after more than 30 seconds. The existing crun nginx
Pod still read a virtual hostname and returned HTTP 200; fresh Ubuntu and
Rocky Linux systemd Pods both read virtual hostnames and reported `running`.
The broker retained 89 listeners and the host had 223 `rootfs/special` mounts.
A new disposable `hostUsers:false` FS Pod, `sysrunc-broker-image-crun-218`,
was admitted with `Localhost/sysrunc-fs.json`. Its current CRI sandbox used
`sysrunc-crun` and matched Pod UID
`82c16a6b-56d0-4422-87c9-4f8a78d45f36`. The app had a nonidentity UID
map (`0 → 1426653184`), `Seccomp: 2`, 14 `sysruncfs` mounts, a readable
virtual hostname, HTTP 200, and no restart after more than 30 seconds. Broker
listeners rose to 91, then returned to 89 when the disposable Pod was deleted.
The FS journal had no error-priority entries during this check.

This validates a locally imported image and Helm upgrade against an already
broker-enabled host. Because the installed binary and units were staged
before the upgrade, it does not prove first-time broker migration by the
image installer. It is not a published-image result.

### 218 unit-only installer update and broker precheck fix (2026-12-16)

The Helm check above exposed a same-version update gap: the installer
compared binary and operational settings but did not compare systemd unit
files. A changed broker or FS unit could therefore be skipped. The installer
now renders its expected units, compares their hashes with the installed
units, and requests an update if any differ. Unit-only updates restart the
services without deleting `runtimeClassName: sysrunc` Pods; binary or runtime
configuration updates retain the existing Pod-refresh behavior. The 218
installer image has `sha256sum` but no `cmp`, so the comparison uses SHA-256.

The first local unit-only image deliberately added one broker-unit comment.
Helm revision 57 detected the changed unit, but the upgrade precheck treated
the broker-enabled FS's zero systemd FD Store as a legacy FS. It attempted to
validate a legacy Pod migration and stopped before deleting any Pod because
one old CKM Pod referenced a missing ReplicaSet. The broker and FS remained
active, and all 40 tracked Pods kept their UIDs, Ready states, and restart
counts. Helm was rolled back to revision 56, producing revision 58.

The precheck now recognizes a live broker through the running FS process's
`SYSRUNC_FD_BROKER_SOCKET` environment, an active broker unit with a valid
PID, and the host broker socket. It accepts zero systemd-stored listeners in
that mode. If FS expects the broker but it is unavailable, the precheck
stops before changing Pods or services. A read-only check inside the 218
installer container confirmed `legacy_fs_migration_required=false` with
FS mounts present after the fix.

A corrected local image,
`docker.io/library/sysrunc-runtime-agnostic:it-218-broker-unit-detect-fix-20261216`
(image ID `sha256:6635eea42855657aea52f8ce6fd4713c8bf11facbed02fb87d8b177285ef9905`),
changed only the installer script and broker-unit comment relative to the
previous local image. Helm revision 59 ran that image and completed the unit
update. The broker PID stayed `4150031` with 89 listeners; FS restarted as
PID `2435143` and reported 80 scan candidates, 199 attempts, 153 successes,
44 unsupported attempts, two old-FD events, and zero failures. The installed
broker unit hash changed from `df79ea3dde9f10349d86a6ff7aa1974ad7f99729cfa56323741453ff1c5e7e7c`
to `c66ffd84998fd41f630c8b1bab597d1534764b816849bb537956eca41778b7fc`.
K3s containerd configuration was unchanged and K3s was not restarted.

All 35 FS Pods and five additional `sysrunc` RuntimeClass Pods kept their
UIDs, Ready states, and restart counts immediately and after more than 30
seconds. Existing crun nginx and Ubuntu/Rocky systemd Pods read virtual
hostnames; nginx returned HTTP 200 and both systemd instances reported
`running`. Host `rootfs/special` mounts stayed at 223, and the FS/broker
journals had no error-priority entries. A new disposable `hostUsers:false`
crun FS Pod was admitted with `Localhost/sysrunc-fs.json`; its current sandbox
used `sysrunc-crun` and matched UID
`abc79b5b-98e4-43e8-8660-f8c446d692d3`. It had a nonidentity UID map,
`Seccomp: 2`, 14 `sysruncfs` mounts, a virtual hostname, HTTP 200, and zero
restarts after more than 30 seconds. Its broker listeners rose from 89 to 91
and returned to 89 on deletion. All 25 host-installer Bats cases and shell
syntax checks passed. This is a locally imported image check on an already
broker-enabled host; first-time migration from systemd FD Store to broker
through the image installer remains untested.

The installer precheck now counts retained seccomp listener descriptors in
the live broker before stopping an FS that has existing mounts and no
systemd-stored listeners. A broker service can be restarted with an empty
listener map while its socket and unit are both active; allowing an FS
restart in that state would lose recovery data. The precheck refuses the
upgrade if the count is zero. Inside the running 218 installer container,
the pending script's read-only precheck found 89 broker listeners, existing
FS mounts, and `legacy_fs_migration_required=false`. An isolated host-script
test also confirmed that an old session-recovery FS with 89 listeners in
systemd FD Store and no broker can pass the first-install precheck without
draining Pods. The zero-listener and unavailable-broker cases fail before
mutation. All 26 host-installer Bats cases and shell syntax checks passed.
The actual first-time image-installer migration with live Kubernetes Pods
remains untested.

### 218 FS-only binary upgrade without Pod deletion (2026-12-16)

The installer previously treated every changed host binary as requiring
deletion of `runtimeClassName: sysrunc` Pods. It now distinguishes an
`sysrunc-fs`-only binary change from changes to the OCI runtime and other
host binaries. FS-only changes still update and restart the service, but
existing Pods remain in place for FUSE recovery. A mixed FS and OCI binary
change retains the Pod-refresh rule. The host-installer Bats suite has 27
passing cases, including both classifications; targeted `fs/cmd/sysrunc-fs`
and `fs/seccomp` Go tests passed.

A local test image,
`docker.io/library/sysrunc-runtime-agnostic:it-218-fs-only-upgrade-20261216`
(image ID `sha256:07ad94594a4f8035e17184a280f5fe115934b496336ebd1d0b180b6710920ae2`),
used the updated installer script and a source-built FS binary that differed
in build metadata only. Its FS SHA-256 was
`08627dc00893a0da62d17b4c89a3206560029ec71bdbd0e758fe8b890c092635`;
all six other packaged binary hashes matched the 218 host exactly. Helm
revision 60 detected only `sysrunc-fs` as changed, installed that binary,
and completed without deleting a `sysrunc` Pod or restarting K3s. The broker
kept PID `4150031` and 89 listeners while FS restarted as PID `3439051`.
The recovery scan found 80 candidates, 199 attempts, 152 successes, 45
unsupported attempts, two old-FD events, and zero failures.

The 35 existing FS Pods and five additional `sysrunc` RuntimeClass Pods kept
their exact UIDs, Ready states, and restart counts immediately and after
more than 30 seconds. Existing crun nginx, Ubuntu systemd, and Rocky Linux
systemd Pods read virtual hostnames; nginx returned HTTP 200 and both
systemd instances reported `running`. Broker listeners stayed at 89, host
`rootfs/special` mounts stayed at 223, and FS/broker had no error-priority
journal entries. A new disposable `hostUsers:false` crun FS Pod used
`Localhost/sysrunc-fs.json`; its current sandbox handler was `sysrunc-crun`
with matching UID `a8fbd8d4-d982-4f99-800c-a4f3da007be9`. It had a
nonidentity UID map, `Seccomp: 2`, 14 `sysruncfs` mounts, a virtual hostname,
HTTP 200, and zero restarts after more than 30 seconds. Its broker listener
count rose from 89 to 91, then returned to 89 when it was deleted. This
proves the locally imported image's FS-only upgrade path on the already
broker-enabled 218 host; it does not prove a published image or first-time
systemd-FD-Store-to-broker migration by the image installer.

The first FS-only check kept `SYSRUNC_VERSION=0.1.12`. A normal release also
changes that version, and the old installer treated the version difference
alone as a reason to delete `sysrunc` Pods. The precheck now evaluates kernel,
operational config, binary hashes, rendered units, and version separately.
Version changes still request installation; only kernel/config changes or a
non-FS host binary change request a Pod refresh. Bats now has 28 passing
cases, including version-plus-FS and version-plus-OCI classifications.

A second local image,
`docker.io/library/sysrunc-runtime-agnostic:it-218-fs-version-upgrade-20261216`
(image ID `sha256:b9a36bdab7b03be4895386a597ec2be535cfce70e42ea979548916eb9046a735`),
set `SYSRUNC_VERSION=0.1.13` and contained a source-built FS binary with
version/build metadata changed to SHA-256
`3a035b19d1120f906aae48073f23ec1215cb16236b740762b22f026f1d005ad4`.
The other six binary hashes matched the host. Helm revision 61 detected both
the version and FS changes, installed them, and did not delete a Pod or
restart K3s. FS recovery recorded 80 candidates, 199 attempts, 152
successes, 45 unsupported attempts, two old-FD events, and zero failures.
All 40 tracked Pods kept their UIDs, Ready states, and restart counts after
more than 30 seconds; virtual reads, Ubuntu/Rocky systemd, nginx HTTP 200,
and the broker's 89 listeners remained healthy.

The test version was then restored to `0.1.12-0` through a third local image,
`it-218-fs-version-restored-20261216` (image ID
`sha256:a621647a2be2ac94f875b14e3cbfa253d1b90fbac02beddb7c3edb12f9cf626c`).
Helm revision 62 again changed only the version and FS binary, completed
without Pod deletion or K3s restart, and restored the FS hash to
`08627dc00893a0da62d17b4c89a3206560029ec71bdbd0e758fe8b890c092635`.
Recovery reported 80 candidates, 199 attempts, 150 successes, 47 unsupported
attempts, two old-FD events, and zero failures. All 40 tracked Pods kept
their UIDs, Ready states, and restart counts after another 30-second window;
existing virtual reads, systemd, HTTP 200, 89 broker listeners, and 223 host
`rootfs/special` mounts passed. A fresh disposable `hostUsers:false` crun FS
Pod used `Localhost/sysrunc-fs.json`, had matching sandbox UID
`ee8bddb5-4c8a-4337-8500-ec5b5ab80302`, a nonidentity UID map,
`Seccomp: 2`, 14 `sysruncfs` mounts, a virtual hostname, HTTP 200, and zero
restarts after more than 30 seconds. It was deleted and broker listeners
returned to 89. This proves the local-image version-plus-FS classification
and restoration path on 218; the actual release image is still unpublished.

### 218 Docker regression after FS-only release upgrade (2026-12-16)

After Helm revision 62 restored the test release to `0.1.12-0`, the existing
`hostUsers:false` FS-enabled Ubuntu and Rocky Linux system containers were
checked separately. The Ubuntu Pod
`sysrunc-oowy-ubuntu-default-218-5656794c6f-j5jpp` retained UID
`ba454c44-8557-4ba1-82f9-8d6e92ee34a1`; the Rocky Pod
`sysrunc-oowy-rocky-docker-recheck-218` retained UID
`5b4c4ca8-549b-4976-ba6d-8fed70212ce5`. Both were Ready with zero
restarts, had 14 `sysruncfs` mounts and readable virtual hostnames, and ran
`dockerd` through active, enabled `docker.service`. Both Docker daemons used
their own `/var/lib/docker-vfs` data root with the `vfs` driver.

Inside each Pod, `docker pull ccr.ccs.tencentyun.com/afan-public/nginx:latest`
reached the registry and confirmed digest
`sha256:29cf9892ca1103e0b8c97db86f819fac1d9457b176bc77dd4f18ed2da4dd159f`.
A separate disposable nginx child used Docker's `runc` default runtime,
reported 14 `sysruncfs` mounts and a readable `/proc/cpuinfo`, resolved
`example.com`, and received HTTP 200 from `http://example.com/`. The Ubuntu
child's published `127.0.0.1:18084` and Rocky child's `127.0.0.1:18085`
both returned HTTP 200 from their outer Pods. The named test children were
stopped and removed; the outer Pods kept the same UIDs, Ready states, and
zero restart counts, and the broker returned to 89 listeners. This checks
the existing L0 Docker workloads after the local-image FS upgrade, not a
published release or a fresh Docker data-root persistence cycle.

### 218 systemd CPU sample after FS-only upgrades (2026-12-16)

The `hostUsers:false` Ubuntu and Rocky FS systemd Pods stayed Ready with the
same UIDs and zero restarts. Over a 12-second sample, PID 1 gained zero CPU
ticks in both Pods; Ubuntu's `systemd-resolved` PID 4379 also gained zero.
Their cgroup `cpu.stat usage_usec` increased by 22,232 and 24,925 µs,
respectively. This sample found no sustained container-systemd CPU loop
after the repeated FS service restarts.

Host PID 1 was sampled separately for 60 seconds with `CLK_TCK=100`. It
gained 747 ticks, or 7.47 CPU seconds (12.5% of one core on average); six
10-second windows ranged from 9.4% to 17.7%. A separate 10-second `perf`
sample captured 77 systemd samples and showed mountinfo parsing, mount-path
comparison, and device/mount event handling among the active call paths.
Host PID 1 had roughly 1,440 mountinfo entries and 1,373 systemd mount
units during the check. The mountinfo count changed by four over one 10-second
interval. A later before/after mountinfo diff showed six removed mounts,
including containerd rootfs, a CNI network namespace, and a projected
Kubernetes volume, belonging to the every-minute
`metrics-traffic-traffic-workloads` Job Pod. This identifies one source of
mount events; it does not establish that the Job alone accounts for host
systemd's CPU use. No host systemd units were failed, and no unit or workload
was changed for this diagnostic.

### Installer component health gate (2026-12-16)

The installer previously checked only `sysrunc.service` after restart. Its
`Wants=sysrunc-fs.service` dependency allows the wrapper to remain active if
FS or its FD broker fails, so the installer could report success and continue
to Pod refresh without a working FS. `start_sysrunc` now requires the wrapper,
broker, FS, and the snapshotter when enabled to be active before proceeding.
The host coexistence Bats suite passed 31 cases, including failed-broker,
failed-FS, failed-snapshotter, and healthy-component paths; `bash -n` and
`git diff --check` passed.
On 218, all four corresponding installed units were active, and the existing
`hostUsers:false` Ubuntu/Rocky systemd Pods remained Ready with zero restarts,
virtual `sysruncfs` `/proc/cpuinfo` reads, and zero PID 1 CPU ticks over 12
seconds. This is a source-level installer gate and installed-component check;
the full first-time image-installer handoff from systemd FD Store to the broker
still needs an isolated installation with live listeners.

### 218 installed health gate and Helm readiness (2026-12-16)

The local image `it-218-installer-health-b17acbd` (image ID
`sha256:dcf0809f53938552a53a0de157e8420f709e960022156e19286e63528912a731`)
packaged the committed installer script, SHA-256
`5750263f9fe8acac00b97ca241e91e456766710468852d7281b60a485b9bef59`,
and the unchanged installed FS binary, SHA-256
`08627dc00893a0da62d17b4c89a3206560029ec71bdbd0e758fe8b890c092635`.
One comment in the FS unit triggered a unit-only update. Helm revision 63
completed the host install with no K3s restart or Pod deletion. The wrapper,
broker, FS, and snapshotter services all became active; the broker kept PID
`4150031` and 89 listeners, and systemd FD Store stayed empty. The recovery
scan reported 80 candidates, 199 attempts, 151 successes, 46 unsupported,
one old-FD event, and one failed attempt. That attempt targeted PID `1757838`
in the still-running Ubuntu Pod sandbox
`2d8e030bd41a306925172762a114830212c9ed87ea11e5ca8da29a37fca57a31`.
The PID had exited by inspection time, and a later recovery log for the same
sandbox succeeded on another PID. The `crictl inspect` NotFound response
was for a sandbox ID passed to the container-inspection command; it does not
show that the sandbox disappeared. The exact source of this single failed
attempt is unproven, but the Ubuntu Pod's subsequent virtual reads and systemd
state passed. The 40 pre-existing FS or `sysrunc` Pods preserved their
UIDs, Ready states, and restart counts. Existing Ubuntu/Rocky systemd Pods
reported `running`, and an existing crun nginx Pod returned HTTP 200.

A new disposable `hostUsers:false` crun Pod,
`sysrunc-installer-health-crun-218`, received container-level
`Localhost/sysrunc-fs.json` on server-side dry-run. Its actual sandbox UID
matched Pod UID `bdbec3c8-00ac-4bf2-82cb-0953d3f50dc2`; containerd's
sandbox runtime options selected `/usr/bin/sysrunc-oci-runtime-crun`, whose
`.runtime` file selected `/usr/local/bin/crun-1.30.1`. It had a nonidentity
UID map, `Seccomp: 2`, 14 `sysruncfs` mounts, a virtual hostname, HTTP 200,
and zero restarts after more than 30 seconds. `crictl inspectp` returned
NotFound for this `SANDBOX_READY` ID, so containerd's sandbox info provided
the binary identity. A later comparison found the same `inspectp` NotFound
on Ready default-runc and `sysrunc-crun` sandboxes, so this is not specific
to the Sysrunc handler. An explicit `/run/k3s/containerd/containerd.sock`
CRI endpoint produced the same error, while `k3s ctr -n k8s.io containers
info` found the Ready default-runc sandbox and its matching Pod UID. The
test Pod was deleted, and the broker returned to 89 listeners. This is a
local-image installed-node check, not a published
artifact or first-time systemd-FD-Store-to-broker migration.

Helm revision 63 exposed another acceptance gap: `--wait` returned while the
host installation was still running because that mode had no readiness probe.
The host installer now creates `/tmp/sysrunc-install-complete` only after
reconciliation succeeds, and the chart probes that file. The local image
`it-218-installer-ready-b17acbd` (image ID
`sha256:60eaa314a3ddc6669ecf0760d51d1d5c6a03e0f996eb37a1c333dbb765f56244`)
packaged the marker script with SHA-256
`16021947efff6263d3941839b076602916bb5014aa386caefb33557160410114`.
Helm revision 64 returned with `Done.` in installer logs, the marker present,
and the installer container Ready under its new probe. The log timestamp for
`Done.` was `12:57:54.683Z`; Pod Ready transitioned at `12:57:56Z`.
This script-only
upgrade did not restart the host components. All 40 pre-existing Pods again
matched the original UIDs, Ready states, and restart counts; FS and broker
remained active, and both existing `hostUsers:false` systemd Pods read their
virtual `/proc/cpuinfo` and reported `running`.

### Isolated installer sequence with a pending systemd listener (2026-12-16)

An isolated Docker container from
`registry.cdn.w7.cc/oowy/systemd:ubuntu-26.04` ran systemd 259 in a private
cgroup namespace. The first attempted CentOS Stream 9 container had systemd
252, which rejected `FileDescriptorStorePreserve=yes` and could not represent
the installed 218 unit. Both disposable containers were removed afterward.

The existing `TestSystemdFDStoreRestart` binary was linked statically
(SHA-256 `c2202b31616ba9ae42e139f504efdb618d88b666961965f43f2278c9f9dae02b`)
to run under the isolated Ubuntu manager. Its old `sysrunc-fs.service`
created a real pending seccomp `getppid` request, exited, and left one
listener in systemd FD Store with no tracee result. The test used
`KillMode=process`, `NotifyAccess=main`, and FD Store preservation. The
current installer script (SHA-256
`16021947efff6263d3941839b076602916bb5014aa386caefb33557160410114`)
then ran its actual `install_sysrunc` stop/copy/start sequence against that
isolated manager. The replacement unit started the broker using the same FS
binary hash installed on 218,
`08627dc00893a0da62d17b4c89a3206560029ec71bdbd0e758fe8b890c092635`.
The pending syscall returned `424242`; the test reported
`pending seccomp request survived systemd-to-broker migration; both stores cleaned`.
The wrapper, FS, and broker units were active, systemd FD Store was zero,
and the broker held zero listeners after test cleanup.

The lab used a one-shot FS test unit and stubbed unrelated sysctl writes and
non-FS binary payloads. It proves the real installer component stop/copy/start
ordering can hand off a live seccomp listener. It does not cover the complete
image installer entrypoint, a live FUSE mount, or first-time migration of
Kubernetes Pods; those remain separate installed-node acceptance gaps.

### 218 post-upgrade systemd and nested Docker regression (2026-12-16 to 2026-12-17)

After Helm revision 64, the existing `hostUsers:false` Ubuntu and Rocky FS
systemd Pods each gained zero PID 1 CPU ticks over 12 seconds. Their cgroup
CPU usage rose by 5,936 and 18,219 µs, respectively; both still reported
`systemctl is-system-running=running`.

The two existing outer Docker system containers retained active, enabled
`docker.service` instances with separate `/var/lib/docker-vfs` data roots.
Each ran the cached CCR nginx image as a new child using Docker's default
`runc`. Both children had 14 `sysruncfs` mounts, readable `/proc/cpuinfo`,
working DNS for `example.com`, HTTP 200 from `http://example.com/`, and
HTTP 200 through their published outer localhost ports 18086 and 18087.
The Ubuntu child was removed immediately. The Rocky detached child continued
running after its `kubectl exec` command was interrupted; it was inspected
again and removed on December 17. Neither child remains. All four outer
Pods retained their UIDs, Ready states, and zero restart counts; the broker
returned to 89 listeners and both FS and broker services stayed active.

### 218 standalone K3s with disk-default 20Gi (2026-12-17)

The new `default/sysrunc-standalone-k3s-disk-218` Deployment uses the
standalone fixture in `skills/sysrunc-runtime-validation/fixtures/` and a
dedicated `disk-default` 20Gi PVC. The PVC bound to
`pvc-ee978439-5516-4b79-b16a-c1c1fae96755`; the older 8Gi `local-path`
standalone PVC was left intact. The outer Pod ran on Ready node `server1`
with `runtimeClassName: sysrunc`, `hostUsers: false`, and its injected rootfs
sidecar. It reached 2/2 Ready. The nested K3s node was Ready, as were its
CoreDNS, local-path-provisioner, metrics-server, projected-volume test, and
PVC test Deployments. Inner image pulls were slow, so exact cached images
were imported from the outer K3s containerd into the inner containerd.
The generated inner containerd `hosts.toml` contained the configured mirror.

The inner Service resolved to `10.53.222.9` from the inner application Pod,
and HTTP returned `default`. The outer K3s container uses the outer cluster
DNS (`10.43.0.10`), which returned NXDOMAIN for that inner Service name;
this is expected and is not an inner DNS failure. The inner `local-path` PVC
`sysrunc-inner-pvc-218` bound, and its marker remained
`2026-12-17T02:36:31Z` after the outer Pod was recreated. The outer Pod UID
changed from `5f161bdc-dde1-4921-b812-5d3edda085f0` to
`79247863-ae8d-46d2-88b9-29be46b6e76a`; its persistent rootfs marker
remained `sysrunc-disk-default-218-20261217`. After recreation, old inner
test Pods briefly showed `Unknown`; deleting those named disposable Pods
let their Deployments create new Pods. The final five inner Pods were all
Running and Ready, both application Pods had zero restarts, and inner DNS,
HTTP, and PVC marker checks passed again. The dedicated PVC contributed zero
`system/special` entries to the host PID 1 mountinfo before and after the
outer Pod recreation.

A follow-up disk check found the outer rootfs (`fuse-overlayfs`) and
`/var/lib/rancher/k3s`, `/var/lib/kubelet`, and `/var/lib/docker` all
reported 20G total, 3.0G used, and 17G available. The K3s directory's
mountinfo pointed to the dedicated Longhorn device
`/dev/longhorn/pvc-ee978439-5516-4b79-b16a-c1c1fae96755`; the inner PVC
container also saw this 20Gi filesystem and retained its marker. The 218
host PID 1 mount namespace reported 276G available on its 878G root
filesystem. At this check, disk pressure was therefore in neither the new
test PVC nor the host root filesystem.
The older standalone test's `local-path` PVC requested 8Gi, but its
`/var/lib/rancher/k3s` reported the host's 878G filesystem (594G used,
276G available); that request did not enforce an 8Gi filesystem limit.
The new `disk-default` PVC is a distinct 20Gi Longhorn filesystem. The
current outer sandbox ID
`d0e007e599f7439a31da5e62ba0c9be8e181e84516f1a5770f9de9739578bf6d`
matched the new Pod UID, reported `runtimeHandler: sysrunc`, and used
containerd's `sysrunc` snapshotter. Its host runtime selector pointed to
`/usr/bin/sysrunc-oci-runtime`, whose `.runtime` file selected the upstream
`/usr/bin/sysrunc` binary.

This is an installed 218 test of the rootfs-backed standalone K3s workload
and 20Gi `disk-default` storage. It does not exercise a first-time host
systemd FD Store to broker migration; the shared 218 host already uses the
broker.

### First-time Helm installer migration in isolated 218 VM (2026-12-17)

The 218 host already uses broker-backed FS. A temporary Ubuntu 26.04 VM with
systemd 259 and independent K3s v1.37.1 was therefore started on 218 for the
old-FD-Store-to-broker upgrade. Its QEMU binary was an existing Ubuntu host
package (`qemu-system-x86`, installed 2026-11-19); the VM was a separate
systemd service under `/system.slice`. The old and new Sysrunc images were
locally imported source builds, not published artifacts. The old chart came
from `633ba98` and the new chart from this branch. Both releases used the
host installer with the snapshotter disabled.

The old Helm installer completed with `Done.`. A fresh nginx Pod with
`hostUsers: false`, `runtimeClassName: sysrunc`, and `sysrunc.io/fs: "true"`
became Ready. It had actual `sysruncfs` `/proc` mounts, readable virtual
`/proc/cpuinfo`, and working localhost HTTP. Before upgrade,
`sysrunc-fs.service` had `NFileDescriptorStore=2`; the broker was inactive.
The Pod UID was `867fd58e-97ad-4b27-94ce-60b13be90070`, with zero restarts.

Helm revision 2 upgraded that same release to the new image. The new
installer logged `Done.` and created `/tmp/sysrunc-install-complete`. The
Sysrunc wrapper, FS, and broker services were active. After upgrade,
systemd's FS FD Store was 0 and the broker process held two
`anon_inode:seccomp notify` descriptors. The same Pod UID and zero restart
count remained; virtual `/proc/cpuinfo` and `/proc/meminfo` reads and HTTP
worked immediately and again after 30 seconds. The K3s node was Ready.
This proves live listener and FUSE preservation through the real image
installer entrypoint in an isolated VM. It did not hold a syscall pending
across the upgrade, and it does not prove a published image.

The first VM attempt exposed an independent K3s setup problem: `native`
snapshotting copied large image layers until container creation timed out.
Changing this VM to overlayfs made container creation work. On fresh K3s
v1.37.1, the old installer-created containerd v3 template lacked K3s's CNI
paths, leaving the node NotReady after the installer restarted K3s. Adding
`/var/lib/rancher/k3s/data/cni` and
`/var/lib/rancher/k3s/agent/etc/cni/net.d` to that VM's template restored
Ready. The current branch now includes those paths in its generated default
template, covered by the host coexistence Bats suite (31/31 pass) and
`bash -n`. The new installer preserved the repaired CNI settings on upgrade.

### Direct OCI runtime comparison on 218 (2026-12-17)

TAPD story `1162789787001016487` requested startup time and resource use for
runc, crun, and youki. On host node `server1`, containerd handlers used
upstream runc 1.3.7 (`/usr/bin/sysrunc`, not the Sysrunc FS adapter), crun
1.30.1 (`/usr/local/bin/crun-1.30.1`), and official youki 0.8.0
(`/usr/local/bin/youki-0.8.0`). Each used the cached BusyBox 1.36 image,
`sleep 3600`, no `hostUsers` field, and the same node. Three sequential
rounds rotated runtime order. All nine Pods reached Ready with zero restarts.

| Handler | Create request to Ready, seconds (3 runs) | Idle app memory, Ki (3 Pods) | Idle app CPU | Sandbox shim RSS, Ki (3 Pods) |
| --- | --- | --- | --- | --- |
| runc-direct | 1.336, 1.560, 1.519 (mean 1.472) | 592, 592, 592 | 0 | 17064, 16876, 17016 |
| crun | 1.284, 1.262, 1.296 (mean 1.281) | 692, 704, 700 | 0 | 17080, 17104, 16960 |
| youki | 1.473, 1.279, 1.493 (mean 1.415) | 668, 716, 712 | 0 | 17012, 17180, 16964 |

The start measurement includes Kubernetes API, kubelet, containerd, and Pod
readiness polling (100 ms); it is not isolated OCI binary execution time.
The Kubernetes `startedAt` field has one-second resolution, reporting 1 s
for all nine Pods. Idle CPU came from metrics-server's container usage after
startup; shim RSS came from host `ps` for the matching CRI sandbox ID. The
shim process and its roughly 17 MiB RSS are shared containerd overhead, not
the short-lived OCI runtime binary's peak RSS. These three runs do not
establish a statistically significant runtime ranking under load.

With `hostUsers: false`, direct runc and crun BusyBox smoke Pods reached
Running. Direct youki failed before sandbox creation: `RuntimeClass handler
"youki" does not support user namespaces`. Its `crictl info` feature set was
empty. This is a tested incompatibility on this 218 K3s/containerd setup,
not a conclusion about all youki versions or Sysrunc FS support. All named
benchmark and smoke Pods, the two temporary RuntimeClasses, the temporary
containerd drop-in, and the youki test binary were removed after testing.
The live containerd process will discard the removed handler configuration
on its next normal K3s restart; no extra restart was done for cleanup.

Follow-up source inspection on 2026-12-17 narrowed the youki result.
The official v0.8.0 GNU and musl x86_64 binaries both report
`linux.mountExtensions.idmap.enabled=false` in `youki features`; both also
report `linux.seccomp=null`. The v0.8.0 source explicitly sets the ID-map
feature to false in `crates/youki/src/commands/features.rs`, and
`crates/libcontainer/src/container/mount_validation.rs` rejects any
ID-mapped mount with `MountIdmapUnsupported`. The current upstream main
checkout at `e3559c7` (2026-12-15) retains that rejection. GitHub's latest
release API reported v0.8.0. Containerd's OCI runtime path checks
`mountExtensions.idmap.enabled` before using ID-mapped mounts. Thus a
different official v0.8.0 build or an altered feature declaration cannot
make this user-namespace case work; actual ID-mapped mount support must be
implemented upstream. This does not change the successful no-`hostUsers`
youki result.

### Direct OCI invocation time and resource use on 218 (2026-12-17)

To separate OCI execution from the roughly 1.3-1.5 s Kubernetes Pod startup
above, a single cached BusyBox 1.36 rootfs was mounted through containerd's
overlayfs snapshotter on host node `server1`. The OCI spec was generated by
upstream runc 1.3.7 and then set to `terminal=false`, `readonly=false`, and
`process.args=["/bin/true"]`; its SHA-256 was
`8ba2415b3bd1062f3114ed13d7abb50ef89720f1ff22a301e312ef0041600304`.
The host ran unchanged runc 1.3.7 (`/usr/bin/sysrunc`), crun 1.30.1, and
official youki 0.8.0 GNU directly with the same bundle and a private runtime
state directory. The 3 warmup rounds were excluded; 30 measured rounds per
runtime rotated their execution order. Each `run` completed `/bin/true` and
removed its container state.

| Runtime | `run` wall median / p95 | User + system CPU median / p95 | Peak RSS median / p95 |
| --- | --- | --- | --- |
| runc | 87.42 / 98.87 ms | 75.87 / 84.27 ms | 11,464 / 12,068 KiB |
| crun | 27.89 / 46.30 ms | 18.14 / 28.77 ms | 1,796 / 1,828 KiB |
| youki GNU | 92.74 / 111.36 ms | 70.34 / 89.90 ms | 7,680 / 7,736 KiB |

Wall and CPU figures came from host-local Python `perf_counter_ns` and
`wait4`, excluding the `kubectl exec` transport. `wait4` RSS was discarded
because Python's pre-exec memory made all three runtimes appear equal. Peak
RSS was measured in a second, identical 30-round sequence using host GNU
`/usr/bin/time -f %M`; its process memory medians are shown above. These are
short-lived OCI invocation costs for one trivial, already cached workload,
not steady Pod CPU/memory, image pull time, systemd startup, or throughput
under application load. The official GNU youki binary differs from the musl
binary used for the earlier Kubernetes Pod comparison.
The 90 measured rows are saved in
`skills/sysrunc-runtime-validation/data/oci-direct-218-20261217.csv`;
`run1_*` holds the high-resolution wall and CPU sequence, and `run2_*`
holds the separate GNU `time` sequence used for peak RSS. The summary above
was recomputed from that file after export.

The containerd image mount and snapshot were removed, the temporary host
bundle and youki binary were deleted, and no OCI runtime state remained.
Afterward, the host node was Ready, broker and FS services were active, the
broker held 80 listeners, and all 35 existing FS-profile Pods remained Ready
with zero restarts.

During test preparation, installing GNU `time` through apt unexpectedly
restarted `sysrunc-fd-broker.service` through needrestart. The service and
`sysrunc-fs.service` returned active; FS recovery logged 153 successes, 44
unsupported, and zero failures. Existing Ubuntu and Rocky FS Pods retained
readable `sysruncfs` `/proc` files. However, the restarted broker held zero
seccomp-notify listener FDs, and the FS systemd FD store was also zero. Thus
this check does not establish preservation of seccomp interception in those
preexisting Pods. Avoid restarting the shared broker independently while it
holds live listener FDs; investigate this unexpected listener loss separately.

Follow-up on the same day confirmed the cause: Ubuntu `needrestart` v3.11
restarted the broker during `apt-get install time`. The old broker's listener
FDs did not survive that process restart. A host `/proc/*/fd` scan found 58
other seccomp-notify FDs, split between PID 1 and the separate `sysbox-fs`
process; the Sysrunc broker and FS had none. A fresh disposable
`hostUsers:false` crun FS Pod with injected `Localhost/sysrunc-fs.json`
became Ready with a `sysruncfs` mount and readable virtual `/proc/cpuinfo`.
The Sysrunc broker then held two new listener FDs. This verifies new Pod
registration works, but does not restore the lost listeners of older Pods.
The Pod kept the same UID, Ready state, and zero restarts for over 30 seconds;
after deleting it, the broker's listener count returned to zero.

The host installer now writes a scoped
`/etc/needrestart/conf.d/sysrunc-fd-broker.conf` override with restart
selection `0`, even when binaries and systemd units are unchanged. The file
was staged on 218 without restarting services. `perl -c` accepted it and
`needrestart -b -r l -v` reported loading the drop-in. Source validation:
32/32 host coexistence Bats tests and `bash -n` passed. No package upgrade
was run to trigger an automatic restart. Existing Pods with lost listeners
still require a deliberate Pod refresh if seccomp interception is required;
their readable FUSE mounts alone do not prove that path is intact.

The two named, no-PVC Oowy FS test Pods were recreated from
`skills/sysrunc-runtime-validation/fixtures/oowy-proc-systemd-userns-218.yaml`.
Their new UIDs were `96657c5f-aa2f-40c1-b537-63e075843dbd` (Ubuntu) and
`7b25dd00-f0a8-4dae-a6c9-8985c1ff8467` (Rocky). Both reached Ready with
zero restarts, reported systemd `running`, and read virtual `/proc/cpuinfo`
and `/proc/meminfo`. The broker held four listener FDs, two per Pod. No
other existing FS workload was restarted for this repair.

The remaining 33 FS-profile Pods on 218 were then refreshed to restore
their listener registrations. Twenty-one standalone Pods without PVCs and
eight with PVCs were recreated one at a time from their saved
`kubectl.kubernetes.io/last-applied-configuration` manifests. Two standalone
no-PVC Pods without that annotation were recreated from their current Pod
specifications after saving those specs. The two Oowy Ubuntu Deployments
replaced their Pods through their controllers, keeping their existing PVCs.
All ten PVC-backed Pods retained their `/root` marker files. The deployment
Pods initially had no SSH host keys, so keys were generated in the persisted
rootfs; after replacement both reported active SSH and systemd `running`.
The final scan found all 35 FS-profile Pods newly created after the broker
restart, 35/35 Ready, zero container restarts, and 80 Sysrunc broker listener
FDs after registrations settled (81 immediately after the last Pod started).
This is a 218 test-cluster repair; no claim is made that a broker restart
can preserve existing listeners without recreating the affected containers.

### Needrestart guard through the 218 Helm installer (2026-12-17)

A local script-only image, `docker.io/library/sysrunc-runtime-agnostic:it-218-needrestart-4cbe1c0`
(image ID `sha256:e14be327e41cdb2da2b41de5ff7a17ba5049a2757d5b6f6de7fc928e05cbee94`),
was built from the previous installed image. Its installer script SHA-256 was
`760f5e69f776a5ce7cce46585cbec5bafffebdbf2167c85018eb68a61a4330aa`,
matching the repository, and its FS binary SHA-256 was the unchanged installed
`08627dc00893a0da62d17b4c89a3206560029ec71bdbd0e758fe8b890c092635`.
The image was imported locally on 218, not published to a registry.

Before Helm revision 65, all 35 FS-profile Pods were Ready with zero restarts;
the broker held 80 listeners at PID `508806` and FS ran at PID `508879`.
A harmless probe comment was appended to the host needrestart drop-in while
its effective `override_rc` rule remained intact. Helm upgraded the existing
`w7panel-sysrunc` release with the local image and `--wait`. The new installer
Pod was Ready, had `/tmp/sysrunc-install-complete`, and logged `Done.`. The
probe comment was gone and the drop-in had the exact packaged content,
showing that `install_precheck` wrote it even though no runtime binary or
systemd unit changed. Both service PIDs stayed the same, the broker retained
80 listeners, and all 35 old FS Pods kept their UIDs, Ready states, and zero
restarts.

Follow-up inspection found that needrestart 3.11 bypasses its override
decision in batch mode before printing candidate services. Thus the earlier
batch listing proved the drop-in was loaded, but did not test its restart
selection. Evaluating the installed Perl configuration on 218 matched
the broker service with value 0 and did not match the FS service. The host
coexistence test now evaluates the generated rule against the broker and
unrelated service names; all 32 tests pass. A private mount namespace bind
probe did not make the running broker an outdated-service candidate, so an
end-to-end needrestart restart-selection test was still needed. The probe changed
no host binary or service. Afterward, all 35 FS Pods remained Ready, the
broker PID was unchanged at 508806, and it still held 80 seccomp listener
descriptors.

A fresh `hostUsers:false` `sysrunc-crun` nginx Pod received
`Localhost/sysrunc-fs.json`, used a CRI sandbox whose UID matched Pod UID
`7252739e-5496-4b4b-8ff0-42cbbf540c21`, and selected the
`sysrunc-oci-runtime-crun` adapter with upstream crun 1.30.1. It had
`Seccomp: 2`, a real `sysruncfs` mount, readable virtual `/proc/cpuinfo` and
`/proc/meminfo`, HTTP 200, and zero restarts after more than 30 seconds.
Broker listeners rose from 80 to 82 and returned to 80 after deleting the
Pod. This validates the local image installer path and fresh registration;
it does not test a real apt transaction restarting outdated services.

### Needrestart apt hook with an outdated service in an isolated Pod (2026-12-17)

A disposable Ubuntu 26.04 systemd Pod on 218 used the default runc handler,
hostUsers false, no PVC, SYS_PTRACE, and AppArmor Unconfined. Its UID was
f43adc9c-36a4-41f0-a10f-2acef319199b. The extra permissions let the
needrestart process read another process's proc executable link; the default
AppArmor profile denied that read during the first two isolated attempts.
The Pod installed Ubuntu needrestart 3.11. The exact broker override file
was copied from the 218 host. A dummy systemd service with the exact
sysrunc-fd-broker.service name ran a copied Python executable. Replacing
that copy left the live service executable marked deleted, making it a real
outdated-service candidate.

Without the override file, needrestart -r l listed
systemctl restart sysrunc-fd-broker.service under services to be restarted.
With the override, it listed that same command under deferred restarts.
needrestart -r a also deferred the restart and kept the dummy service PID
at 414. Finally, apt-get installed the disposable sl package with
NEEDRESTART_MODE=a; the real apt post-invoke hook again deferred the service.
The dummy service remained active with PID 414, zero restarts, and the Pod
had zero container restarts. This validates needrestart's selection and apt
hook against the installed guard, without putting the live host broker at
risk. It does not simulate retaining real seccomp listener FDs through a
broker process failure.

The test Pod was deleted. The host broker remained PID 508806 with 80
seccomp listener descriptors, and all 35 FS-profile Pods remained Ready.

The installer guard was then changed to create the needrestart configuration
directory when absent. Previously, it only wrote the rule if that directory
already existed, leaving a host unprotected if needrestart was installed
after Sysrunc. The host coexistence test now begins without that directory,
checks the generated rule's exact service match, and removes it through the
uninstall path. All 32 Bats tests, shell syntax, and diff checks passed.
This new absent-directory case was validated in the isolated installer test;
the 218 host already had the directory and did not exercise that branch.

### 218 host and Oowy systemd CPU recheck (2026-12-17)

Two 10-second samples through the offline-agent Pod measured host PID 1
systemd at 17.3% and 11.2% of one CPU, below the earlier sustained
87%–100% symptom. Host PID 1 had 1,484 mountinfo entries, including 223
rootfs/special entries, and systemd reported zero failed units. The
Ubuntu and Rocky FS-enabled Oowy Pods with hostUsers false both reported
systemd running, zero failed units, zero PID 1 CPU ticks over 10 seconds,
Ready state, and zero container restarts. Ubuntu's systemd-resolved PID
357 also used zero CPU ticks over 10 seconds while its app cgroup used
5,428 microseconds. The Pod UIDs remained
96657c5f-aa2f-40c1-b537-63e075843dbd and
7b25dd00-f0a8-4dae-a6c9-8985c1ff8467.

The host had 375–377 fuse-overlayfs processes during these samples. One
read-only scan matched all 376 observed fuse-overlayfs task IDs to active
containerd tasks out of 378 current tasks; their rootfs task directories
also existed. This found no orphan among the sampled processes. A later
10-second sample totaled 56.9% of one CPU across fuse-overlayfs: 36.8%
belonged to test-postgresql-0, and 18.7% to the running
metrics-traffic-traffic-workloads-29958093 Job. PostgreSQL was left out
of further investigation as requested. The sample does not establish a
Sysrunc systemd CPU regression or an orphaned overlay process.

### 218 broker FD Store migration and crash recovery (2026-12-17)

The broker now stores each accepted seccomp listener in its own systemd FD
Store before acknowledging registration, restores named inherited listeners
after a restart, and removes both copies on unregistration. Its unit enables
FD Store preservation and automatic restart. An ExecReload helper copies
listeners from an old running broker into systemd before the installer
restarts it. The installer checks the stored count and refuses to restart
the old broker if that handoff fails.

Source checks passed: 34/34 host coexistence Bats tests, shell syntax, and
go test ./... in fs. In a dedicated transient systemd unit on 218, a real
seccomp getppid request remained pending while a broker process exited with
status 23. Systemd restarted the broker, delivered its stored listener, and
the request returned 424242; the unit ended successfully with an empty FD
Store. A second isolated test started with broker FD Store disabled,
reloaded twice to hand off one live listener without duplication, then
restarted and completed the same pending request. A third test started with
an old unit lacking FD Store settings; replacing its unit file and running
daemon-reload applied the new settings to the live service. Reload stored
the listener, restart recovered it, and both the final FD Store and unit
were clean. The named isolated units and host test files were removed.

A local image based on the already installed revision 65 image changed only
the FS binary, installer script, and broker unit. Its image ID was
sha256:0d63758d0bd7a61c7b98b640bb32b8128910ceac79295c07af64d6c4daaaae03;
the packaged FS binary SHA-256 was
61e3db57b9fe27dbb9eb29e33b6198c45db1452b408e96c5c7cfc2fce1ecb256.
All other packaged Sysrunc binary hashes matched the installed host. The
image archive was checked by SHA-256 after transfer and imported into 218
containerd; it was not published to a registry. Helm revision 66 used
tag it-218-broker-fdstore-20261217. Helm --wait returned before the new
installer Pod was Ready, so acceptance waited separately for its completion
marker and final Done. log.

Before upgrade, 35 FS-profile Pods were Ready with zero restarts and the
old broker PID 508806 held 80 listeners without a systemd FD Store. After
the installer completed, broker PID 3320416 and its FD Store each held 80
listeners. FS, wrapper, and snapshotter were active; the installed FS hash
matched the image. All 35 Pod names, UIDs, Ready states, and restart counts
matched the saved pre-upgrade JSON byte for byte. Ubuntu and Rocky
hostUsers:false systemd Pods reported running and read virtual CPU and
memory files; existing default-runc and crun FS nginx Pods served HTTP.

A disposable hostUsers:false sysrunc-crun Pod received the localhost FS
seccomp profile. It reached Ready with zero restarts, Seccomp 2, real
sysruncfs mounts, readable virtual CPU and memory files, and HTTP 200.
Its UID was 7e7e53ea-39ee-4c55-b291-f20577308c45. Both broker and FD
Store counts rose from 80 to 82, remained 82 after the 30-second stability
check, and returned to 80 after the named Pod was deleted.

For the installed-node crash check, the broker had FD Store preservation
enabled, 80 stored listeners, and 80 live listener descriptors. The FS
process pointed to that broker socket. Only broker main PID 3320416 was
sent SIGKILL. Systemd restarted it as PID 3571970 with all 80 listeners
and 80 stored copies; the dependent FS restarted as PID 3572050. FS
recovery reported 191 attempts, 143 successes, 47 unsupported, zero
failures, and an 11,008 ms scan. All 35 FS Pod identities, readiness, and
restart counts still matched the saved baseline after recovery and again
after the stability window. The original Ubuntu and Rocky Pods still had
running systemd, virtual reads worked, and both existing nginx probes
served HTTP. Listing a virtual proc directory in an original Pod produced
a new getdents64 seccomp fast-path log entry, proving the retained listener
was usable. The node, broker, FS, and snapshotter were Ready or active.
The 633 MB transfer archive was removed; the local test image and installed
Helm revision remain for review. This is a 218 local-image result, not a
published-artifact or other-node validation.

### 218 broker request deadline fix (2026-12-17)

Review after revision 66 found that the broker's 5-second socket deadline
could expire before systemd confirmed an FD Store registration, which can
take up to 90 seconds. The first fix allowed 95 seconds for add, but code
review found that sending the notification itself can take another 30
seconds. The final broker and client deadline is 125 seconds for add, 35
seconds for remove, and 5 seconds for other requests. A focused test checks
that add covers both systemd operations.

A second local image, `it-218-broker-fdstore-timeout-20261217`, changed only
the FS binary from revision 66. Its image ID is
`sha256:bf5a7317dd7c87f321c5dcd1201d33d74659a58fc924821ca1cbdfde36960acc`;
the image and installed host FS SHA-256 both equal
`08782f96b3235d8174892a66dd9b8f943d101043e9b673e0e6dadde2ace35d21`.
It was imported locally on 218 and installed as Helm revision 67. The new
installer Pod became Ready, had `/tmp/sysrunc-install-complete`, and ended
with `Done.` in its log. Broker, FS, wrapper, and snapshotter services were
active. The broker and systemd FD Store each retained 80 listeners after
the upgrade. All 35 existing FS Pod names, UIDs, Ready states, and restart
counts matched the saved pre-upgrade baseline exactly.

A fresh `hostUsers:false` `sysrunc-crun` Pod received the localhost seccomp
profile. Its CRI sandbox used the `sysrunc-crun` handler, the OCI adapter
selected upstream crun 1.30.1, and its nonidentity UID map, `Seccomp: 2`,
14 `sysruncfs` mounts, virtual hostname, and HTTP 200 all passed. Its UID
`c0d25456-cf5a-44cf-8ea9-559261326f93`, Ready status, and zero restarts
remained stable beyond 30 seconds. The broker listener and FD Store counts
settled at 82 while the Pod ran. One immediate sample of systemd's store
showed 83 while the broker already showed 82; a repeat sample matched 82,
consistent with transient registration during Pod creation. After deleting
the named Pod, both counts returned to 80. Existing runc and crun FS Pods
still read virtual proc files and served HTTP 200; the Ubuntu and Rocky
systemd Pods reported `running`. FS recovery after the installer restart
reported 191 attempts, 143 successes, 47 unsupported, and zero failures.
The local transfer archive was removed from 218. This validates the local
source image on 218, not a published artifact.

The corrected local image,
`it-218-broker-fdstore-deadline-20261217`, contains only a rebuilt FS
binary over revision 67. Its image ID is
`sha256:d2f7db2828b1f87856158e3b96ca68179dee4b37e12504e4d9ac0431082d11eb`;
the image and installed host FS SHA-256 both equal
`17ab816aca77103aabfb245ca88208557a7ae04565c64ebcffcf56fc829d3555`.
The 316 MB compressed transfer was checked by SHA-256 on 218 before import;
Helm revision 68 installed it. The installer Pod became Ready, had its
completion marker, and logged `Done.`. The four host services were active;
the broker and FD Store each held 80 listeners. FS recovery reported 191
attempts, 143 successes, 47 unsupported, and zero failures. All 35
preexisting FS Pod names, UIDs, Ready states, and restart counts matched
the saved baseline before and after this upgrade.

A new `hostUsers:false` crun FS Pod used the real `sysrunc-crun` CRI handler
and upstream crun 1.30.1. It received the localhost seccomp profile, had a
nonidentity UID map, `Seccomp: 2`, 14 `sysruncfs` mounts, readable virtual
hostname, and HTTP 200. UID
`56460ba1-9204-4f51-b778-f5f9b52e1883` remained Ready with zero restarts
after 43 seconds. Broker and FD Store counts rose from 80 to 82, stayed
equal, and returned to 80 after deletion. Existing runc/crun FS Pod virtual
reads and nginx responses still worked; Ubuntu/Rocky systemd reported
`running`. `go test ./...` in `fs`, 34/34 host coexistence Bats tests,
shell syntax, and `git diff --check` passed. The host transfer tar was
removed. This is a 218 local-image result, not a published artifact.

### 218 revision 68 broker crash check (2026-12-17)

The final locally imported image was also tested after an installed-host
broker crash. Before the check, `sysrunc-fd-broker.service` was active with
PID 715328, `FileDescriptorStoreMax=65536`,
`FileDescriptorStorePreserve=yes`, 80 live seccomp listener descriptors,
and 80 systemd FD Store copies. FS PID 715516 pointed to the broker socket.
All 35 FS-annotated Pods were Ready with zero restarts; their names, UIDs,
Ready states, and restart counts were saved.

Only broker PID 715328 received SIGKILL. Systemd restarted it as PID
1009610 with 80 live listeners and 80 stored copies; FS restarted as PID
1009634. Recovery scanned 80 candidates, attempted 191 mount recoveries,
reported 143 successes, 47 unsupported, and zero failures. Original runc
and crun FS Pods read their virtual hostnames, retained 14 `sysruncfs`
mounts, and served HTTP 200. Listing `/proc/sys/kernel` in an original Pod
produced a new `getdents64` seccomp notify fast-path log entry at 14:37:57.
Ubuntu and Rocky systemd Pods both reported `running` and read virtual
hostnames. The saved Pod inventory matched byte for byte immediately after
recovery and again after more than 30 seconds. Broker and FS services
remained active, and the broker still had 80 listeners and 80 stored copies.
This validates the installed revision 68 local image on 218; the image is
not a published release.

### 218 broker concurrent read fix (2026-12-17)

The broker previously held its descriptor-map mutex across systemd FD Store
add and remove calls. A slow notification or D-Bus confirmation could block
unrelated `list` and `get` requests until their five-second client deadline
expired. Add and remove now use a separate serial write mutex; reads of
already retained listeners use the descriptor-map mutex only briefly. The
close path waits for any in-progress write before closing descriptors or
the systemd connection. A concurrent unit test holds the write mutex while
a registration waits and verifies that both `list` and `get` for an existing
listener finish within one second. The focused test and the complete
`fs/seccomp` suite passed with the race detector; `go test ./...` in `fs`
also passed.

A local image based on revision 68 changed only `sysrunc-fs`. Its tag is
`it-218-broker-fdstore-concurrency-20261217`, image ID is
`sha256:ba2380b8a53e6d0153a01ae213c06bddb749b01d1005e9e6d341df003669555d`,
and both image and installed host FS SHA-256 are
`df4151fa3f1ec3ec1548d138411913b2ad6347225e8c86ae5a1042ef55c61def`.
The compressed archive SHA-256 matched after transfer to 218, and the image
was imported locally. Helm revision 69 installed it. The new installer Pod
became Ready, had `/tmp/sysrunc-install-complete`, and logged `Done.`.
Broker, FS, wrapper, and snapshotter were active; broker and FD Store each
held 80 listeners. All 35 FS Pod names, UIDs, Ready states, and restart
counts matched the pre-upgrade baseline. FS recovery reported 191 attempts,
143 successes, 47 unsupported, and zero failures.

A fresh `hostUsers:false` `sysrunc-crun` Pod used the real CRI handler and
upstream crun 1.30.1, received the localhost seccomp profile, and passed its
nonidentity UID map, `Seccomp: 2`, 14 `sysruncfs` mounts, virtual hostname,
and HTTP 200 checks. UID `3fc6b349-4820-42ab-9e18-360f517a08bf` remained
Ready with zero restarts after 54 seconds. Broker and FD Store settled at 82
listeners and returned to 80 after the named Pod was deleted. Existing
runc/crun virtual-file reads and Ubuntu/Rocky systemd checks passed; all 35
old Pod identities and restart counts still matched baseline.

The final installed image also passed a broker crash test. With 80 live
listeners and 80 stored copies, only broker PID 1519822 received SIGKILL.
Systemd restarted it as PID 1702774 and FS as PID 1702790. The broker again
held 80 live listeners and 80 stored copies. FS recovery scanned 80
candidates, attempted 192 recoveries, reported 141 successes, 49
unsupported, and zero failures. Original runc and crun FS Pods retained
virtual-file access, 14 mounts, and HTTP 200; an original Pod's
`/proc/sys/kernel` listing produced a new seccomp getdents64 fast-path log
entry. Ubuntu and Rocky systemd reported `running`. The 35-Pod inventory
matched baseline immediately and after more than 30 seconds. The host node
remained Ready. The transfer archive was removed from 218. This is a local
source-image result, not a published-artifact validation.

### 218 fresh default-runc registration after revision 69 (2026-12-17)

The broker concurrency change was also exercised with a new no-PVC Pod on
the outer 218 node using the default CRI handler, `hostUsers:false`, and
both FS and seccomp-profile annotations. Server-side dry run injected
`Localhost/sysrunc-fs.json`. The live CRI sandbox had an empty handler name
(the default handler) and runtime options selected
`/usr/bin/sysrunc-oci-runtime`; its `.runtime` file selected the unchanged
upstream `/usr/bin/sysrunc`, which reported runc 1.3.7. The Pod UID was
`f513e94a-5e23-4929-b631-0b8afb6045bd`.

The Pod became Ready with zero restarts, a nonidentity UID map,
`Seccomp: 2`, 14 `sysruncfs` mounts, a readable virtual hostname, and HTTP
200. Its UID, readiness, and restart count remained stable for more than
50 seconds. Broker listener and systemd FD Store counts both rose from 80
to 82 and remained equal. After deleting the named test Pod, FS logged app
and sandbox unregistration, and both counts returned to 80. All 35
preexisting FS Pod names, UIDs, readiness states, and restart counts matched
the pre-test baseline byte for byte. This fills the fresh default-runc
registration check for local Helm revision 69; the image is not published.

### 218 broker replacement rollback (2026-12-17)

Code review found that replacing a same-name listener removed and closed the
old broker FD before the new FD was confirmed in systemd FD Store. If the
new store operation failed, `get` returned `listener not found` for the
previously healthy listener. A focused test first reproduced this failure
with a store that rejects its second add. The broker now keeps the old FD
available while it tries the replacement; on failure it removes any
uncertain new copy and re-adds the old one to systemd. The test then checks
that the old FD still carries data, the store has one copy, and a later
replacement succeeds after the simulated store failure clears. The focused
test, full `go test ./...` in `fs`, and the `fs/seccomp` race suite passed.

A local image based on revision 69 contained only the new FS binary. Tag
`it-218-broker-fdstore-rollback-20261217` had image ID
`sha256:a10c6f7a08bcb6a6552061f061ac284fe283cc202fd7d3735a612bf496ba4ec7`;
the image and installed host FS SHA-256 were both
`250c86945f9b03451bbd7c2948ce70e6e525d8abc235ff4b92f3f9b3cf448eaf`.
The compressed archive matched its SHA-256 on 218 before local import.
Helm revision 70 installed it. The installer Pod became Ready, had the
completion marker, and logged `Done.`. Broker, FS, wrapper, and snapshotter
were active; the broker and systemd FD Store each held 80 listeners. FS
recovery scanned 80 candidates, attempted 190 recoveries, reported 143
successes, 47 unsupported, and zero failures. All 35 existing FS Pod names,
UIDs, Ready states, and restart counts matched the pre-upgrade baseline.

Two disposable `hostUsers:false` FS Pods started together, one with the
default CRI handler selecting the upstream runc adapter and one with the
`sysrunc-crun` handler. Both received `Localhost/sysrunc-fs.json`, had a
nonidentity UID map, `Seccomp: 2`, 14 `sysruncfs` mounts, a readable virtual
hostname, HTTP 200, stable UIDs, Ready state, and zero restarts beyond 30
seconds. Their UIDs were `5bb8e5dd-8492-49e8-b94c-c2fb8c975ee0` and
`8ccd2799-13b9-4740-b346-8e8c382063e3`. Broker and FD Store counts rose
from 80 to 84 and remained equal. After deleting both Pods, FS logged four
unregistrations and both counts returned to 80. The 35 existing FS Pod
identities and restart counts still matched baseline; original runc/crun
virtual reads and HTTP probes worked, Ubuntu and Rocky systemd reported
`running`, and the node stayed Ready. The transfer archive was removed from
218. The forced store failure was tested in process with a rejecting store;
it was not injected into the shared host systemd manager. This remains a
local-image result, not a published-artifact validation.

### 218 isolated real-systemd replacement rollback (2026-12-17)

The uncertain-add rollback from the preceding section was also exercised
against a real systemd FD Store in a separate transient host unit,
`sysrunc-broker-rollback-test-218.service`. The unit used `Type=notify`,
`NotifyAccess=all`, `FileDescriptorStoreMax=32`, and
`FileDescriptorStorePreserve=yes`; it did not share the installed broker
unit. A compiled `fs/seccomp` test binary ran
`TestFDBrokerSystemdReplacementRollback` inside that unit. It stored an old
FD, let systemd accept a same-name replacement FD, then deliberately
reported an uncertain add result to the broker. The broker removed the new
stored copy, restored the old copy, and still served data through the old
FD. A subsequent replacement after the injected error cleared succeeded;
the test then removed the listener and observed an empty systemd FD Store.

The test logged `PASS` in 0.08 seconds. Systemd recorded `Result=success`,
`ExecMainStatus=0`, and zero stored descriptors after exit. The transient
unit unloaded automatically, and its test binary and directory were
removed. The shared broker stayed at PID 2496698 with 80 live listeners
and 80 FD Store copies; FS remained active. All 35 original FS Pod names,
UIDs, phases, Ready states, and restart counts matched the saved baseline,
and the node stayed Ready. This is real systemd FD Store validation of the
rollback sequence with a deliberately lost acknowledgement, using pipe FDs
in an isolated unit. It does not inject an actual systemd communication
failure into the shared broker or verify a published image.

### 218 并发注册与 broker 查询延迟（2026-12-17）

使用本地导入镜像的 Helm revision 70，在 `server1` 上集中创建 12 个无 PVC 的
Pod：6 个使用默认 runc handler，6 个使用 `sysrunc-crun`。全部设置
`hostUsers:false` 并启用 FS 和 seccomp profile；服务端 dry-run 均注入
`Localhost/sysrunc-fs.json`。12 个 Pod 全部 Ready、零重启。两组抽样 Pod
各有 14 个 `sysruncfs` 挂载，`Seccomp: 2`，能读取虚拟 `/proc/cpuinfo`，
HTTP 返回 200。超过 30 秒后，12 个 Pod 仍全部 Ready、零重启。

集中启动期间，宿主上的 `SOCK_SEQPACKET` 客户端在 120 秒内向 broker 发送
2,371 次 `list` 查询，全部成功；p95 延迟 0.90 ms，最大 2.79 ms。临时
`exec` listener 退出后，broker 实际 listener 数和 systemd FD Store 数
均从 80 稳定增长到 104，broker PID 保持 2496698。删除这 12 个具名测试
Pod 后，两项计数均回到 80。原有 35 个 FS Pod 的名称、UID、Ready 状态和
重启数与测试前基线完全一致，`server1` 仍为 Ready。清理期间 offline-agent
Pod 发生轮换，最终宿主检查使用了新 Pod 名称。本结果只覆盖已安装的本地
镜像及这一次 12 Pod 集中启动，不代表已发布制品或容量上限。

### 218 youki 0.8.0 与 OCI adapter 的隔离验证（2026-12-17）

在 `server1` 的私有 mount/PID namespace 中，用当前源码编译的 FS、
OCI adapter、prep、hook 和测试二进制运行真实 `/dev/fuse` 集成测试。
上游运行时使用镜像内 runc `/usr/bin/sysrunc`、crun 1.30.1 及官方
youki 0.8.0 musl 二进制；youki SHA-256 为
`e101875d5181e7ea439ec2d416e7b5d5c909c146bef4788f2e0dc7203ed562f9`。
宿主无法解析 Go 模块代理，因此本机编译二进制后通过
`SYSRUNC_OCI_TEST_BIN_DIR` 在宿主复用；测试入口仍隔离了
`/run/sysrunc`，未替换共享服务。

youki 的 `standard` 和 `nested-system` 两组各 11 个真实 FS 用例全部通过，
覆盖 create、前后台 run、信号、FD、TTY、sysctl、nonblock 和 journald。
首次 rootfs-only 用例在创建 `/dev/fuse` 时得到 `EEXIST`：OCI spec 同时
声明了 `/dev/fuse` 的 bind mount 和 `linux.devices` 条目。prep 现保留
bind mount 和设备 cgroup 允许规则，并删除重复的 `linux.devices` 条目；
对应单元测试和 `fs` 全量 `go test ./...` 通过。更新 prep 后，youki 的
rootfs-only 已成功创建并启动，且写出了持久化数据；随后
`youki delete --force` 未能删除空的 `init.scope` 子 cgroup，返回
`could not delete`。FS+rootfs 初测也在同一删除步骤失败。单独运行
youki 的普通运行中容器 `delete --force` 则通过，说明失败与此模式
创建的嵌套 cgroup 有关；具体删除责任仍需进一步确认。此次失败留下的
两个空测试 cgroup 已按精确路径清理。

同一更新后的 prep 下，runc 与 crun 的 rootfs-only 和 FS+rootfs
持久化用例全部通过。原有 35 个 FS Pod 的 UID、Ready 状态和重启数与
测试前基线一致；共享 FS、broker 活跃，broker FD Store 仍有 80 个
listener，`server1` Ready。youki 的 `hostUsers:false` 仍受其官方
0.8.0 不支持 ID 映射挂载的限制；本节的无 userns OCI 测试不改变该结论。

### 218 youki 嵌套 cgroup 删除修复与三运行时回归（2026-12-17）

前节发现的删除失败来自 adapter 的 prestart hook：rootfs 持久特殊挂载
启用 nested-system 模式，hook 将 init 进程移入子 cgroup `init.scope`。
官方 youki 0.8.0 的 `delete --force` 在删除仍含此子目录的父 cgroup 时
返回 `could not delete`；普通运行中容器的直接 youki 删除已通过。
OCI wrapper 现在只对强制删除做受限处理：先从当前 OCI state、bundle
注解及 init PID 的 `/proc/<pid>/cgroup` 确认该子目录属于嵌套容器；
上游运行时首次删除失败后，只有子 cgroup 已为空且能被 `rmdir` 删除
才重试相同的上游删除命令。找不到准确路径或子 cgroup 仍非空时，保留
原错误和退出码。单元测试覆盖路径校验、空目录重试及非空目录不清理。

在 218 私有 mount/PID namespace 中，以当前源码的本地预编译二进制
重复真实 `/dev/fuse` 测试。youki 0.8.0 的 22 个 standard/nested-system
用例及 rootfs-only、FS+rootfs 两个持久化用例全部通过；更新后的重试
实现又单独复测了两个 rootfs 用例。runc 1.3.7 和 crun 1.30.1 使用
同一 wrapper 的完整测试也分别通过 24 个用例。`fs` 全量
`go test ./...` 通过。测试没有留下新的 `special-proof-*` cgroup；
宿主原有 35 个 FS Pod 身份、Ready 和重启数与基线一致，FS 与 broker
服务活跃，broker FD Store 仍为 80，节点 Ready。以上只证明无 userns
的隔离源码集成；当前没有把新 wrapper 安装到共享节点，也没有验证
youki 的 `hostUsers:false` Kubernetes Pod，后者仍受 ID 映射挂载缺失
限制。

### 218 已安装 wrapper 与 prep 的 youki/rootfs 验证（2026-12-17）

在共享 `server1` 上，先保存 35 个已有 FS Pod 的名称、UID、Ready 状态和
重启数。原 Helm revision 70 使用的本地镜像未包含前述 `/dev/fuse` 修复。
首次只替换 wrapper 的本地镜像 `it-218-youki-delete-a2a6eb2` 安装为
revision 71；installer 的完成标记和 `Done.` 日志均正常，宿主 wrapper
SHA-256 变为 `a2c192f36ed8f2e0d7c928c3760fbbf13f15471021fc28ce5bffd1231865dde8`。
但 prep 仍是旧哈希 `bc1dbf4a120039b4db8e4f975759455ddbbd5ae906b1ff424c1079c331b8e560`。
在私有 mount/PID namespace 内用**已安装**的工具运行真实 `/dev/fuse`
集成测试时，youki 的 rootfs-only 再次因重复 `/dev/fuse` 设备返回
`EEXIST`；youki 的 FS+rootfs 和 runc 的两个 rootfs 用例通过。测试初次
启动还因宿主只有 `/usr/bin/sysrunc`、缺少名为 `runc` 的命令而未进入用例；
随后只在专用测试目录中为同一二进制建立 `runc` 链接。

第二个本地镜像 `it-218-youki-delete-prep-a2a6eb2` 同时包含当前源码的
wrapper 和 prep，安装为 Helm revision 72。installer Pod Ready，存在
`/tmp/sysrunc-install-complete`，日志有 `Done.`；宿主 prep SHA-256 为
`5183e7251c11858dbfbf87eedf14e8b3b42e15044fd99a501f74032761eb4377`，
与本机构建一致。FS、broker、snapshotter、sysrunc 服务均活跃。
使用官方 youki 0.8.0 musl、镜像内 runc 和 crun 1.30.1，重复执行
rootfs-only 与 FS+rootfs 两种真实 FUSE 持久化用例，三种运行时的六个
用例全部通过，包含强制删除后的清理。测试位于私有 mount/PID namespace，
使用宿主已安装的 wrapper、prep、hook 和 FS；没有替换共享 FS 服务。

另创建无 `runtimeClassName`、`hostUsers:false`、启用 FS/seccomp 的
nginx Pod `sysrunc-wrapper-prep-fresh-a2a6eb2-218`。服务端 dry-run 注入
`Localhost/sysrunc-fs.json`；当前 CRI sandbox 的 handler 为空、
`binary_name=/usr/bin/sysrunc-oci-runtime`、`snapshotter=sysrunc`。
Pod UID `a74f8cc7-be45-4d8c-be85-896c908cd29c`，非恒等 UID 映射、
`Seccomp: 2`、14 个 `sysruncfs` 挂载、虚拟 `/proc/cpuinfo` 读取和
HTTP 200 通过；超过 30 秒仍 Ready、零重启且启动时间不变。
删除该具名 Pod 后，broker 的 systemd FD Store 从 82 回到 80。
两次升级后，35 个原有 FS Pod 的身份、Ready 和重启数均与基线一致；
安装器按既有规则重建的三个 `runtimeClassName: sysrunc` Pod 均为
2/2 Ready、零重启，节点 Ready。没有新遗留的 `special-proof-*` cgroup；
较早存在的 `special-proof-1797340900926094730` 未动。本轮宿主测试目录
已清理。这些结果验证了本地导入镜像及已安装宿主二进制，尚未验证已发布镜像
或 youki 的 `hostUsers:false` Kubernetes Pod；后者仍受 ID 映射挂载限制。

### 218 已安装三运行时完整 FUSE 回归（2026-12-17）

在 Helm revision 72、节点 Ready 的状态下，先确认宿主已安装的 wrapper
和 prep SHA-256 分别为
`a2c192f36ed8f2e0d7c928c3760fbbf13f15471021fc28ce5bffd1231865dde8`、
`5183e7251c11858dbfbf87eedf14e8b3b42e15044fd99a501f74032761eb4377`。
在私有 mount/PID namespace 内运行当前 `fs/seccomp` 的
`TestOCIRealFuseIntegration`，预编译测试二进制复用宿主已安装的 FS、
wrapper、prep 和 hook；上游运行时使用官方 youki 0.8.0 musl、
镜像内 runc `/usr/bin/sysrunc` 及 crun 1.30.1。测试目录提供名为
`runc` 的本地链接，供 OCI spec 生成使用。只选择三种运行时子测试，
不执行独立的 containerd-shim/CRI 子测试。

三种运行时的 `standard`、`nested-system` 各 11 个真实 FUSE 用例，以及
rootfs-only、FS+rootfs 两个持久化用例全部通过，共 72 个用例；整体
测试输出 `PASS`。测试前后 35 个已有 FS Pod 的名称、UID、Ready 和重启数
逐项一致；sysrunc、FS、broker、snapshotter 服务均活跃，broker 的
systemd FD Store 为 80，节点 Ready。没有新增 `special-proof-*` cgroup；
旧的 `special-proof-1797340900926094730` 未动。确认临时目录无进程和
挂载后，已清理本机与 218 宿主的本轮测试二进制。此结果覆盖已安装的本地
测试镜像，尚不能代表已发布镜像或 youki 的 `hostUsers:false` Kubernetes
工作负载。

### 218 已安装三运行时的 containerd shim 与 CRI 回归（2026-12-17）

在 Helm revision 72 上，用私有 mount/PID namespace 和专用临时目录运行
`TestOCIRealFuseIntegration` 的 `containerd-shim`、`containerd-CRI`
子测试。测试使用宿主已安装的 FS、wrapper、prep、hook，另启隔离的
containerd；上游运行时为官方 youki 0.8.0 musl、镜像内 runc 和
crun 1.30.1。shim 子测试的三种运行时均通过，容器内探针确认真实
`sysruncfs` 并写出预期结果。

CRI 首次运行到 youki sandbox 创建时失败，报
`PATH environment variable is not set`。原因是测试脚本生成的临时
OCI 镜像只设置 `Entrypoint`，未设置进程 `Env`；此错误不来自安装的
wrapper。已为该测试镜像补上常规 `PATH`，重新运行后，三个运行时各自
通过 CRI sandbox 创建、应用启动、真实 FUSE 读取、正常退出及清理；
测试日志分别出现 `CRI app read real FUSE at startup with` 对应路径，
整体 `PASS`。

测试前后 35 个既有 FS Pod 的 UID、Ready 状态和重启数一致，宿主
sysrunc、FS、broker、snapshotter 服务活跃，broker PID 保持
`1729785`、systemd FD Store 为 80，节点 Ready。没有新增测试 cgroup；
先前存在的 `special-proof-1797340900926094730` 和
`containerd-proof-1-1797388631935890380` 未动。确认无测试进程和挂载后，
本机及 218 宿主的具名测试目录已清理。本节证明本地安装二进制与隔离
containerd 的 shim/CRI 路径；不等同于发布制品或 youki
`hostUsers:false` Kubernetes Pod 的验收。

### 218 rootfs 容器停止后强制删除回归（2026-12-17）

审查发现，原 rootfs 持久化探针写出结果后仍 `sleep(60)`，此前的
`delete --force` 仅覆盖运行中容器。现将集成测试的第一个容器先用 OCI
`kill KILL` 停止，等待 `state.status=stopped`，再执行 `delete --force`；
第二个复建容器仍在运行时强制删除，因此两种生命周期均受覆盖。
首次尝试 `kill TERM` 后，youki 在 5 秒内仍报告 `running`，测试未进入
删除步骤；改为 `KILL` 后确认 `stopped` 并完成测试。

在 218 私有 mount/PID namespace 中，用 Helm revision 72 已安装的 FS、
wrapper、prep、hook 及官方 youki 0.8.0 musl、镜像内 runc、crun 1.30.1，
重跑 rootfs-only 和 FS+rootfs。三种运行时共六个用例全部通过，均包含
停止后删除、同一 PVC 复建和运行中删除。宿主 35 个原有 FS Pod 的 UID、
Ready、重启数与测试前逐项一致；sysrunc、FS、broker、snapshotter 活跃，
broker PID `1729785`、FD Store 80，节点 Ready。未新增
`special-proof-*` cgroup，本轮具名测试目录已清理。这验证了已安装的
本地镜像在两种删除时机下的行为，尚未覆盖已发布镜像或 youki 的
`hostUsers:false` Kubernetes Pod。

### 218 revision 72 新建 crun Kubernetes Pod（2026-12-17）

节点当前没有 youki RuntimeClass；此前已用直接 youki handler 验证不设置
`hostUsers` 的 Kubernetes Pod，且通过隔离 CRI 验证 youki 经 FS adapter
启动。为复测已安装的 revision 72，在 `server1` 创建一次性
`sysrunc-crun-fs-seccomp-r72-218` Pod，设置 `hostUsers:false`、
`runtimeClassName: sysrunc-crun`、FS 和 seccomp 注解。服务端 dry-run
注入 `Localhost/sysrunc-fs.json`。当前 sandbox handler 为
`sysrunc-crun`，`binary_name=/usr/bin/sysrunc-oci-runtime-crun`，
`snapshotter=sysrunc`；wrapper 的运行时选择文件指向
`/usr/local/bin/crun-1.30.1`，该二进制 SHA-256 为
`86d1e6a0e76945975d3aebfab39cbc6a26eea15f1c3fc66b6776d19e5dc346a0`。

Pod UID `334cf501-3b7a-45be-a2c5-cf61e8df82f4`，有非恒等 UID map、
`Seccomp: 2`、14 个 `sysruncfs` 挂载，可读取虚拟 `/proc/cpuinfo`、
`/proc/sys/net/core/somaxconn`，宿主访问 nginx 返回 HTTP 200。
超过 30 秒后仍 Ready、零重启且启动时间不变。删除此具名无 PVC Pod 后，
broker 的 systemd FD Store 从 82 回到 80；35 个原有 FS Pod 的 UID、
Ready 和重启数与基线完全一致，FS、broker、snapshotter 活跃，节点
Ready。本结果只证明已安装的本地 revision 72 的 crun Kubernetes 路径。

### 218 youki adapter Kubernetes 与 seccomp exec 边界（2026-12-17）

为验证隔离 CRI 之外的真实 Kubernetes 路径，在 `server1` 临时安装官方
youki 0.8.0 musl（SHA-256
`e101875d5181e7ea439ec2d416e7b5d5c909c146bef4788f2e0dc7203ed562f9`）
和当前 wrapper（SHA-256
`a2c192f36ed8f2e0d7c928c3760fbbf13f15471021fc28ce5bffd1231865dde8`），
配置只用于测试的 `sysrunc-youki-test-218` CRI handler：
`BinaryName=/usr/bin/sysrunc-oci-runtime-youki-218`，上游选择文件指向
youki，snapshotter 为 `sysrunc`，并传递 FS/rootfs 注解。重启 K3s 后
`crictl info` 确认 handler 已加载，节点 Ready。原 admission 只允许
`sysrunc`、`sysrunc-crun`，带 FS 注解的 Pod 在服务端 dry-run 被拒绝：
`Sysrunc annotations require the sysrunc or default runtime`。

admission 现支持通过 `admission.additionalRuntimeClasses` 显式允许
使用 OCI adapter 的额外 RuntimeClass，默认列表为空。Helm revision 73
加载 `sysrunc-youki-test-218` 后，相同 Pod 的 dry-run 通过并注入
`Localhost/sysrunc-fs.json`。实际 Pod UID
`3f4012d0-d0aa-4846-aa16-47e712061ed6` Ready、零重启，当前 sandbox
handler、`binary_name`、snapshotter 与临时配置一致；容器有 14 个
`sysruncfs` 挂载，虚拟 `/proc/cpuinfo` 可读，nginx HTTP 返回 200。
但 seccomp 只覆盖应用 PID 1（`Seccomp: 2`）：同一 Pod 的 `kubectl exec`
进程是 `Seccomp: 0`、`Seccomp_filters: 0`。对照已有 runc、crun FS Pod，
两者的 PID 1 和 `kubectl exec` 进程均为 `Seccomp: 2`。因此不能把
youki 0.8.0 的 seccomp 注入报告为完整通过。

为防止额外运行时静默接受不完整的注入，admission 增加独立的
`admission.additionalSeccompRuntimeClasses` 允许名单，只有验证 init 和
exec 都受 seccomp 约束的额外 RuntimeClass 才可启用
`sysrunc.io/seccomp-profile=true`；内置 `sysrunc`、`sysrunc-crun` 保持
原有行为。Helm revision 74 上，youki 的 seccomp Pod 服务端 dry-run
明确拒绝并返回 `requires a RuntimeClass with verified seccomp support`。
FS-only Pod `sysrunc-youki-fs-only-218` 仍可运行：UID
`39c800c0-5e50-4327-9930-36074d9b055b`，14 个 `sysruncfs` 挂载、
HTTP 200，超过 30 秒 Ready、零重启。即使不请求额外 seccomp profile，
其 PID 1 仍有 FS 使用的 seccomp 过滤器，而 `kubectl exec` 进程仍为
`Seccomp: 0`；此 FS-only 成功不表示 exec 路径获得了 seccomp 保护。
另一个设置 `hostUsers:false` 的具名 Pod 在 sandbox 创建前被 kubelet
拒绝：`RuntimeClass handler "sysrunc-youki-test-218" does not support user namespaces`，
与 `youki features` 中 `idmap.enabled=false` 一致。

测试后删除三个具名 Pod，broker FD Store 从 82 回到 80。Helm revision 75
清空额外 RuntimeClass 允许名单；临时 RuntimeClass、drop-in、youki 与
wrapper 副本已删除，K3s 再次重启后当前 CRI 配置不再含临时 handler。
原有 35 个 FS Pod 的 UID、Ready 和重启数与测试前完全一致；FS、broker、
snapshotter 与 K3s 活跃，节点 Ready。安装器按既有规则重建的三个
`runtimeClassName: sysrunc` Pod 均为 2/2 Ready、零重启。本节只验证
本地导入镜像和临时测试 handler，未验证发布制品；youki 0.8.0 的
`hostUsers:false` 及 exec seccomp 缺口仍在。

### 218 Pod 父 cgroup 的 init 限额修复（2026-12-17）

审查 `admission/podcgroup` 时发现，控制器把应用容器、普通 init 容器和
临时调试容器的 CPU/内存限额直接相加，随后覆写带 `sysrunc.io/fs=true`、
`runtimeClassName: sysrunc` 的 Pod 父 cgroup。这与 kubelet 对不同运行
阶段的资源计算不一致：普通 init 容器不会与应用同时运行，ephemeral
容器不参与 Pod 限额。

在 218 revision 75 上，使用具名 `hostUsers:false`、FS Pod
`default/sysrunc-podcgroup-init-218` 复现：init 容器上限为 500m/256Mi，
应用为 250m/128Mi；Pod Ready、init 正常退出后，旧控制器仍将父 cgroup
写为 `cpu.max=75000 100000`、`memory.max=402653184`。同配置、仅设置
`sysrunc.io/fs=false` 的对照 Pod 由 kubelet 写为 `50000 100000`、
`268435456`。两者均使用 `sysrunc` RuntimeClass、相同镜像、限额和
`hostUsers:false`，因此差异来自 FS Pod cgroup 控制器。

修复后，限额按应用总和与各 init 阶段峰值取最大值；可重启 init sidecar
计入其后续运行阶段和应用阶段，ephemeral 容器不计入，Pod 级限额优先，
已设限额加上 Pod overhead。相关单元测试及 `go test ./admission/...`
通过。将仅替换 `sysrunc-admission` 二进制的本地镜像
`docker.io/library/sysrunc-runtime-agnostic:it-218-podcgroup-fix-20261217`
导入 218，镜像内和新 `pod-cgroup` 容器的二进制 SHA-256 均为
`dae751bb1783d9899786631a54c809fb09ac53d375b97320aba214174327bb6a`。
Helm revision 76 的 installer 完成标记与最终 `Done.` 均已确认。

新建相同测试 Pod（UID `59aa2178-3320-41bd-930d-a064868828b0`）后，父
cgroup 为 `cpu.max=50000 100000`、`memory.max=268435456`；应用自身
限额仍为 250m/128Mi，`/proc/meminfo` 报 131072 kB，14 个
`sysruncfs` 挂载可读。30 秒后 Pod 仍 Ready、零重启、启动时间不变，父
cgroup 限额不变。升级前后 35 个原有 FS Pod 的名称、UID、Ready 和重启数
一致；sysrunc、FS、broker、snapshotter 服务活跃，节点 Ready。安装器
按现有规则轮换 `runtimeClassName: sysrunc` 的其他 Pod，它们恢复 2/2
Ready。删除本轮具名测试 Pod 后，broker FD Store 从 82 回到基线 80，
测试宿主二进制已删除。此结果覆盖本地导入测试镜像和 218 节点，未验证
已发布镜像或不同资源分配模式的所有组合。

### 218 上游 OCI 运行时与 Sysrunc 开销对照（2026-12-17）

TAPD `1162789787001016487` 增加“不使用 Sysrunc”对照。先核对宿主
`k3s crictl info`：当前默认 `runc` handler 的 `BinaryName` 实为
`/usr/bin/sysrunc-oci-runtime`，不能拿默认 Pod 当作 runc 直连。测试专用
`runc-direct-perf-218` handler 指向未经改动的 `/usr/bin/sysrunc`
（上游 runc 1.3.7），并使用与 adapter 相同的 `sysrunc` snapshotter；
`crun` 直连 handler 指向 crun 1.30.1。OCI 侧另用官方 youki 0.8.0 musl
二进制测试，不依赖 Kubernetes handler。所有路径都在 `server1`，使用已
缓存的 BusyBox 1.36、相同 OCI spec 与 `/bin/true`；直连和 adapter 空载
模式各预热 3 轮，再轮换顺序测 30 轮。adapter 空载模式不启用 FS，可隔离
wrapper 与 prep 的启动开销。GNU `time` 的峰值 RSS 在另一组相同的 30 轮
中测量；数值是短命运行时进程的峰值，不是稳态 Pod/daemon 内存。

| 上游运行时 | 直连 OCI `run` 中位 / p95 | adapter 空载中位 / p95 | 增加的中位墙钟时间 | 直连 / adapter CPU 中位 | 直连 / adapter 峰值 RSS 中位 |
| --- | --- | --- | --- | --- | --- |
| runc 1.3.7 | 85.98 / 98.82 ms | 110.66 / 121.46 ms | 24.68 ms（29%） | 75.44 / 101.84 ms | 11,208 / 11,784 KiB |
| crun 1.30.1 | 18.77 / 25.69 ms | 42.46 / 46.61 ms | 23.69 ms（126%） | 17.74 / 43.54 ms | 1,844 / 11,120 KiB |
| youki 0.8.0 musl | 93.67 / 106.70 ms | 114.67 / 120.99 ms | 21.00 ms（22%） | 72.79 / 96.92 ms | 5,274 / 11,120 KiB |

Kubernetes 另使用相同缓存 BusyBox、`sleep 3600`、`server1`、不设置
`hostUsers`，按轮次交替新建具名 Pod；每种路径 5 次，记录 API 创建请求开始
到 Ready 的墙钟时间。runc 直连使用上述临时 handler；crun 直连使用节点
原有 `crun` handler。adapter 空载使用 `sysrunc` 或 `sysrunc-crun`；FS
模式在 adapter 上增加 `sysrunc.io/fs=true`。所有 30 个 Pod 均 Ready，
随后删除，没有留下具名测试 Pod。

| 上游运行时 | 直连中位 | adapter 空载中位 | adapter + FS 中位 |
| --- | --- | --- | --- |
| runc | 1.476 s | 1.519 s（+0.043 s） | 1.735 s（较直连 +0.259 s） |
| crun | 1.250 s | 1.453 s（+0.203 s） | 1.681 s（较直连 +0.431 s） |

Kubernetes 结果包含 API、kubelet、containerd、CNI 和 Ready 轮询开销；
5 次样本只说明此次 218 节点的现象，不支持微小差值的稳定排序。crun
直连 handler 使用默认 snapshotter，而 `sysrunc-crun` 使用 `sysrunc`
snapshotter，故 Kubernetes 的 crun 差值还包含 snapshotter 路径差异。
OCI 对照使用同一个 rootfs 与 spec，可更准确地归因于 wrapper/prep。
youki 的临时 Kubernetes handler此前已清理，本轮只完成其直接 OCI 对照；
不能把它扩展为 youki Kubernetes FS 性能结论。现有 35 个 FS Pod 的
daemon 负载无法从其他业务负载中单独扣除，本轮“负载增加”结论只覆盖每次
启动的运行时 CPU 与峰值 RSS，不代表持续运行时 CPU。

高频短命 FS 模式的直接 OCI 压测在第 12 轮 runc `adapter-fs` 卡住：
`/bin/true` 停在内核 `zap_pid_ns_processes`，同一 PID namespace 内有
一个由 `sysrunc-fs` 领养但尚未回收的 `runc:[2:INIT]` 僵尸进程；FS 日志
显示注册成功，并有 `SCM_RIGHTS: connection reset by peer` 及预热警告。
这轮没有可靠的完整耗时序列，不能声称 FS 高频压测通过。停止具名压测
并重启 FS 后，相关进程退出，broker FD Store 为 80。正常 Kubernetes
长运行 Pod 的 5 轮 FS 测试均 Ready；两种测试场景应分别追踪。

原始结果见 `skills/sysrunc-runtime-validation/data/oci-sysrunc-compare-218-20261217.csv`
和 `skills/sysrunc-runtime-validation/data/k8s-sysrunc-compare-218-20261217.csv`，
复测脚本位于同一 skill 的 `scripts/`。测试后卸载并删除临时 containerd
snapshot，删除临时 OCI 状态、运行时二进制、Pod、RuntimeClass 和
containerd drop-in；重启 K3s 后确认临时 handler 不在加载配置中。
`server1` Ready，FS/broker 活跃，FD Store 为 80；原有 35 个 FS Pod 的
UID、Ready 和重启数与测试前相同。

### 218 高频短命 FS 容器回收修复与 CCR 镜像验收（2026-12-17）

上述第 12 轮卡住由 FS 领养的容器 PID namespace 僵尸进程引起：容器 init
停在 `zap_pid_ns_processes`，等待该进程被回收。仅在 `SendRequest` 等待响应前
释放 reaper 读锁仍不足够；领养的子进程可以在请求结束后才退出。全局每
100 ms 执行 `wait4(-1)` 又会抢走 `fusermount3` 的子进程，实际出现
`fusermount: waitid: no child processes` 和 youki 注册失败。最终版本在
`SIGCHLD` 到来时检查 FS 各线程的直接子进程，并每秒兜底检查一次；定时路径
只回收处于其他 PID namespace 的领养子进程，保留同 namespace 的挂载辅助
进程给原调用方等待。`go test ./nsenter` 通过。

首个完整通过的测试镜像
`ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:it-218-reaper-sigchld-20261217`
已推送；CCR manifest digest 为
`sha256:0e065ef8db3dc483188a59c73af196402108cffb4a50775d9b72553c461fb75f`。
218 Helm revision 83 installer 的 `imageID` 与此 digest 一致，宿主
`/usr/bin/sysrunc-fs` 与镜像内二进制 SHA-256 均为
`8e12bdec915d33e81f3876277dc8d106cb0d81719a7a786d265d197c71744067`。
宿主私有 mount namespace 中，使用已安装 FS 和 OCI adapter、同一 BusyBox
rootfs 与 `/bin/true`，runc、crun、youki 各完成 3 轮预热、30 轮计时和
30 轮 RSS 测量，合计 180 条有效记录，无卡住或 `fusermount3` 回收错误。

| 运行时 | FS 模式 OCI `run` 墙钟中位数 | 启动 CPU 中位数 | 峰值 RSS 中位数 |
| --- | ---: | ---: | ---: |
| runc | 334.46 ms | 193.35 ms | 12,964 KiB |
| crun | 153.37 ms | 108.54 ms | 12,252 KiB |
| youki | 226.92 ms | 167.56 ms | 12,252 KiB |

逐轮数据见
`skills/sysrunc-runtime-validation/data/oci-sysrunc-fs-reaper-sigchld-218-20261217.csv`。
最初只暂装源码二进制时的 180 条记录另存
`oci-sysrunc-fs-reaper-218-20261217.csv`，它不是 Helm 安装后的证据。
revision 82 的 100 ms 定时版本也完成了同样的 180 条记录，原始数据另存
`oci-sysrunc-fs-reaper-installed-218-20261217.csv`；该版本已由 revision 83
替换，不能把它当作当前安装版本。该轮检查中原有 35 个 FS Pod 均 Running、
重启数为 0，FS 和 broker 活跃，broker FD Store 为 80，installer 日志为
`Done.`，FS 在本轮压测后的 error 级别日志为空。空闲时相邻 10 秒窗口中，
revision 82 与 83 的 FS cgroup CPU 用量分别为 1773 和 447 ms；共享节点的
其他工作负载未隔离，该对照仅用于检查明显的轮询开销，不能视为精确的
常驻 CPU 回归结论。此处的启动指标
只覆盖直接 OCI 路径；与上节的直连和 adapter 空载结果比较时，应保留测试
条件与轮数差异。

### 218 显式回收请求范围修正（2026-12-17）

继续检查发现，revision 83 的 `SIGCHLD` 与定时路径已按容器 PID namespace
限定，但显式 `nsenterReapReq` 仍会执行 `wait4(-1)`，可能与同一时刻的
`fusermount3` 或其他辅助进程的 `Wait` 竞争。现在三种触发路径都只扫描 FS
各线程的直接子进程，并只回收位于其他 PID namespace 的领养进程。同步
nsenter agent 的后台 `Wait` 在找到 agent 后立即安排，覆盖发送请求失败的
路径；异步 agent 仍由 `TerminateRequest` 等待。新增测试验证显式请求不会
取走同 namespace 中由原调用方等待的子进程；
`go test ./nsenter ./state -count=1` 通过。

测试镜像
`ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:it-218-reaper-scoped-all-20261217`
已推送，CCR manifest digest 为
`sha256:5e605b719ce1b698fed9d0084be8b9aac3730494f73065cdd2cb0e4d01e39a23`。
218 Helm revision 84 的 installer `imageID` 与之相同，日志为 `Done.`；宿主与
镜像内 `sysrunc-fs` SHA-256 均为
`aa16e452bc638b4594b86eeacb5d77dae493115f4554d0c418702fbfb1c95d7a`。
使用 `ctr images mount --rw` 挂载相同 BusyBox 1.36 rootfs 后，在宿主私有
mount namespace 中用已安装 FS/adapter 重测 runc、crun、youki：各 3 轮
预热、30 轮计时和 30 轮 RSS 测量，180 条记录全部完成。首次误用 `ctr`
默认只读挂载时，runc 无法在 rootfs 下创建 `/proc` 并在第一轮失败；改为
可写挂载后通过，这属于测试准备错误。

| 运行时 | FS 模式 OCI `run` 墙钟中位数 | 启动 CPU 中位数 | 峰值 RSS 中位数 |
| --- | ---: | ---: | ---: |
| runc | 338.02 ms | 193.27 ms | 12,828 KiB |
| crun | 153.39 ms | 108.39 ms | 12,348 KiB |
| youki | 226.14 ms | 169.43 ms | 12,380 KiB |

原始数据见
`skills/sysrunc-runtime-validation/data/oci-sysrunc-fs-reaper-scoped-218-20261217.csv`。
与上文同节点、同 BusyBox rootfs 和 OCI spec 的直连基线相比，当前版本的
FS 模式墙钟中位数分别多 252.04 ms（runc）、134.62 ms（crun）和
132.47 ms（youki）；启动 CPU 中位数分别多 117.83、90.65 和
96.64 ms；短命运行时进程峰值 RSS 中位数分别多 1,620、10,504 和
7,106 KiB。直连基线与 FS 模式分批测得，增量包含 FUSE 挂载及实际 FS
准备工作，不能全部归因于 OCI adapter。无 FS 的 adapter 空载路径增时
约 21–25 ms，见上文同批次直连对照。常驻 FS daemon、shim 与业务 Pod
未做隔离负载实验，故没有持续 CPU/内存增量的可靠数值。
升级前后的 35 个原有 FS Pod 的名称、UID、Ready、重启数完全一致；
`server1` Ready，FS/broker 活跃，broker FD Store 为 80。revision 84 安装
后至压测完成，FS 的 error 级别日志为空。此处只证明直接 OCI 路径和现存 Pod
未受影响，不能推断所有 Kubernetes 工作负载的启动时延。

### 218 三运行时同 snapshotter Kubernetes 启动对照（2026-12-17）

为补齐上节 youki Kubernetes 性能缺口，并排除旧 crun 直连对照的
snapshotter 差异，给 runc 1.3.7、crun 1.30.1、官方 youki 0.8.0 musl
分别建立直连 handler，均使用 `sysrunc` snapshotter；adapter 空载和 FS
模式也使用相同 snapshotter。`k3s crictl info` 已核对每个 handler 的
`BinaryName` 和 snapshotter。218 Helm revision 85 临时允许
`sysrunc-youki-perf-218` 使用 FS 注解，未加入额外 seccomp 允许名单。

所有组合使用 `server1`、已缓存 BusyBox 1.36、`/bin/sleep 3600`，不设置
`hostUsers`，按轮次交替执行。每种组合 5 个 Pod，从 API 创建请求开始计时
到 Pod Ready；FS 模式在计时结束后执行 `kubectl exec`，要求
`/proc/cpuinfo` 在 mountinfo 中为 `sysruncfs` 且实际可读。45 个 Pod 全部
Ready，15 个 FS 轮次全部通过真实挂载与读取检查，所有具名测试 Pod 已删除。

| 上游运行时 | 直连 Ready 中位 | adapter 空载 Ready 中位 | adapter + FS Ready 中位 | adapter 空载增量 | FS 模式较直连增量 |
| --- | ---: | ---: | ---: | ---: | ---: |
| runc | 1.526 s | 1.615 s | 1.840 s | 0.089 s | 0.314 s |
| crun | 1.467 s | 1.489 s | 1.678 s | 0.022 s | 0.211 s |
| youki | 1.642 s | 1.688 s | 1.866 s | 0.046 s | 0.224 s |

逐 Pod 原始记录见
`skills/sysrunc-runtime-validation/data/k8s-sysrunc-matched-218-20261217.csv`。
这些值包含 API、kubelet、containerd、CNI 和 100 ms Ready 轮询；每组仅
5 次，不能据此给微小差值做稳定排序。FS 增量包含实际 FUSE 准备及挂载，
不能全部归因于 adapter。youki 0.8.0 不支持 ID 映射挂载，本轮不涵盖
`hostUsers:false`；常驻 FS daemon、shim 与业务 Pod 的隔离负载对照仍未做。

测试后 Helm revision 86 恢复 `admission.additionalRuntimeClasses=[]`，删除
四个临时 RuntimeClass、containerd drop-in、官方 youki 测试二进制及 adapter
副本，重启 K3s 并确认临时 handler 已从加载配置中消失。`server1` Ready，
`sysrunc`、FS 与 broker 服务 active，broker FD Store 为 80；原有 35 个 FS
Pod 相比测试前名称、UID、Ready 和重启数均未变化。

### 218 高频虚拟 `/proc` 读取的持续负载对照（2026-12-17）

为补查上节的常驻负载缺口，使用两只同节点 BusyBox 1.36 Pod：
`sysrunc-steady-crun-direct-218` 使用直连 `crun`，
`sysrunc-steady-crun-fs-218` 使用 `sysrunc-crun` 并启用 FS。
前者的 `/proc/cpuinfo` 无 `sysruncfs` 挂载，后者有真实 FUSE 挂载。
两者均不设置 `hostUsers`、均为 1/1 Ready。节点原有 35 个 FS Pod 继续
运行，故这不是隔离 daemon 的实验；直连 `crun` 与 `sysrunc-crun` 使用的
snapshotter 也不同，Pod 内存差值不能单独归因于 FS。

对 `/proc/cpuinfo` 和 `/proc/meminfo` 各执行空闲 10 秒、直连 1000 次、
FS 1000 次、FS 1000 次、直连 1000 次、空闲 10 秒。每一段从宿主真实
cgroup `cpu.stat` 和 `memory.current` 读取 FS 服务与两只应用容器的
前后计数；每次读取均用新的 BusyBox `cat` 进程。原始数据见
`skills/sysrunc-runtime-validation/data/k8s-steady-proc-load-218-20261217.csv`，
复测脚本和 Pod fixture 位于同一 skill。下表是两段 1000 次读取的均值，
daemon CPU 包含同一时段其他 FS 工作负载。

| 资源 | 路径 | 1000 次墙钟 | 应用 cgroup CPU | FS daemon cgroup CPU |
| --- | --- | ---: | ---: | ---: |
| `/proc/cpuinfo` | crun 直连 | 3.382 s | 3.126 s | 0.630 s |
| `/proc/cpuinfo` | crun + FS | 8.184 s | 2.069 s | 10.536 s |
| `/proc/meminfo` | crun 直连 | 1.839 s | 1.591 s | 0.101 s |
| `/proc/meminfo` | crun + FS | 4.991 s | 1.914 s | 5.119 s |

两段空闲窗口的 FS daemon CPU 分别为：`cpuinfo` 试验 0.495/0.812 秒
（每 10 秒），`meminfo` 试验 0.628/1.000 秒（每 10 秒）。因此高频
虚拟 `/proc` 读取确实使 FS 服务 CPU 明显增加；这不是 systemd 空闲时
CPU 100% 的证据。daemon `memory.current` 在 259–289 MiB 间波动，
无法从共享服务和页面缓存中分离出单个测试 Pod 的增量。`cpuinfo` 直连
和虚拟文件约为 111930/111929 字节，`meminfo` 约为 1672/957 字节；
虚拟化内容与长度不同，不能把墙钟差值解释为纯 adapter 开销。

脚本的参数化版本通过 20 次读取、1 秒空闲的短测核对；测试后删除两只
Pod，broker FD Store 回到 80，原有 35 个 FS Pod 仍全部 Ready。
本轮定位到高频虚拟文件读取的负载成本；后续优化和复测见下节。

### 218 proc worker 大响应传输优化与复测（2026-12-17）

在相同 FS Pod 进行 2500 次 `/proc/cpuinfo` 读取时，宿主对
`sysrunc-fs` 的 99 Hz CPU profile 捕获 2297 个样本且无丢失。
`encoding/json.Decoder.readValue` 占 9.19%，`stateInString` 占 7.31%，
另外还出现 base64 解码和 GC 热点。proc worker 原先将约 112 KiB 的
CPUinfo 内容作为 JSON `[]byte` 返回，JSON 会将其编码为 base64。

内部 worker 响应现在对大于 4096 字节且不超过 64 MiB 的 `Data` 使用
JSON 长度头加原始字节帧，小响应和超过上限的响应仍使用原 JSON 格式。
主进程逐帧读取、校验长度并用 `io.ReadFull` 取原始字节；同一输出锁覆盖
头与数据，保留并发响应的边界。新增测试覆盖大、小响应交替、原始内容中
的换行、截断和超限头；`go test ./worker ./handler/implementations ./fuse
./seccomp -count=1` 全部通过。最终大文件回退条件在第一次现场优化复测后
补上，避免极大虚拟文件因长度上限而读取失败。

第一版测试镜像 `it-218-worker-raw-20261217` 已推送，digest 为
`sha256:860de283e7f5e0aabb418aaa2586c65b02a3e7c9bd07fdc492e301290575c096`；
revision 87 installer 的 imageID 与之相同，宿主和镜像内 `sysrunc-fs`
SHA-256 均为
`4a5071944319551c9191e053835a42e42f42dbf33e0e5712fdeeb1e43caf1ed1`。
最终镜像 `it-218-worker-raw-bounded-20261217` 也已推送，digest 为
`sha256:f7e3e68dbb880adb10180587127f4fbb15abc93911d0c5241ebc5ab0e376f0aa`；
revision 88 installer 的 imageID 与之相同、日志 `Done.`，宿主与镜像内
`sysrunc-fs` SHA-256 均为
`cb7f15fba1b2cdc55be76db9fc0752ef194290e3c1f1c24facbf1e861ddf056a`。

使用与上节相同的两只 crun Pod、资源路径、顺序、读取次数、真实 cgroup
采样方法；每个版本的直连和 FS 路径各有两段 1000 次读取。下表为
`/proc/cpuinfo` 两段均值，原始逐段记录见
`skills/sysrunc-runtime-validation/data/k8s-steady-proc-load-218-20261217.csv`、
`k8s-steady-proc-load-worker-raw-218-20261217.csv` 和
`k8s-steady-proc-load-worker-raw-bounded-218-20261217.csv`。

| 版本 | 直连墙钟 | FS 墙钟 | FS daemon CPU（FS 阶段） |
| --- | ---: | ---: | ---: |
| 原 JSON/base64，revision 86 | 3.382 s | 8.184 s | 10.536 s |
| 原始字节帧，revision 87 | 3.362 s | 5.157 s | 7.311 s |
| 带大文件回退的最终版，revision 88 | 3.306 s | 4.408 s | 5.458 s |

`/proc/meminfo` 小于 4096 字节，revision 87 的 FS 墙钟为 5.370 秒、
daemon CPU 为 5.532 秒；原版分别为 4.991 和 5.119 秒，本优化不承诺
改善小文件。最终版的虚拟 CPUinfo 和 meminfo 分别为 111929、957 字节，
CPUinfo 有 72 个 `processor` 条目，默认 runc FS Pod 的虚拟读取也通过。
revision 88 的后续 profile 捕获 1734 个样本，JSON 解码已不在主要热点，
热点转为 Go GC 和 FUSE 请求处理。不同版本的测量分批进行，共享节点仍有
其他工作负载，表中下降比例是现场观测，不能作为严格隔离的因果估计。

revision 87 安装器因重新构建的 OCI 工具等制品发生变化，按既有规则轮换
了 3 个 `runtimeClassName: sysrunc` Pod；控制器重建后均 Ready。revision
88 只更新 FS，没有轮换这些 Pod。两次升级前后的 36 个 FS 注解 Pod
（含本轮测试 Pod）名称、UID、Ready、重启数均未变化；升级后 FS error
级别日志为空。删除两只具名测试 Pod 后，原有 35 个 FS Pod 均 Ready，
broker FD Store 回到 80，节点与 Sysrunc/FS/broker 服务正常。

### 218 crun 直连、adapter 空载与 FS 三模式持续负载对照（2026-12-17）

为区分 OCI adapter 本身与虚拟文件服务的开销，在 revision 88 上使用同一
BusyBox 1.36、同一节点的三只具名 Pod：直连 `crun`、`sysrunc-crun`
且不启用 FS、`sysrunc-crun` 且启用 FS。脚本确认前两只 Pod 的目标文件
没有 `sysruncfs` 挂载，第三只有真实挂载。三只 Pod 均 Ready；
`/proc/cpuinfo` 和 `/proc/meminfo` 分别按空闲、直连、adapter 空载、
FS、FS、adapter 空载、直连、空闲顺序采样。每个工作阶段新起
1000 次 BusyBox `cat`；从宿主实际应用与 FS 服务 cgroup 读取 CPU 和
内存计数。下表为每种路径两段均值，FS 服务 CPU 是同一时间窗口的原始
增量。

| 文件 | 路径 | 1000 次墙钟 | 应用 cgroup CPU | FS 服务 cgroup CPU |
| --- | --- | ---: | ---: | ---: |
| cpuinfo | crun 直连 | 3.338 s | 3.086 s | 0.159 s |
| cpuinfo | crun + adapter 空载 | 3.570 s | 3.142 s | 0.327 s |
| cpuinfo | crun + adapter + FS | 4.414 s | 1.904 s | 6.054 s |
| meminfo | crun 直连 | 1.840 s | 1.616 s | 0.087 s |
| meminfo | crun + adapter 空载 | 2.108 s | 1.686 s | 0.098 s |
| meminfo | crun + adapter + FS | 4.501 s | 1.872 s | 4.040 s |

两次空闲 10 秒窗口的 FS 服务 CPU 为：cpuinfo 1.195/0.834 秒，
meminfo 1.335/1.076 秒。adapter 空载与直连的应用 CPU 接近，
FS 模式则使服务 CPU 和总墙钟明显增加；这与虚拟 `/proc` 读取路径相符。
节点原有 35 个 FS Pod 同时运行，FS 服务 CPU 包含其他请求，不能将
全部数值归因于这一只测试 Pod。直连 `crun` 的默认 snapshotter 与
`sysrunc-crun` 的 `sysrunc` snapshotter 不同，Pod 内存基线差异也不能
归因于 adapter。此次只覆盖 crun 的高频读取负载，仍不能推断三种运行时
的隔离空闲常驻负载。逐段原始计数见
`skills/sysrunc-runtime-validation/data/k8s-steady-crun-three-mode-cpuinfo-218-20261217.csv`
和 `k8s-steady-crun-three-mode-meminfo-218-20261217.csv`。

采样脚本原双 Pod 参数用 20 次读取和 1 秒空闲窗口在 218 复核通过；
三 Pod 参数完成上述全量采样。三只具名 Pod 已删除；原有 FS 注解 Pod
35/35 Ready，节点 Ready，FS 与 broker active，broker FD Store 为 80。

### 218 runc/crun 同 snapshotter 三模式持续负载复测（2026-12-17）

上一节直连 `crun` 使用默认 snapshotter。为排除该差异，临时增加
`runc-direct-steady-218` 和 `crun-direct-steady-218` CRI handler，分别
指向 `/usr/bin/sysrunc`（上游 runc 1.3.7）和
`/usr/local/bin/crun-1.30.1`；两者与现有 `sysrunc`、`sysrunc-crun`
adapter 均使用 `sysrunc` snapshotter。`k3s crictl info` 已核对四个
handler 的 `BinaryName` 和 snapshotter。每种上游运行时各建直连、
adapter 空载、adapter+FS 三只 BusyBox 1.36 Pod，六只均 Ready；脚本
验证只有 FS Pod 的目标文件有真实 `sysruncfs` 挂载。

与上一节相同，每种资源按空闲、直连、空载、FS、FS、空载、直连、空闲
采样，各工作阶段读取 1000 次。下表是两段均值；FS 服务 CPU 是共享
daemon 在该窗口的原始增量，包含其他 Pod 请求。

| 上游运行时 | 文件 | 路径 | 墙钟 | 应用 cgroup CPU | FS 服务 cgroup CPU |
| --- | --- | --- | ---: | ---: | ---: |
| runc | cpuinfo | 直连 | 3.648 s | 3.164 s | 0.404 s |
| runc | cpuinfo | adapter 空载 | 3.664 s | 3.164 s | 0.376 s |
| runc | cpuinfo | adapter + FS | 4.623 s | 1.921 s | 6.000 s |
| crun | cpuinfo | 直连 | 3.646 s | 3.173 s | 0.190 s |
| crun | cpuinfo | adapter 空载 | 3.669 s | 3.182 s | 0.346 s |
| crun | cpuinfo | adapter + FS | 4.420 s | 1.910 s | 6.231 s |
| runc | meminfo | 直连 | 2.128 s | 1.672 s | 0.512 s |
| runc | meminfo | adapter 空载 | 2.183 s | 1.725 s | 0.103 s |
| runc | meminfo | adapter + FS | 4.459 s | 1.880 s | 4.136 s |
| crun | meminfo | 直连 | 2.140 s | 1.708 s | 0.304 s |
| crun | meminfo | adapter 空载 | 2.188 s | 1.728 s | 0.342 s |
| crun | meminfo | adapter + FS | 4.624 s | 1.910 s | 4.326 s |

同 snapshotter 下，空载 adapter 的应用 CPU 与直连接近；启用 FS 后，
应用侧与共享 FS 服务合计 CPU、墙钟都上升。CPUinfo 为约 112 KiB 的
大响应，meminfo 的虚拟内容约 957 字节；两者与原生内容并非完全相同。
节点原有 35 个 FS Pod 未隔离，daemon 在非 FS 阶段也有 CPU 增量，
不能把上表服务 CPU 全部归因于测试 Pod，也不能据此给出单 Pod 常驻内存
增量。此轮没有官方 youki 的 Kubernetes 常驻对照；其启动对照见上文。
逐段数据见 `skills/sysrunc-runtime-validation/data/` 中
`k8s-steady-{runc,crun}-matched-{cpuinfo,meminfo}-218-20261217.csv`。

测试前后原有 35 个 FS 注解 Pod 的名称、UID、Ready 和容器重启数
完全一致。六只具名测试 Pod、两只临时 RuntimeClass 和 containerd
drop-in 已删除；K3s 重启后确认临时 handler 不在 `crictl info` 中。
节点 Ready，FS/broker active，broker FD Store 为 80。

修正持续负载脚本后，在 revision 90 以三只 crun Pod 做 20 次读取、1 秒
空闲窗口的现场短测。脚本现在在 CSV 每一工作阶段记录读取进程与 PID 1 的
`Seccomp` 值。该轮直连和 adapter 空载 Pod 两者均为 `0/0`，FS Pod
为 `2/2`；因此前述 crun 直连/空载与 FS 读取的差值还包含 FS 模式
启用的 seccomp 路径，不能全部归于 FUSE 读处理。短测 Pod 已删除，
35 个原有 FS Pod 的身份、Ready、重启数仍一致，broker FD Store 为 80。

### 218 youki 持续负载与 exec seccomp 差异（2026-12-17）

补齐官方 youki 0.8.0 musl 的持续负载。复用已在隔离测试验证的二进制，
SHA-256 为 `e101875d5181e7ea439ec2d416e7b5d5c909c146bef4788f2e0dc7203ed562f9`；
宿主复制后哈希一致。临时直连及 adapter handler 都使用 `sysrunc`
snapshotter；adapter 副本与宿主已安装 wrapper 哈希一致，其 `.runtime`
文件指向该 youki 二进制。Helm revision 89 仅将测试 RuntimeClass 加入
FS 注解允许列表，未加入 seccomp 额外允许名单。三只同镜像、同节点 Pod
均 Ready，FS Pod 的 cpuinfo、meminfo 真实 FUSE 挂载可读；cpuinfo 为
111929 字节、72 个处理器条目。

沿用 `kubectl exec` 执行 1000 次 `cat` 的 ABCCBA 采样，得到两段均值：

| 文件 | 路径 | 墙钟 | 应用 cgroup CPU | FS 服务 cgroup CPU |
| --- | --- | ---: | ---: | ---: |
| cpuinfo | youki 直连 | 3.609 s | 3.138 s | 0.186 s |
| cpuinfo | youki + adapter 空载 | 3.690 s | 3.154 s | 0.594 s |
| cpuinfo | youki + adapter + FS | 2.504 s | 1.758 s | 0.658 s |
| meminfo | youki 直连 | 2.147 s | 1.679 s | 0.337 s |
| meminfo | youki + adapter 空载 | 2.240 s | 1.677 s | 0.112 s |
| meminfo | youki + adapter + FS | 2.411 s | 1.704 s | 0.761 s |

这组数字不能与前面 runc/crun 的 FS 阶段直接比较安全条件。
youki FS Pod 的 PID 1 是 `Seccomp: 2`，但 `kubectl exec` 的 shell 是
`Seccomp: 0`；同节点 runc FS Pod 的 PID 1 和 exec 进程均为
`Seccomp: 2`。这与上文 youki seccomp exec 边界一致。为排除时间段
变化，随后在同一 revision 新建一只 runc FS Pod，用相同 exec 读取两段
cpuinfo；墙钟为 4.973/4.275 秒，FS 服务 CPU 为 7.220/5.084 秒。
youki FS 的低 CPU 不是这次 FS 服务整体变快的证据。

再用两只新 FS Pod，让受 seccomp 保护的 PID 1 shell 收到 `USR1` 后
自行运行 1000 次 `cat /proc/cpuinfo`，按 runc、youki、youki、runc
顺序执行。两只 Pod 的 PID 1 均为 `Seccomp: 2`，cpuinfo 也是真实
`sysruncfs` 挂载。四段墙钟和共享 FS 服务 CPU 如下；触发信号、轮询完成
与共享节点背景负载计入测量窗口，每种仅两段，只用于验证量级。

| 顺序 | 运行时 | 墙钟 | 应用 cgroup CPU | FS 服务 cgroup CPU |
| ---: | --- | ---: | ---: | ---: |
| 1 | runc | 5.435 s | 2.058 s | 7.586 s |
| 2 | youki | 4.924 s | 2.087 s | 6.029 s |
| 3 | youki | 4.539 s | 2.054 s | 6.855 s |
| 4 | runc | 4.615 s | 1.963 s | 5.809 s |

PID 1 路径下两者 FS 服务 CPU 回到相近量级，支持 exec seccomp 差异是
上面 youki 低值的主要解释；不能据此判定两个运行时性能完全相同。
原始数据见 `skills/sysrunc-runtime-validation/data/` 下的
`k8s-steady-youki-matched-{cpuinfo,meminfo}-218-20261217.csv`、
`k8s-steady-runc-fs-recheck-218-20261217.csv` 和
`k8s-steady-pid1-fs-runc-youki-218-20261217.csv`。

所有具名测试 Pod、临时 RuntimeClass、youki/adapter 副本和 containerd
drop-in 已删除；Helm revision 90 恢复
`admission.additionalRuntimeClasses=[]`，K3s 重启后确认测试 handler
消失。测试前后原有 35 个 FS Pod 的 UID、Ready 和重启数完全一致；
节点 Ready，FS/broker active，broker FD Store 为 80。

随后将 `compare-steady-load.py` 的挂载检查从“mountinfo 中出现匹配行”
改为同时要求目标文件 `stat` 的设备号与该 `sysruncfs` 挂载的设备号
一致，避免把被后续挂载覆盖的旧记录当成有效挂载。纯解析检查对可见与
被覆盖设备分别返回真、假；218 revision 90 上三只 crun Pod 各 5 次
cpuinfo 读取的短测通过，测试 Pod 已删除，broker FD Store 回到 80。

### 218 FS GC 诊断与临时 GOGC 对照（2026-12-18）

在具名 `sysrunc-perf-cpuinfo-218` Pod 的有效 `sysruncfs` 挂载上连续读取
2500 次 `/proc/cpuinfo`，对宿主 FS worker 的 99 Hz `perf` 采样得到
2723 个样本、无丢失。`runtime.scanobject`、`gcDrain`、`greyobject`
分别占不含子调用 CPU 样本的 9.59%、9.54%、8.91%；说明 GC 占用
值得继续定位，但采样尚不能确定主要分配源。

在同一 Pod、同一 FS 服务 cgroup 上分别以默认 GOGC 和临时
`GOGC=200` 执行每段 1000 次读取。默认两段墙钟为 4.430/4.325 秒，
FS CPU 为 6.619/5.935 秒。设置 GOGC 后，紧接 FS 重启的首段 FS CPU
为 16.799 秒，混入挂载恢复开销；其余四段墙钟为
4.332、4.365、4.986、4.837 秒，FS CPU 为
4.475、4.434、5.417、5.054 秒。默认配置测量时服务 cgroup 内存为
约 253–275 MiB；重启后设置 GOGC 的首段前约 297 MiB，最后约
339 MiB。重启及背景工作负载也会影响内存，不能将差额全归于 GOGC。逐段原始值见
`skills/sysrunc-runtime-validation/data/fs-gc-cpuinfo-218-20261218.csv`。
共享 FS 服务还处理其他 Pod，且两种配置仅分批测量；目前不能确认
`GOGC=200` 带来稳定收益，不据此修改默认配置。

临时 `98-sysrunc-gc-test.conf` 已移除并重启 FS，确认 service 无 drop-in
或 GOGC 环境变量。测试 Pod 和宿主 perf 数据已删除；原有 35 个 FS Pod
的 UID、Ready、重启数与实验前一致，broker FD Store 从实验时的 82
回到 80，FS/broker 均 active。恢复默认配置后，临时 Pod 删除前的
虚拟 CPUinfo/Meminfo 读取均成功。

### 218 CPUinfo 内容组装分配优化与复测（2026-12-18）

针对上节的 GC 热点，先优化 `cpuInfoFromHost`：按 CPU 块和行扫描，
直接向结果缓冲区写入需要的行和重新编号后的 processor 字段；cpuset
匹配改用无切片分配的字符串扫描。原先每次都用 `bytes.Split` 构造
CPU 块、行和 cpuset 切片，并为每块 `bytes.Join`。含 72 个 CPU 块的
本地合成基准中，旧版两轮为 164.7–165.7 µs、约 633 KiB、513 次
分配；新版两轮为 73.6–75.1 µs、106 KiB、1 次分配。本机是 QEMU
虚拟 CPU；该基准只测内容组装，不代表完整 FUSE 请求时延。

`go test ./handler/implementations ./worker ./fuse ./seccomp -count=1`
通过。仅重新编译 `sysrunc-fs`，其他 OCI 工具沿用宿主相同哈希。
测试镜像
`ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:it-218-cpuinfo-stream-20261218`
已推送，远端 digest 为
`sha256:c27a516a203118129558947e4a04450d616e525f30f714a9e6770a7eaf611fc7`。
218 Helm revision 91 的 installer `imageID` 与之相同，日志包含
`Done.`；镜像与宿主的 `sysrunc-fs` SHA-256 均为
`2bd869ea6c656397223618b4cf41ef5baeaa58db9b2342a197f928a9e3c6a601`。

同一具名 FS Pod 在升级前后各做四段 1000 次 `/proc/cpuinfo` 读取，
逐段墙钟与 FS 服务 cgroup CPU 见
`skills/sysrunc-runtime-validation/data/fs-cpuinfo-stream-218-20261218.csv`。
升级前四段均值为 4.872 秒和 7.155 秒，升级后为 4.462 秒和
5.134 秒。两组分批运行，且共享 FS daemon 仍处理其他 Pod；现场差值
支持进一步优化验证，但不作为隔离的因果估计。升级后的有效
`sysruncfs` CPUinfo 为 111929 字节、72 个 processor，Meminfo 为
957 字节。升级前后的 36 个 FS Pod（含测试 Pod）UID、Ready、重启数
一致。删除测试 Pod 后，原有 35 个 FS Pod 仍完全一致，broker FD
Store 回到 80，FS/broker active，节点 Ready。

复核发现 revision 91 对单核配额仍按宿主完整 CPUinfo 预分配结果缓冲区。
修正后按 `limit/hostCount` 估算容量，避免单核容器为约 100 KiB 的宿主
内容提前分配整块内存。72 CPU 合成基准的最终版两轮为
100.3–101.0 µs、106 KiB、1 次分配；单核配额两轮为
24.3–25.9 µs、1792 字节、1 次分配。完整视图因额外扫描 CPU 数量，
比 revision 91 的本地基准慢约 25 µs，但仍优于原版。相关四个 Go
包的测试再次通过。

最终镜像
`ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:it-218-cpuinfo-stream-limited-20261218`
已推送，远端 digest 为
`sha256:f2c94eb5f735db7a1928d488f3d1ffb87b11dee1895426743cc02ec517706bda`。
218 Helm revision 92 的 installer `imageID` 与远端一致且日志包含
`Done.`；宿主和镜像内 FS SHA-256 均为
`363e241c2869e1a64789e0083dcda911c9aeabb68030372c9c6fb3c47915b500`。
具名 1 CPU、256 MiB 的 FS Pod 在升级前后都显示
`cpu.max=100000 100000`、CPUinfo 1550 字节和 1 个 processor；
Meminfo 读取正常。36 个 FS Pod 的 UID、Ready、重启数在升级前后
一致。删除单核测试 Pod 后原有 35 个 FS Pod 仍一致，broker FD Store
为 80，节点 Ready。

### 218 hostname open 延迟复核（2026-12-18）

在 revision 92 新建无 PVC 的 `sysrunc-fuse-open-218` Pod，确认
`/proc/sys` 的有效挂载为 `fuse sysruncfs`，执行进程 `Seccomp: 2`。
使用静态 `skills/sysrunc-runtime-validation/scripts/fuse-open-read.c` 探针，每个路径连续 100 次操作：

| 路径与操作 | 均值 | p50 | p95 |
| --- | ---: | ---: | ---: |
| `/proc/sys/kernel/hostname` open/close | 19.271 ms | 16.947 ms | 29.187 ms |
| `/proc/sys/kernel/hostname` open/read/close | 17.990 ms | 17.204 ms | 23.176 ms |
| `/proc/sys/kernel/ostype` open/close | 0.068 ms | 0.065 ms | 0.083 ms |
| `/proc/meminfo` open/read/close | 1.195 ms | 0.991 ms | 1.970 ms |
| `/etc/hostname` open/close | 0.061 ms | 0.057 ms | 0.084 ms |

此结果复现了 2026-12-15 的 hostname open 约 20 ms 问题。
`ProcSysKernel.Open` 的 hostname 分支直接返回；只读打开时
`tryProcVirtualOpen` 会通过 `readVirtualProc` 读取快照，而 hostname
的 `ProcSysKernel.Read` 进入 `PassThrough.ReadWithNS`。后者为容器
命名空间读取启动 nsenter agent，是下一步应单独计时的候选开销。
仅凭上述端到端时间不能证明 nsenter 占了全部延迟；优化仍须保留
hostname/domainname 的实时 UTS 视图、嵌套命名空间和 bind mount
覆盖语义。测试 Pod 和探针已清理，原有 35 个 FS Pod 全部 Ready，
broker FD Store 为 80。

### 218 废弃 Pod 父 cgroup 限额改写（2026-12-18）

实验分支移除了 `admission/podcgroup` 控制器、admission 程序的 `--pod-cgroup-controller` 入口，以及 installer DaemonSet 中的 `pod-cgroup` 容器和宿主 cgroup 挂载。Pod 级 CPU、内存限额改由 kubelet 管理；旧的 revision 76 init 限额修复仅保留为历史记录。

本地 `go test ./admission/...`、`helm lint charts/sysrunc` 通过。218 使用 revision 92 的原镜像，仅升级本地 Chart 至 Helm revision 93；installer 从 `pod-cgroup,installer` 变为单独的 `installer`，1/1 Ready，日志以 `Done.` 结束。升级前后 35 个原有 FS Pod 的名称、UID、Ready、重启数完全一致，broker FD Store 为 80。

具名临时 Pod `sysrunc-cgroup-retire-fs-218` 与 `sysrunc-cgroup-retire-direct-218` 同用 `sysrunc` RuntimeClass、200m CPU、128Mi 内存限额，只有前者启用 `sysrunc.io/fs=true`。两者均 Ready；前者 `/proc/cpuinfo` 等路径为真实 `sysruncfs` 挂载，后者无此挂载。两只 Pod 内和宿主各自的 Pod 父 cgroup 都读到 `cpu.max=20000 100000`、`memory.max=134217728`。测试后删除两只临时 Pod，35 个原有 FS Pod 及 broker FD Store 仍与基线一致。

随后按项目 `make build-image` 构建并推送 `ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:it-218-podcgroup-retired-20261218`，远端 digest 为 `sha256:265b26aae7d119011df05a8b116e17d7e3ea4cc8873ae5ca447db8e5eee642b1`。218 Helm revision 94 的 installer `imageID` 与远端 digest 一致，单容器 1/1 Ready，日志以 `Done.` 结束；宿主与本地构建的 admission SHA-256 均为 `fe9980a307c853c4159e46a759edc0c0cc7509450a6cf8f7d4cd71620532eb20`，FS 均为 `e1bebc1c481caa1b89f29532c82ac23c14f94eadde9bef1c03010665ef21d83d`。宿主 admission 的 `--help` 已无旧控制器参数。升级后原有 35 个 FS Pod 的身份、Ready、重启数再次与初始基线完全一致；既有 FS Pod 的 `/proc/cpuinfo` 和 hostname 可读，broker FD Store 为 80，节点 Ready。安装器更新时重建了两个独立 K3s 测试 Deployment 的 Pod，两个新 Pod 最终均为 2/2 Running。

### 218 UTS hostname open 优化与 bind mount 回归（2026-12-18）

候选实现用锁定的 Go 线程进入请求进程的 UTS namespace，通过 `uname` 读取实时 hostname/domainname，恢复原 namespace 后返回；`setns` 失败仍走原 `ReadWithNS`。在 218 的特权 offline-agent 中，用现有 FS Pod 的 PID 执行 `TestReadUTSNameForPID` 通过；FS 服务的有效能力包含 `CAP_SYS_ADMIN`。相关 `go test ./handler/implementations ./seccomp -count=1` 通过。

新建无 PVC、`hostUsers:false` 的 `default/sysrunc-uts-open-218`，确认 `/proc/sys` 是真实 `sysruncfs` 挂载、PID 1 为 `Seccomp: 2`。revision 94 上静态探针连续 100 次测得 hostname open/close 均值 18.662 ms、p50 17.795 ms、p95 24.107 ms；`ostype` 均值 0.110 ms。首个候选镜像 `it-218-uts-hostname-20261218` 升级为 revision 95 后，重建的同配置 Pod 测得 hostname 均值 0.265 ms、p50 0.245 ms、p95 0.374 ms，`ostype` 均值 0.105 ms。修改该 Pod 的 UTS hostname 和 domainname 后，虚拟文件立即返回新值，随后已恢复。

revision 95 暴露回归：在测试 Pod 的 mount namespace 中把专用 `/tmp/hostname-override` bind 到 `/proc/sys/kernel/hostname` 后，mountinfo 已显示覆盖，但 `cat` 仍返回 UTS hostname。原因是 seccomp 的虚拟 open 快路径跳过了实际挂载。修复为对 hostname/domainname 每次读取请求进程 mountinfo，用现有 `procSysMountVisible` 拒绝被覆盖的路径，让内核自行解析；补充反序 mountinfo 测试，避免 mountinfo 行顺序改变后误判。

修复镜像 `ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:it-218-uts-hostname-mountfix-20261218` 已推送，远端 digest 为 `sha256:d7e84be6cbe4c436e90ff28420dc6e6fa36ebc4e0f4aaa172d9e22ecf8f10c8f`。218 Helm revision 96 的 installer `imageID` 与之相同、日志以 `Done.` 结束，宿主与本地 FS SHA-256 均为 `baf6faeacdb4a71b7188f42545f773909a9ee68d463e0d991e1d219d9e4302cb`。新建同配置 Pod 的 hostname open/close 100 次均值 0.623 ms、p50 0.596 ms、p95 0.810 ms；bind 覆盖后 `cat` 返回 `bind-override-218`，而 `hostname` 命令仍返回该 Pod 的 UTS 名称。测试 Pod 已删除。升级与清理后原有 35 个 FS Pod 的 UID、Ready、重启数完全一致，broker FD Store 为 80，FS/broker 服务活跃。现有 crun FS Pod 的 `/proc/sys` 仍为 `sysruncfs`，hostname 可读。已有 Ubuntu systemd Pod `oowy-ubuntu-proc-systemd-fresh-218` 为 `running`，`systemd-resolved` 活跃；10 秒采样 PID 1 和该服务进程的 CPU ticks 均未增加，hostname 可读。

installer 升级时会删除 `runtimeClassName: sysrunc` 的一次性测试 Pod，因此上述升级前后测量使用同配置、不同 UID 的 Pod；结果表明现场延迟大幅下降，但不能单独构成同一进程的严格因果测量。bind mount 的尝试在宿主进入目标 mount namespace 后执行，覆盖随具名测试 Pod 删除而清理。

### 218 hostname 同一 Pod A/B/A 延迟对照（2026-12-18）

为排除上述 UID 变化，创建无 PVC、`hostUsers:false`、不指定 `runtimeClassName` 的 `default/sysrunc-uts-samepod-218`。默认 handler 实际启用了 FS：`/proc/sys` 为 `fuse sysruncfs`，PID 1 为 `Seccomp: 2`，hostname 可读。整个三阶段 Pod UID 均为 `1450fd3e-8429-42e3-ac61-0edecb653287`，Ready 且容器重启数为 0。静态探针在相同容器中逐段执行 100 次 open/close：

| Helm revision / FS 镜像 | hostname 均值，两段 | `ostype` 均值 |
| --- | ---: | ---: |
| 96，修复版 | 0.598 / 0.700 ms | 0.085 ms |
| 97，旧版 `it-218-podcgroup-retired-20261218` | 18.551 / 18.702 ms | 0.070 ms |
| 98，恢复修复版 `it-218-uts-hostname-mountfix-20261218` | 0.613 / 0.703 ms | 0.075 ms |

每次 Helm 升级均等待 installer 完成 `Done.`、原 Pod 的虚拟 hostname 读取及真实 FUSE 挂载恢复后测量。revision 98 的 installer `imageID` 为已验证 digest `sha256:d7e84be6cbe4c436e90ff28420dc6e6fa36ebc4e0f4aaa172d9e22ecf8f10c8f`，宿主 FS SHA-256 恢复为 `baf6faeacdb4a71b7188f42545f773909a9ee68d463e0d991e1d219d9e4302cb`。测试 Pod 已删除；原有 35 个 FS Pod 的 UID、Ready、重启数与测试前逐项一致，broker FD Store 为 80，节点 Ready，FS/broker 服务活跃。A/B/A 在同一 Pod 内复现了约 27–31 倍的延迟差；该现场测量仍受节点负载和 daemon 重启影响，不能单独量化 CPU 收益。

### 218 FS 恢复扫描重复读取宿主 mountinfo（2026-12-18）

多次 Helm 升级后，FS 恢复扫描约有 80 个候选、190 次挂载修复尝试，完成时间常为 11–13 秒。对旧版做一次受控重启后，按新 FS 主进程和 worker PID 采集 `perf`：4282 个样本、无丢样，约 46.31% 的采样栈包含 `recovery.liveDevice`，紧接着是完整宿主 mountinfo 的读取和解析。`RepairMounts` 原先对同一次调用中的每个待替换挂载都重复执行该检查。第一次按 systemd service cgroup 采样仅得到 100 个旧进程样本，因为重启会重建 cgroup；它不用于热点判断。

修复将同一次 `RepairMounts` 的宿主 mountinfo 只读取一次，构造 `Device` 集合后逐项检查。目标挂载 FD、源 root FD 仍按原流程固定，设备复用防护及挂载修复顺序保留。`go test ./fs/recovery -count=1` 通过，包含宿主树设备与路径边界的测试。

在同一 218 节点依次比较旧版、候选版，再回旧版和候选版；恢复日志均报告 80 个候选、约 190 次尝试、失败 0：

| 版本与条件 | 扫描耗时 | 尝试 / 成功 / 不支持 |
| --- | ---: | ---: |
| 旧版 revision 108，受控重启 | 11105 ms | 190 / 137 / 53 |
| 旧版 revision 108，采样干扰下重启 | 18162 ms | 191 / 136 / 54 |
| 候选版 revision 109，Helm 升级 | 5563 ms | 194 / 141 / 49 |
| 候选版 revision 109，受控重启 | 5253 ms | 191 / 140 / 49 |
| 旧版 revision 110，Helm 升级 | 12476 ms | 193 / 131 / 58 |
| 候选版 revision 111，Helm 升级 | 5260 ms | 190 / 142 / 47 |

排除 perf 干扰的旧版窗口为 11.1/12.5 秒，候选版三次为 5.3–5.6 秒。它们是共享节点上的现场时间，不构成固定比例的 CPU 降幅；调用栈提供了具体热点证据。候选镜像 `ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:it-218-recovery-device-snapshot-20261218` 已推送，远端 digest 为 `sha256:7f85fb059a651b240d4fcdf8fe82ef61a16c9ed43f3cd66bfdc75319d9a97e11`。最终 revision 111 的 installer `imageID` 一致、日志以 `Done.` 结束，宿主与本地 FS SHA-256 均为 `324156c8ef3fafa5dbc2ee320b54ac13b63fc970ccbf354e00bab599898f74ff`。

最终 35 个原有 FS Pod 的 UID、Ready、容器重启数逐项与首次重启前基线一致；broker FD Store 回到 80。无 PVC、`hostUsers:false` 的 Ubuntu systemd Pod 保留原 UID、零重启，`systemctl is-system-running` 为 `running` 且虚拟 `/proc/uptime` 可读；现有 crun Pod 的 `/proc/uptime` 仍挂载为 `sysruncfs` 并可读。宿主临时 perf 文件和本地基线文件已删除。

### 218 FS 恢复跳过无子挂载的 staging namespace（2026-12-18）

对 revision 111 重启后的新 FS 进程采样，`recovery.RunMountHelper` 调用栈约占 34%，其中 `unix.Unshare(CLONE_NEWNS)` 及内核 `copy_mnt_ns` 约占 18%。采样期间扫描耗时 13494 ms，受到 perf 干扰，不作为无采样耗时对照。原 helper 即使计划中没有子挂载，也会先进入目标 mount namespace、返回宿主并创建 staging namespace。现在仅在至少一个待修复挂载含子挂载时执行这段准备；有子挂载的整批计划仍按原顺序克隆、暂存和替换，所有路径进入目标 namespace 后仍核对 mount ID。

本地 `go test ./... -count=1` 在 `fs/` 通过。当前源码编译的 `TestMountRecoveryPrivileged` 经 218 offline-agent 进入宿主 `nsenter -t 1 -m -p -r` 后通过，覆盖真实 FUSE 的普通文件、共享 `/proc`、静默断连和嵌套子挂载；测试二进制已从 Pod 与宿主清理。

镜像 `ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:it-218-recovery-staging-fast-20261218` 已推送，远端 digest 为 `sha256:c69a383d500daefedf374f5e8355c6901aa666fd644bd657ed7de0cc8ff95272`。218 Helm revision 112 的 installer `imageID` 与其一致、日志以 `Done.` 结束；宿主与本地 `sysrunc-fs` SHA-256 均为 `c792a500502e64a6784369c174fd14cb5100347aded18f5dc91898e6017d5b4b`。该次安装器更新了其他二进制，按既有规则重建了 `runtimeClassName: sysrunc` 的 Pod；以下稳定性断言仅针对升级前保存的 35 个 FS 注解 Pod。

| 条件 | 候选 | 扫描耗时 | 尝试 / 成功 / 不支持 / 失败 |
| --- | ---: | ---: | ---: |
| revision 111，无 perf 的既有三次恢复 | 约 80 | 5253–5563 ms | 约 190 / 约 140 / 约 50 / 0 |
| revision 112，Helm 升级 | 80 | 3343 ms | 190 / 136 / 53 / 0 |
| revision 112，受控 FS 重启 | 80 | 3215 ms | 190 / 136 / 53 / 0 |

revision 112 的两次恢复后，35 个原有 FS Pod 的名称、UID、Ready 与重启数逐项和升级前一致，broker FD Store 均为 80，FS 与 broker 服务活跃。原有 `hostUsers:false` Ubuntu systemd Pod 的 `systemctl is-system-running` 为 `running`，Ubuntu 与 crun Pod 的 `/proc/uptime` 均可从真实 FUSE 挂载读取。现场耗时下降与采样热点一致，但共享节点负载变化仍会影响绝对时间；本次没有独立量化内核 CPU 降幅。

后续对 revision 112 的新 FS 主进程和 worker 再采样：2598 个样本、丢样 0。采样期间 80 候选的扫描耗时 9260 ms，不能与无采样的 3215–3343 ms 直接比较。调用栈中 `RepairMounts` 约占 16.8%，`RunMountHelper` 约占 15.7%，`reapAdoptedContainerChildren` 约占 16.5%；`copy_mnt_ns` 仍约占 8.8%，其中包含有子挂载必须使用的 staging 路径。现场 FS 主进程有 391 个线程，reaper 每秒遍历 `/proc/self/task/*/children`。另一次未重启的 10 秒空闲采样只有 69 个样本，其中约 50.7% 的调用栈属于每秒写入的崩溃恢复 checkpoint，约 14.3% 属于 reaper；相邻一次 `/proc/<主进程>/stat` 读取显示 10 秒约消耗 1.11 CPU 秒。该样本量和共享节点负载不足以支持直接调低 checkpoint 频率或移除 reaper 轮询；后续优化需先验证待处理 listener 的崩溃恢复窗口及子进程清理时延。采样后 35 个 FS Pod 均 Ready，FS/broker 活跃、broker FD Store 为 80，宿主 perf 文件已删除。

checkpoint 每秒写入约 1.4 MiB；80 条容器记录里 `Mounts` 约占 1.22 MiB，但仅有 28 种内容，`ProcMask` 约占 179 KiB、仅有 3 种内容。两秒内原始 JSON 哈希变化，将容器和挂载数组排序后内容相同。尝试保持 v1 格式并预编码重复数组，本地基准从约 0.60 ms/次恶化到约 2.16 ms/次，已撤回。另一候选按稳定顺序序列化，并在内容相同时保留 checkpoint inode、更新时间戳；本地 80 容器基准为稳定约 0.80 ms/次、变化约 0.86 ms/次。候选镜像 `it-218-checkpoint-stable-20261218` 的远端 digest 为 `sha256:d00f06c495158e85eaf55862061e11b2f3b2ed2c6f909b4a96ac21a5235ee490`，Helm revision 113 的 installer `imageID` 一致、日志 `Done.`、宿主 FS 哈希为 `34818d11d3b74de122cd9518c1f518811d74c4ad0d78748034a52f9b0aa90039`。稳定的 10 秒窗口里 inode 保持不变、mtime 更新，FS 主进程 CPU ticks 从 746/272 到 813/284，合计 0.79 CPU 秒；旧版相邻窗口的 5364/1359 到 5415/1372，合计 0.64 CPU 秒。共享节点窗口不能严格归因，但没有显示 CPU 收益，且本地收益很小，因此未保留候选代码。Helm revision 114 已恢复上一版镜像 `it-218-recovery-staging-fast-20261218`，远端 digest `sha256:c69a383d500daefedf374f5e8355c6901aa666fd644bd657ed7de0cc8ff95272`，宿主 FS 哈希恢复为 `c792a500502e64a6784369c174fd14cb5100347aded18f5dc91898e6017d5b4b`。最终 35 个原有 FS Pod 的 UID、Ready、重启数与候选升级前一致，Ubuntu systemd 为 `running`，broker FD Store 为 80。

### 218 checkpoint 流式编码与空闲 CPU 复测（2026-12-18）

revision 114 的 30 秒 FS 主进程空闲采样有 397 个样本、丢样 0：checkpoint 调用栈约占 34.3%，GC 约占 42.5%，reaper 约占 13.5%。现场有约 406 个 FS 主进程线程，其中约 80 个等待 FUSE 读取；更改每秒 reaper 兜底周期可能延迟短命容器退出，因此本轮保持不变。将 `WriteRestart` 从 `json.Marshal` 生成完整字节切片、再写入临时文件，改为 `json.Encoder` 直接写临时文件；仍执行 `Sync`、关闭及原子 `Rename`，保持 v1 JSON 可读和每秒写入。模拟 80 容器大 checkpoint 的本地三轮基准从 1.99–2.08 ms/次、2.42–2.67 MiB 分配，降至 1.72–1.74 ms/次、11–23 KiB 分配。`fs/` 全量 `go test ./... -count=1` 通过。

测试镜像 `ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:it-218-checkpoint-stream-20261218` 已推送，远端 digest `sha256:0776c30937929322a0a6c2ffb31ce86d4a0ba2193b9d3ad2e7f0f52c21d66c41`。218 Helm revision 115 的 installer `imageID` 与远端一致，日志以 `Done.` 结束，宿主与本地 FS SHA-256 均为 `321d3972eb99e8862fc0f78634ba81b196a846e41afd8b13b6df865a7951f7c8`。现场 checkpoint 为 `Version: 1`、`Clean: false`、80 条容器记录，间隔三秒的 inode 和 mtime 均更新。升级前两个 10 秒 FS 主进程窗口分别消耗 1.12、1.15 CPU 秒，升级后为 0.54、0.98 CPU 秒；另一次升级后 30 秒采样有 361 个样本、丢样 0，GC 栈约占 37.5%，checkpoint 约占 39.6%，reaper 约占 13.5%。这些共享节点的短窗口不能单独证明线上 CPU 降幅；本地基准明确证明大块临时内存分配减少。

revision 115 升级及随后受控重启的恢复计数均为 80 个候选、190 次尝试、失败 0；受控重启扫描为 2820 ms。35 个原有 FS Pod 的名称、UID、Ready、重启数与升级前逐项相同，broker FD Store 为 80，FS/broker 服务活跃。原有 `hostUsers:false` Ubuntu systemd Pod 为 `running`，Ubuntu 与 crun Pod 的 `/proc/uptime` 均从真实 FUSE 挂载读取。

为覆盖脏 checkpoint 的真实崩溃读取，使用 revision 115 对应 FS 二进制和当前 OCI adapter，在 218 宿主私有 mount/PID namespace 内运行 `TestOCIRealFuseBrokerCrash`。测试把 `/run/sysrunc` 与 `/dev/shm` 挂载为私有 tmpfs，仅 SIGKILL 自己启动的 FS，保留独立 broker；测试前确认 FS 二进制 SHA-256 与宿主已安装版本一致。上游 `/usr/bin/sysrunc` 和 `/usr/local/bin/crun-1.30.1` 分别在 3.62/3.32 秒内通过：OCI PID 保持不变，虚拟文件读取恢复，候选/尝试/成功/失败均为 1/1/1/0。共享宿主 FS 未重启，测试二进制和探针已从宿主、offline-agent Pod 与本地清理；最终 35 个原有 FS Pod 均 Ready、FS/broker 活跃、broker FD Store 为 80。此项验证脏 checkpoint 的隔离真实 FUSE 崩溃路径；不代替共享宿主服务的非正常退出试验。

### 218 runc/crun/youki 同 snapshotter 空闲常驻负载对照（2026-12-18）

在 Helm revision 115 的 FS 上，临时为上游 runc 1.3.7、crun 1.30.1、官方 youki 0.8.0 musl 建立直连 handler，并为 youki 建立 adapter handler；所有直连、adapter 空载和 adapter+FS handler 均使用 `sysrunc` snapshotter。youki 二进制 SHA-256 为 `e101875d5181e7ea439ec2d416e7b5d5c909c146bef4788f2e0dc7203ed562f9`，adapter 副本与宿主已安装 wrapper SHA-256 均为 `10b570a22676e955a59621b0ccdc597a28e8d6a34f7f4f13c88b65354f767a46`。`k3s crictl info` 已核对四个临时 handler 的 `BinaryName` 与 snapshotter；Helm revision 116 仅临时允许 `sysrunc-youki-idle-218` 使用 FS 注解。九只 Pod 均在 `server1` 使用 BusyBox 1.36、相同请求/限额和 `/bin/sleep 36000`，统一不设置 `hostUsers`，因此不涵盖 youki 不支持的 ID 映射挂载情形。

首次只复制 youki adapter wrapper 时，两只 adapter Pod 的 sandbox 创建失败，kubelet 报 wrapper exit 1；补齐同目录 `sysrunc-oci-prep` 和 `sysrunc-oci-hook` 后重试成功。九只 Pod 随后均 Ready、零重启；当前 `crictl pods` 的 sandbox handler 与预期相符。三只 FS Pod 的 `/proc/cpuinfo` 设备号与有效 `fuse sysruncfs` 挂载匹配且可读，其余六只没有该挂载。runc/crun 的直连与 adapter 空载 PID 1、exec 均为 `Seccomp: 0`，FS 均为 `2/2`；youki FS 为 PID 1 `2`、exec `0`，故不能把高频 exec 负载视为相同安全路径。本次测的是空闲，不包含启动失败阶段或 exec 读取阶段。

四个连续窗口各约 15.4 秒，同时读取九只 Pod 的**父 cgroup** `cpu.stat`、`memory.current`，并读取对应 containerd shim 的 CPU ticks、PSS。下表为四段中位数；原始逐窗口 CSV 见 [`k8s-idle-three-runtime-matched-218-20261218.csv`](skills/sysrunc-runtime-validation/data/k8s-idle-three-runtime-matched-218-20261218.csv)。

| 上游运行时 | 模式 | Pod CPU / 15 秒 | Pod 内存 | shim CPU / 15 秒 | shim PSS |
| --- | --- | ---: | ---: | ---: | ---: |
| runc | 直连 | 0 ms | 4704 KiB | 35 ms | 5411 KiB |
| runc | adapter 空载 | 0 ms | 4704 KiB | 30 ms | 5724 KiB |
| runc | adapter+FS | 0 ms | 4708 KiB | 35 ms | 5571 KiB |
| crun | 直连 | 0 ms | 3636 KiB | 35 ms | 5670 KiB |
| crun | adapter 空载 | 0 ms | 3640 KiB | 30 ms | 5563 KiB |
| crun | adapter+FS | 0 ms | 3644 KiB | 35 ms | 5492 KiB |
| youki | 直连 | 0 ms | 4792 KiB | 35 ms | 5433 KiB |
| youki | adapter 空载 | 0 ms | 4832 KiB | 35 ms | 5535 KiB |
| youki | adapter+FS | 0 ms | 4956 KiB | 35 ms | 5602 KiB |

Pod 父 cgroup 的 0 ms 经过正向校验：一只 runc 直连 Pod 执行 1000 次 `/proc/meminfo` 读取后，同一计数从 266069 增至 1959346 µs，增加约 1.69 CPU 秒。空闲状态下未观察到 adapter 空载带来可测的 Pod CPU 增量；各模式 shim CPU 都为每段约 20–50 ms。Pod 内存差异为数 KiB 到 164 KiB；shim PSS 在同一只 Pod 的四段之间也可波动数百 KiB，不能据中位数推断稳定的 adapter 内存增量。共享 FS daemon 的四段 CPU 为 1056–1529 ms，内存约 274–284 MiB；它同时服务原有 35 个 FS Pod，不能把总数或变化分摊给新增三只 FS Pod。本轮没有隔离 FS daemon 的常驻负载，因此精确的单 Pod 总开销仍未证实。

测试后删除九只具名 Pod，broker FD Store 从 86 回到 80；删除四个 RuntimeClass、宿主 drop-in、youki 与 adapter 临时二进制，Helm revision 117 恢复 `admission.additionalRuntimeClasses=[]`，重启 K3s 并确认四个临时 handler 从加载配置消失。最终 `server1` Ready、FS/broker 活跃，原有 35 个 FS Pod 的名称、UID、Ready、重启数与测试前逐项一致。本轮首次运行的采样脚本在开始时核对 Pod 身份、零重启，且四段均能读取同一 Pod cgroup 与 shim PID；结束后脚本增加了再次核对 Pod UID、容器 ID、Ready 和重启数的检查，首次 CSV 尚不包含这项后置断言。

### 218 独立 FS daemon 的单容器空闲采样（2026-12-18）

为排除上述 35 个原有 FS Pod 的背景负载，在 218 宿主的私有 mount/PID namespace 中使用已安装的 FS 与 OCI adapter，分别启动独立 FS daemon 和一只真实 FUSE OCI 容器。runc 1.3.7、crun 1.30.1、官方 youki 0.8.0 musl 各运行两轮，每轮用全新 daemon；youki 二进制 SHA-256 与上节一致。FS、wrapper、prep、hook 的宿主 SHA-256 分别为 `321d3972eb99e8862fc0f78634ba81b196a846e41afd8b13b6df865a7951f7c8`、`10b570a22676e955a59621b0ccdc597a28e8d6a34f7f4f13c88b65354f767a46`、`41c7b197f69907e7f99e440db3937be97dba36542f11e4cb1e8249af3747bc62`、`73230e330d846d72a4ddd5ef7ee76d1fc17716a0fd14805d07c86aa2f859dcd2`。测试先测空 daemon，再让容器启动、确认 14 个真实 FUSE 挂载及读取和 OCI exec，测容器空闲。每阶段连续采集 3 个 10 秒窗口；CPU 累加 FS 主进程及 `proc`、`fuse`、`ticker` 三个 worker 的 `/proc/<pid>/stat` user+system ticks，PSS 累加四个进程的 `smaps_rollup`，并要求每个窗口的 worker PID 集合稳定。第二轮在采样结束后还复核 OCI state 为 `running`、PID 未变及 14 个 FUSE 挂载仍在。原始逐窗口数据见 [`oci-isolated-fs-idle-all-processes-218-20261218.csv`](skills/sysrunc-runtime-validation/data/oci-isolated-fs-idle-all-processes-218-20261218.csv)。

| 上游运行时 | 轮次 | 空 daemon CPU / 10 秒 | 单容器 CPU / 10 秒 | 空 daemon PSS | 单容器 PSS |
| --- | ---: | ---: | ---: | ---: | ---: |
| runc | 1 | 10 ms | 10 ms | 20309 KiB | 26381 KiB |
| runc | 2 | 10 ms | 10 ms | 20331 KiB | 28076 KiB |
| crun | 1 | 10 ms | 10 ms | 20181 KiB | 27983 KiB |
| crun | 2 | 10 ms | 10 ms | 20239 KiB | 27931 KiB |
| youki | 1 | 10 ms | 10 ms | 20205 KiB | 28459 KiB |
| youki | 2 | 10 ms | 10 ms | 20431 KiB | 28308 KiB |

六个独立用例均通过，单只空闲 OCI 容器没有造成 FS 进程组持续高 CPU。CPU 计数的粒度为 10 ms；两轮 runc 的单容器 PSS 中位数相差 1695 KiB，说明不能把单次 PSS 当作固定开销。PSS 差值还包括 FS 首次处理注册、挂载和读取后保留的 Go 堆，不能直接解释成单 Pod 长期内存配额。此项不包含 Kubernetes shim、snapshotter 或并发容器，因此不能取代上节的 Kubernetes 总开销缺口。上一版只统计 FS 主进程，遗漏三个 worker；其 6330–11344 KiB 等 PSS 数字不能作为 FS 进程组总量，已由上表替换。首次合跑时测试名称过滤过宽，额外执行了宿主缺少 `containerd` 命令的无关子测试；精确过滤后 runc/crun 通过。多窗口 youki 首次采集期间，宿主 systemd 在 14:23:54 停止并重启 K3s，`kubectl exec` 连接断开，未产生有效数据；节点和 35 个 FS Pod 恢复 Ready 后重跑通过。测试只创建私有 namespace 和具名 `/tmp` 文件，未主动重启共享服务。

### 218 K3s 重启后的宿主 systemd 与 Docker 回归（2026-12-18）

上述 14:23:54 的 K3s 重启后，读取 `default/oowy-ubuntu-proc-systemd-fresh-218`（Ubuntu 22.04，UID `96657c5f-aa2f-40c1-b537-63e075843dbd`）与 `default/oowy-rocky-proc-systemd-fresh-218`（Rocky Linux 10，UID `7b25dd00-f0a8-4dae-a6c9-8985c1ff8467`）。两者均为 `hostUsers:false`、不设 `runtimeClassName`、启用 `sysrunc.io/fs=true`，Ready 且零重启。当前 CRI 默认 handler 为 `runc`，实际 `BinaryName=/usr/bin/sysrunc-oci-runtime`、`snapshotter=sysrunc`；两个当前 sandbox 的 `runtimeHandler` 为空，符合默认 handler。两只 Pod 的 PID 1 均为 systemd，`systemctl is-system-running=running`、失败单元为空，`/proc/cpuinfo` 与 `/proc/sys` 均有 `fuse sysruncfs` 挂载且可读；`findmnt -T /proc/cpuinfo` 确认当前有效设备分别为 `0:7538`、`0:7983`，与 mountinfo 一致。PID 1 为 `Seccomp: 2`，UID map 非恒等。每只 Pod 都读取到 2 个 processor、`MemTotal: 3145728 kB`、`cpu.max=200000 100000`、`memory.max=3221225472`，与 2 CPU、3Gi 限额相符。

各用 10 秒窗口读取容器内 `/proc/<pid>/stat` 的 user+system ticks：Ubuntu 的 PID 1、journald（PID 69）、systemd-resolved（PID 357）均增 0；Rocky 的 PID 1、journald（PID 74）均增 0，Rocky 的 systemd-resolved 未运行。窗口中相应服务 PID 未变；这次没有复现 systemd 或 resolved 的 100% CPU。该窗口只覆盖现存测试 Pod，不证明旧进程持有断开 FUSE FD 时可自动恢复。

另外检查 `default/sysrunc-oowy-rocky-docker-recheck-218`（UID `c40a3172-058e-4a74-b029-88e93849da09`）及 `default/sysrunc-oowy-ubuntu-default-218-5656794c6f-bsxlc`（UID `76771b80-ce6b-4b71-a986-e2f1d9b82216`）。两者均为 `hostUsers:false`、默认 handler、FS 注解、2/2 Ready、零重启；systemd 为 `running`，`docker.service` 为 `active`，内层 Docker 数据目录 `/var/lib/docker-vfs`、驱动 `vfs`。`findmnt -T /proc/cpuinfo` 确认两只外层 Pod 的当前有效 `sysruncfs` 设备分别为 `0:7976`、`0:7447`。分别用已缓存的 `ccr.ccs.tencentyun.com/afan-public/nginx:latest` 临时启动子容器，发布 `127.0.0.1:18081/18082:80`；首次 curl 在 nginx 就绪前收到一次连接重置，有限重试后两者均返回 HTTP 200。两只子容器内 `getent hosts example.com` 成功，`curl http://example.com/` 均返回 HTTP 200。退出时 trap 删除具名子容器，随后 `docker ps -a` 确认没有残留；四只外层 Pod 的 UID、Ready、重启数在测试结束时与记录值一致。

### FS 并发检查与 gVisor userns 上游状态（2026-12-18）

当前实验分支运行 `cd fs && go test -race ./worker ./recovery ./seccomp -count=1`，三个包均通过，未发现 Go race detector 可见的并发竞争。此测试不包含需要显式启用的真实 FUSE 集成路径；上文 218 真实 FUSE 用例单独证明该路径。

重新查询 gVisor GitHub API：修复 `hostUsers:false` CRI Pod 用户命名空间的 PR [#14996](https://github.com/gvisor/gvisor/pull/14996) 为 `open`、`merged=false`，head `c168e3e5ab444d270483802136723b135b17fe9d`；最新正式 release 为 `release-20261214.0`（2026-12-16 发布）。当前没有已合并到正式 release 的该项修复。218 先前 `release-20261207.4` 的 gofer user namespace 失败仍是 gVisor 验收缺口；未用 release 14 重新创建 Pod，不能将上游状态检查算作新版运行测试。

### FS 缓存文件偏移读取修复与 218 已安装版本复测（2026-12-18）

`fs/state/container.go` 的缓存读取曾在读锁下初始化 `dataStore` map，且用请求缓冲区长度判断偏移是否越界，可能把有效偏移误判为 EOF。现改为只读 map、以缓存内容长度判断 EOF，并复制结果到调用方缓冲区。新增 state、handler 缓存偏移单测及真实 FUSE OCI 偏移用例。本地 `cd fs && go test ./... -count=1`、`go test -race ./state ./handler/implementations -count=1` 通过。218 私有 mount/PID namespace 中，runc、crun、youki 各通过 12 个 standard、12 个 nested-system、rootfs-only、FS+rootfs，共 78 个真实 FUSE 用例。旧 FS 也通过新增 OCI 偏移探针，可能被 FUSE 内核缓存遮蔽；因此该探针不构成旧版失败、新版通过的 A/B 证明，缺陷由直接 state/handler 测试覆盖。

测试镜像 `ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:it-218-cache-offset-20261218` 已推送，远端 digest 为 `sha256:d2b1c560f9be07ac1e84035d50b20f65dd891c288f436f4cecd9ee6902e5d3ee`。218 Helm 服务端 dry-run 通过，测试 release 从 revision 117 升到 118。installer `imageID` 与远端 digest 相同，readiness 标记已出现，日志以 `Done.` 结束；宿主 `/usr/bin/sysrunc-fs` 与本地构建哈希均为 `0931464b3a18630d35c69b875c419851cde18fd7238597190c964a48306da937`。`sysrunc.service`、broker、FS 和 snapshotter 均为 active。安装器按既有规则删除了三个 `runtimeClassName: sysrunc` 的 Deployment Pod；对应的 Ubuntu 和两个独立 K3s Deployment 均重建为 1/1 Available。

新建无 PVC 的 `default/sysrunc-offset-fresh-218`，使用默认 handler、`hostUsers:false`、FS/seccomp 注解及 nginx 镜像。服务端 dry-run 注入 `Localhost/sysrunc-fs.json`；实际 Pod Ready、零重启，PID 1 与 exec 均为 `Seccomp: 2`。`/proc/cpuinfo` 的有效挂载为 `fuse sysruncfs`，偏移 512 读取返回请求的 64 字节，Pod IP 的 HTTP 返回 200。稳定超过 30 秒后 UID、容器 ID 和重启数未变。已有 Ubuntu/Rocky systemd Pod 均为 `running`、虚拟 `/proc/cpuinfo` 可读；另两只专用 Ubuntu/Rocky Docker Pod 的 `docker.service` 为 active、驱动为 `vfs`。本轮没有重新拉取 Docker 镜像或重测子容器网络，相关完整行为见前节记录。

删除具名 nginx Pod 后，broker FD Store 从测试期间的 82 回到基线 80。原有 35 个 FS 注解 Pod 的名称、UID、Ready 和各容器重启数与升级前保存的基线逐项相同；`server1` 为 Ready。

### revision 118 共享 FS checkpoint CPU 复核（2026-12-18）

在 revision 118、35 个原有 FS Pod 持续运行的 218 宿主上，对当前 `sysrunc-fs.service` 主进程 PID 278098 做 20 秒 `perf record -g`：记录 9391 个样本、丢失 0。调用栈中每秒崩溃恢复 checkpoint 约占 39%，其中 `SaveRestart` 约 35%、`WriteRestart` 约 26%，JSON 编码约 25%；reaper 约占 10%，GC 也占显著部分。另取相邻 10 秒的服务 cgroup 计数，`CPUUsageNSec` 从 62280298000 增至 63260784000，增加约 0.98 CPU 秒，相当于该窗口约 0.10 核。perf 相对占比不能单独解释成绝对 CPU 使用率；本次没有观察到 FS 接近单核 100% 的空闲占用，也没有足够证据安全降低每秒 checkpoint 频率。

当前分支在 `fs/` 运行 `go test -race ./... -count=1`，全部有测试的包通过；需显式启用的真实 FUSE 集成仍由前节 218 用例覆盖。采样后 `server1` Ready，broker FD Store 仍为 80，Ubuntu/Rocky systemd Pod 均为 Running、零重启。本次仅采样，没有改动共享服务配置或测试 Pod。

### reaper 空闲扫描优化与 218 复测（2026-12-18）

旧 reaper 每秒在没有退出子进程时仍遍历 `/proc/self/task/*/children`；218 FS 进程有数百个线程，revision 118 的 20 秒 perf 中该路径约占 9.6%。现在先用 `waitid(P_ALL, WEXITED|WNOHANG|WNOWAIT)` 无副作用地探测可等待的退出子进程；没有时跳过线程遍历，有时继续原扫描，探测出错也回退原扫描。保留 SIGCHLD 和每秒兜底扫描的触发机制，不改变已退出子进程的回收条件。新增测试确认探测不会提前领取子进程。当前本地空闲基准三轮从约 56.3–56.6 µs/次、83 次分配降至约 0.47 µs/次、零分配；`cd fs && go test ./... -count=1`、`go test -race ./nsenter ./recovery -count=1` 均通过。

按项目 `make build-image` 推送 `ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:it-218-reaper-waitid-20261218`，远端 digest 为 `sha256:29cba3c15c8388dfe128615119be64e1116a38518a16b5e6d34524f767c63d29`。218 Helm 服务端 dry-run 通过，测试 release 从 revision 118 升到 119；installer `imageID` 与远端 digest 一致、readiness 标记出现、日志以 `Done.` 结束。宿主及本地构建的 FS SHA-256 均为 `aefe47672b6f689cde8457a81246c216ce0bbae50c811b273e0ec5bf9133ecf0`，Sysrunc、broker、FS、snapshotter 服务均 active。安装器重建的 Ubuntu 与两个独立 K3s Deployment 都恢复为 1/1 Ready。

新建默认 handler、`hostUsers:false`、FS/seccomp 注解的 `default/sysrunc-reaper-fresh-218`，服务端 dry-run 注入 `Localhost/sysrunc-fs.json`。实际 Pod 使用有效 `sysruncfs` 挂载，PID 1 和 exec 均为 `Seccomp: 2`，虚拟 `/proc/cpuinfo` 可读、HTTP 200；稳定超过 30 秒后 UID 与容器 ID 不变、零重启。删除该具名 Pod 后，在宿主私有 mount/PID namespace 中使用已安装的 FS/adapter 和上游 runc 1.3.7、crun 1.30.1 跑真实 FUSE：每种运行时通过 12 个 standard、12 个 nested-system、rootfs-only、FS+rootfs，共 52 个用例。首次运行因宿主没有名为 `runc` 的命令，OCI spec 生成失败；在专用测试目录链接 `/usr/bin/sysrunc` 为 `runc` 后全数通过。这是测试前置条件，不是运行时故障；此次过滤了 containerd-shim/CRI 子测试。

原有 35 个 FS Pod 的名称、UID、Ready 和重启数与升级前逐项相同；broker FD Store 为 80，`server1` Ready，已有 Ubuntu/Rocky systemd 均为 `running`，虚拟 `/proc/cpuinfo` 可读。测试后、保持 35 个 FS Pod 的 20 秒 perf 有 8662 个样本、丢失 0，reaper 整条路径约占 0.08%；相邻 10 秒 FS 服务 CPU 为约 1.12 秒，而升级前另一个 10 秒窗口约为 0.98 秒。两个窗口的共享负载不同，不能据此断言服务总 CPU 降低；可以确认空闲线程遍历热点已基本消失。

### revision 119 三运行时短命 FS 容器高频回归（2026-12-18）

依验收 skill 使用 218 已安装的 FS/adapter、上游 runc 1.3.7、crun 1.30.1 与官方 youki 0.8.0 musl，对 BusyBox 1.36 运行 `compare-oci-overhead.py --modes adapter-fs --runtimes runc,crun,youki --warmup 3 --rounds 30`。youki 从官方 release 代理下载，SHA-256 为 `e101875d5181e7ea439ec2d416e7b5d5c909c146bef4788f2e0dc7203ed562f9`，与既有验收记录一致。宿主 FS 哈希仍为 `aefe47672b6f689cde8457a81246c216ce0bbae50c811b273e0ec5bf9133ecf0`。

首次把 `ctr images mount --rw` 放在私有 mount namespace 内执行，`ctr` 返回了挂载路径，但该命名空间中 rootfs 仍是空目录，第一轮报 `/bin/true: no such file or directory`。在宿主 mount namespace 先挂载可写 rootfs 并确认 `/bin/true` 存在，然后创建私有 mount namespace 运行脚本，问题消失。这是测试挂载可见性错误；该失败不计入运行时回归。

重跑后，每种运行时的 3 轮预热、30 轮计时和 30 轮 RSS 阶段全部完成，共 180 条测量记录。原始数据见 [`oci-reaper-waitid-218-20261218.csv`](skills/sysrunc-runtime-validation/data/oci-reaper-waitid-218-20261218.csv)。

| 上游运行时 | OCI `run` 墙钟中位数 | 启动 CPU 中位数 | 峰值 RSS 中位数 |
| --- | ---: | ---: | ---: |
| runc | 326.17 ms | 186.69 ms | 12,518 KiB |
| crun | 146.05 ms | 105.59 ms | 12,508 KiB |
| youki | 221.99 ms | 164.18 ms | 12,508 KiB |

这些数值来自共享 218 节点的本次阶段，不能直接与旧 revision 的分批中位数解释为 reaper 改动的启动收益。脚本退出后工作目录和具名 OCI 进程均不存在；测试 rootfs 已卸载，宿主具名临时目录已删除。原有 35 个 FS Pod 的名称、UID、Ready 和重启数与测试前逐项一致，broker FD Store 为 80，FS/broker 服务 active、`server1` Ready，测试窗口的 FS error 级日志为空。

### reaper 跨 PID namespace 回收定向验证（2026-12-18）

为补足 reaper `waitid` 快速路径的边界，在 `fs/nsenter` 增加需显式启用的特权测试 `TestReaperClaimsExitedChildInNestedPIDNamespace`。测试进程以 `CLONE_NEWPID` 启动一个短命子进程，确认其 PID namespace 与自身不同；用 `waitid(P_PID, WNOWAIT)` 确认目标已退出，再要求 `hasExitedChild()` 检测到可等待子进程，调用原 reaper 扫描后以 `wait4` 的 `ECHILD` 确认目标已被领取。失败路径会终止并等待自己创建的子进程，避免留下僵尸。普通本地测试跳过这个需要命名空间权限的用例；`cd fs && go test -race ./nsenter -count=1` 通过。

将当前测试二进制放入 218 宿主具名 `/tmp` 路径，经 offline-agent 进入宿主 mount/PID/root 视图，设置 `SYSRUNC_REAPER_PIDNS_INTEGRATION=1` 后运行 20 次，全部通过。此项直接验证不同 PID namespace 的可等待子进程不会被 `waitid` 空闲快路径跳过；它使用独立测试进程，不代替共享 FS 的长期运行稳定性或真实 OCI 启动回归，后者已在上节分别验证。

### 共享 FS 崩溃恢复预检与 revision 123 验证（2026-12-18）

在 revision 119 的一次共享 FS SIGKILL 后，服务循环启动失败。宿主 `/var/lib/sysruncfs/sysrunc-reaper80-youki-adapter-fs-rss-7` 留有旧短命 OCI 测试的断开 `sysruncfs` 挂载，但该容器不在 checkpoint 中。旧恢复代码在发现此未知挂载前已经卸载了部分已知挂载；启动失败后的重试因此不能在完整原始挂载状态上恢复。确认该具名测试没有存活进程、CRI 容器或 checkpoint 记录后，仅卸载其遗留挂载，FS 恢复；故障前 36 个 FS Pod（含具名探针）的 UID、容器 ID、Ready 和重启数逐项一致。探针删除后，原有 35 个 FS Pod 全部 Ready，broker FD Store 回到 80。

修复将 `detachCrashedHostMounts` 改为先检查 checkpoint 对应挂载和根目录全部条目，再移除未知空目录并卸载已知挂载。遇到未知挂载或非空目录时，在改动已知挂载前拒绝启动；新增回归测试证明拒绝路径保留已知目录和未知数据。新增只读脚本 `skills/sysrunc-runtime-validation/scripts/check-recovery-preflight.py`，对账 checkpoint、宿主挂载和目录内容；受控重启或 SIGKILL 前必须确认 `problems=[]`。本地 `fs/` 全量测试、相关 race 测试及脚本四个合成用例通过。218 私有 mount/PID namespace 的 broker crash 集成对上游 runc、crun 均通过，恢复候选/尝试/成功/失败为 1/1/1/0；隔离结果不算共享宿主验收。

修复镜像 `ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:it-218-crash-preflight-20261218` 已推送，digest 为 `sha256:425d221da927c97c6234057725541db004123ef6713a1581b376134e0710eb51`。两次较早 Helm 升级被 `w7panel-offline.default.svc` 以 `AppGroup unavailable or deleting` 拒绝，失败 revisions 120、121 随后回滚到 revision 122（实际旧镜像）。本次恢复工作时，`w7panel-sysrunc` AppGroup 为 `ready=true`、`deployStatus=deployed`，offline webhook 已重建；候选镜像的 Helm 服务端 dry-run 通过，随后测试 release 成功升级到 revision 123。installer 与 admission 的 `imageID` 均匹配该 digest，installer 日志以 `Done.` 结束；宿主 FS SHA-256 为 `c15aa8f6a4169483219e3d36031821676b7c6f31db62654649d175d0a202cace`。安装器按既有规则重建三个 `runtimeClassName: sysrunc` Deployment Pod，均恢复为 1/1 Available。

升级前后只读预检均为 `checkpoint_containers=80`、`known_mount_paths=80`、`problems=[]`。升级后，35 个原有 FS Pod 的名称、UID、容器 ID、Ready 和重启数逐项相同，Ubuntu/Rocky `hostUsers:false` systemd 均为 `running`，有效 `/proc/cpuinfo` 挂载为 `fuse sysruncfs`，虚拟读取正常。再次预检后，对共享 `sysrunc-fs.service` 主进程执行一次受控 SIGKILL；systemd 自动重启一次，新主进程 PID 213243。恢复日志报告 `scan_candidates=80`、`attempts=190`、`successes=141`、`unsupported=48`、`failures=0`。恢复后 35 个原有 FS Pod 的 UID、容器 ID、Ready 和重启数仍逐项相同；Ubuntu/Rocky systemd 与虚拟 `/proc` 读取正常，现存 crun nginx Pod HTTP 返回 200。

崩溃后新建默认 handler、`hostUsers:false`、FS/seccomp 注解的 nginx 探针，Pod UID `ab4baccc-7d5c-421e-98a4-8f6db606c8c6`。实际注入 `Localhost/sysrunc-fs.json`，PID 1 与 exec 均为 `Seccomp: 2`，有效 `/proc/cpuinfo` 为 `fuse sysruncfs`，虚拟 hostname 可读，HTTP 返回 200；超过 30 秒后 UID、容器 ID 不变且零重启。删除探针后 broker FD Store 回到 80，预检仍为 80/80、`problems=[]`；35 个原有 FS Pod 的完整身份与升级前一致，四个 Sysrunc 服务 active，三个 Deployment 为 1/1 Available，`server1` Ready。`unsupported=48` 表示恢复扫描跳过不支持的 namespace，不能把 190 次尝试解释为 190 次成功；本轮以存活 Pod 的实际读取和身份复核作为最终验收证据。

### 218 独立 K3s 内层 Chart 的 FS 验收（2026-12-18）

外层 `default/sysrunc-standalone-k3s-disk-218` Deployment 保持 `hostUsers:false`、2/2 Ready 和专用 20Gi `disk-default` PVC；内层子 Pod 均省略 `hostUsers`。内层安装 `w7panel-sysrunc` Chart 后，普通 `sysrunc` 子 Pod 可运行，但首个 FS 探针停在 `ContainerCreating`。诊断发现 installer 启动的 FS daemon 未进入 K3s 的 cgroup namespace；加入 `nsenter -C` 后，原来的 namespace 权限错误消失。继续记录 OCI wrapper 原始 stderr，定位到 FS 挂载重复写入已由 runc 设置的 `net.ipv4.ip_unprivileged_port_start`，在外层用户命名空间内被拒绝；改为先读值，匹配时跳过第二次写入，值不匹配仍尝试写入。嵌套 Chart installer 改用 `SYS_ADMIN`、`SYS_PTRACE`，以便在此外层用户命名空间中启动。

修复镜像 `ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:it-218-inner-fs-sysctl-20261218` 已推送，远端 digest 为 `sha256:28af68f0637d3e68ebdb8e5bfdb57baa295a7f962a21bca24edcdedb09131cff`。内层 Helm revision 3 的 installer `imageID` 与镜像 ID 一致，已移除临时目标 PID 环境变量；内层节点 Ready。新的 `sysrunc-inner-fs-http-218` 子 Pod 通过真实 `sysrunc` CRI handler、Sysrunc snapshotter 和 `/bin/runc` 1.4.2 上游运行时启动，`hostUsers` 缺失，admission 注入 `Localhost/sysrunc-fs.json`。PID 1 和 exec 为 `Seccomp: 2`，`/proc/cpuinfo`、`/proc/meminfo`、`/proc/sys` 为真实 `sysruncfs` 挂载；1 CPU、512 MiB 限额读为 1 个 processor、`MemTotal: 524288 kB`。另一只内层 Pod 经 Service 请求返回 `sysrunc-inner-fs-ok`，超过 3 分钟保持相同 UID、1/1 Ready、零重启。测试步骤和保留的具名 HTTP fixture 见[独立 K3s 验收说明](skills/sysrunc-runtime-validation/references/standalone-k3s.md)。

随后补做内层 rootfs 验收：使用专用 `local-path` PVC `sysrunc-inner-rootfs-218` 和 [`standalone-inner-rootfs-218.yaml`](skills/sysrunc-runtime-validation/fixtures/standalone-inner-rootfs-218.yaml)，内层 Pod 省略 `hostUsers`，注入 `sysrunc-rootfs` sidecar，并启用 FS/seccomp。首个 Pod UID `2eaa6fad-e4c7-46c1-a0b0-5ce65b0b3fda` 为 2/2 Ready、零重启，在应用镜像 rootfs 的 `/root/marker` 写入 `inner-rootfs-218-20261218-a3f7`。仅删除此 Pod、保留 PVC 后，新 Pod UID `f31f0358-f7d3-41c3-a1f2-aad21dd3655a` 为 2/2 Ready、零重启，读回相同标记；PVC 仍 Bound。新 Pod 的应用 seccomp profile 为 `Localhost/sysrunc-fs.json`，`Seccomp: 2`，`/proc/cpuinfo` 为真实 `fuse sysruncfs` 挂载。原内层 HTTP FS Pod 同期保持 Ready、零重启。此结果证明内层 Chart 的 rootfs 可写层跨应用 Pod 重建持久化；外层 K3s Pod/PVC 未重建。具名内层 Deployment 和 PVC 留存复查。


### 重构 worktree 的隔离验收（2026-12-21）

工单 `1162789787001016491` 的独立分支 `refactor/sysrunc-1162789787001016491` 已拆分生命周期 RPC、FD broker 和 seccomp 处理边界，并将 FS 私有实现迁入 `fs/internal/`、版本化协议迁入 `ipc/api/fs/v1`。Mount helper 对同源重复请求核对挂载身份，对异源占用报错，失败时仅回滚本次新增的挂载；保留 OCI 运行时预置的 `/proc/sys` procfs 挂载的明确覆盖路径。Mount 前还核对宿主进程的 PID start time。生命周期请求等待同容器操作锁时可响应取消；seccomp 通知槽位满时最多等待一秒，超时向 tracee 返回 `EAGAIN` 并累计拒绝指标。Unix RPC listener 通过 `SO_PEERCRED` 限制宿主 root 对端。

本地执行 `make test`、`make build`、`make chart` 及相关 `-race` 测试通过。218 上经 `default/w7panel-sysrunc-installer-hndqq` 进入宿主，在私有 mount/PID namespace 使用本分支构建的二进制：上游 `/usr/bin/sysrunc` 和 `/usr/local/bin/crun-1.30.1` 的 `TestOCIRealFuseIntegration` 完整 OCI 子用例均通过；两者的 `TestOCIRealFuseBrokerCrash` 均通过，原 OCI PID 保持、恢复成功 1、失败 0。新增的 `create` 阶段真实 RPC 重试在两种运行时均通过：重复 Mount 和只读阶段后仍为 14 个 FUSE 挂载。另在 218 宿主子 mount namespace 验证首次挂载、同源重试、异源占用拒绝和回滚。测试仅使用具名 `/tmp/sysrunc-refactor-218-run`，结束后已清理；共享宿主 FS/broker 均 active，broker FD Store 前后为 77，未安装本分支二进制。

随后将 RPC 取消对 helper 的处理改为先发 `SIGTERM`，由 helper 检查取消并回滚本次挂载；15 秒内仍未退出才由父进程强制终止。在 218 宿主的隔离 mount namespace 中又运行了真实 re-exec helper 故障注入：首个特殊目录挂载成功后故意给出无效的第二项，helper 返回错误且首个挂载被撤销。该测试覆盖普通错误回滚；不把它当作内核不可中断调用期间的强制终止保证。修改后的最终二进制再次通过 runc/crun 完整 OCI 子用例及各自的 broker 崩溃恢复测试；原有 34 个 FS 注解 Pod 全部 Ready，重启数合计 16，broker FD Store 为 77。

最终本地安装镜像 `ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:it-218-refactor-20261221-4d6d35d` 已构建，镜像 ID 为 `sha256:2292980cf633736db90723494c0119d273cb638c10feead520a060b18263226e`。该镜像尚未推送 CCR，也未用于 218 Helm release；因此上述隔离结果不代替新版本 K3s、Docker、systemd 和 L2 rootfs 集群验收。

后续发现客户端仍对每个生命周期阶段新建 gRPC 连接，已在 `9a9a14e` 改为进程内复用一条可自动重连的连接。`ipc` 和 FS 的相关测试、`make test`、`make build`、`make chart` 及 IPC race 测试通过。本地镜像已重建为 `ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:it-218-refactor-20261221-9a9a14e`，镜像 ID 为 `sha256:2a1be47ad1229a72a14593b50687ec2e64be7cb00e771867c61759667e9bfc49`。此镜像尚未推送，也尚未安装到 218；前述真实 FUSE 结果对应连接复用改动之前的二进制。

连接复用改动后，重新编译测试二进制及 FS、OCI adapter、prep、hook，经 `default/w7panel-sysrunc-installer-hndqq` 进入 218 宿主，在私有 mount/PID namespace 对上游 runc 和 crun 各跑一次真实 FUSE `standard/create` 子用例，均通过。具名 `/tmp/sysrunc-refactor-218-client-9a9a14e` 已清理；共享 FS/broker 均 active，原有 34 个 FS 注解 Pod 全部 Ready、重启数合计 16，broker FD Store 为 77。此项验证最新连接复用代码的真实创建路径，完整 OCI 矩阵仍以本节前述版本的测试为准。

### 重构镜像在 218 的发布与缺陷修复（2026-12-21）

首先将 `it-218-refactor-20261221-9a9a14e` 推送 CCR，远端 digest 为 `sha256:5aeff144947ba1cbb9d7c4ec83f80a515592050ad85df9b94cb2f3cce343c8bb`。升级前，34 个原 FS Pod 全部 Ready，broker FD Store 为 77，恢复预检为 `77/77`、`problems=[]`。外层 Helm revision 124 的 installer/admission `imageID` 与远端 digest 一致，installer Ready 且日志以 `Done.` 结束，FS、broker、OCI wrapper 哈希匹配镜像。34 个原 Pod 的名称、UID、Ready、重启数逐项不变。

新建 runc FS/seccomp Pod 通过；新建 crun Pod 最初在 sandbox 阶段失败。检查发现专用 `sysrunc-crun` handler 指向 12 月 14 日遗留的 `/usr/bin/sysrunc-oci-runtime-crun` 副本，它不由 Chart 安装器管理，哈希与新 RPC wrapper 不同。只将此测试 handler 的 wrapper 原子更新为本次安装的二进制，保留相邻的 `.runtime` 文件继续选择 `/usr/local/bin/crun-1.30.1`，原 Pod 随后重试成功。runc、crun Pod 均有 14 个真实 `sysruncfs` 挂载、`Seccomp: 2`、虚拟文件读取和 HTTP 200。

外层升级重建独立 K3s Pod 后，内层旧 rootfs 应用卡在 `1/2 CrashLoopBackOff`，错误为 `sysrunc sidecar oci spec ambiguous`。内层 containerd 同时保留同一 Pod UID 下已退出的旧 sidecar 记录和运行中的新 sidecar；snapshotter 原实现把两条记录都计入候选。提交 `519e003` 改为仅采用 task 状态为 `running` 的 sidecar OCI spec；无运行中 task 时等待原有短暂重试，两个运行中 task 仍拒绝。新增旧/新记录并存测试，`make test`、snapshotter race 测试、`make build`、`make chart` 通过。

修复镜像 `ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:it-218-refactor-20261221-519e003` 已推送，远端 digest 为 `sha256:1ed20a16392901c68e8ec50ab10d8730737ddc8674f7d59857b08395cd15931e`。内层 Chart installer 拉取该 digest，实际 snapshotter SHA-256 为 `2db51b62062277694069dd7f0eb3d332eecacd377531a199afdff97ff51fab48`，与本地构建一致。内层升级期间 K3s API 暂停使本地 Helm 端口转发断开，revision 4 留下 `pending-upgrade` 历史记录；对相同 revision 内容执行 rollback 后 revision 5 为 `deployed`，values 指向修复镜像。原 rootfs Pod 恢复 2/2 Ready，读回 `inner-rootfs-218-20261218-a3f7`；仅删除该应用 Pod、保留 PVC 后，新 UID `86f70c2e-f939-473e-a93a-d74881376742` 为 2/2 Ready、零重启，读回相同标记，seccomp 和真实 FUSE 生效。随后外层再次重建独立 K3s Pod，内层应用最终仍 2/2 Ready、标记可读。新建内层 FS HTTP Pod 的 `hostUsers` 缺失、seccomp 生效、真实 FUSE 可读，Pod 内和另一 Pod 经 Service 均返回 `sysrunc-inner-fs-ok`；无 PVC 的新探针和 Service 已删除。

外层 Helm revision 125 已安装修复镜像，installer/admission `imageID` 均为该远端 digest，installer Ready 且日志以 `Done.` 结束；宿主 FS、broker、wrapper、snapshotter 哈希与本地构建一致，四项服务 active。新建 runc、crun FS/seccomp Pod 均通过 14 个真实挂载、虚拟读取及 HTTP 200；新建 Rocky、Ubuntu systemd Pod 均为 `running`，journald/SSH 活跃。已有 Rocky Docker 工作负载成功运行子容器，bridge DNS、外部 HTTP 200、发布端口 HTTP 200、子容器 procfs 和继承的 `sysruncfs` 均通过。无 PVC 探针和 Docker 子容器已清理。

外层专用 Ubuntu rootfs PVC `sysrunc-refactor-ubuntu-rootfs-pvc-218` 保留，Pod 重建后新 UID `fae872f2-512d-4cf7-9cc0-aab3512c1648` 为 2/2 Ready、零重启，从镜像 rootfs 的 `/root/sysrunc-refactor-marker` 读回 `refactor-218-20261221-9a9a14e`；PVC 仍 Bound。受控共享 FS 重启前预检为 `82/82`、`problems=[]`，broker FD Store 为 83；重启后的恢复扫描 `scan_candidates=82`、`attempts=193`、`successes=143`、`unsupported=47`、`failures=0`。具名无 PVC 探针恢复虚拟读取与 HTTP 200，36 个 FS Pod 的 UID、Ready、重启数未变。再单独重启 broker，FD Store 为 82，原探针与新建 FS/seccomp Pod 均通过，36 个 Pod 身份仍未变。删除两只恢复探针后，最终预检为 `80/80`、`problems=[]`，broker FD Store 为 80；34 个原 FS Pod 逐项保持原 UID、Ready、重启数，另有保留的 rootfs 探针 Ready。内层旧 `pending-upgrade` 历史 revision 不影响当前 deployed revision 5，但后续内层升级仍应避免通过会随 K3s 重启中断的端口转发等待安装完成。

### 生命周期 RPC 定型与 218 复测（2026-12-22）

实验分支提交 `8b0dfd0` 将客户端与 server 回调统一改为五种阶段专用 protobuf 请求，通用容器数据放入 `fs/internal/lifecycle`。前一轮间歇失败的 mount namespace 测试已由 `bce320a` 固定到同一 OS 线程。本地 `make test`、`make build`、`make chart`、IPC 与 FS 相关 race 测试通过。218 宿主私有 mount/PID namespace 中，上游 runc 与 crun 各完成 26 个真实 FUSE OCI 子用例及 broker 崩溃恢复，失败数均为零；测试未重启共享 FS。

候选镜像 `ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:it-218-refactor-rpc-20261222-8b0dfd0` 已推送，远端 digest 为 `sha256:727ca93352427910529f1fee393e7cf6c83f5f9b003522372115fc3f06d6c5a2`。外层 Helm revision 126 与内层独立 K3s Helm revision 6 均为 `deployed`；installer、admission 的 `imageID` 匹配 digest，实际 FS、wrapper、prep 哈希匹配镜像。外层 installer 日志出现 `Done.`，四项宿主服务 active。内层 K3s 在升级时重启，安装器当前日志为空；其 status 检查成功、release 文件哈希匹配，内层 FS、broker 和 snapshotter 进程运行，以下真实工作负载检查通过。不能把丢失的内层 `Done.` 日志记作已观察到。

外层新建 runc/crun FS Pod 均通过当前 CRI handler、上游路径、真实 FUSE、seccomp、虚拟读取、HTTP 200 和至少 30 秒稳定性检查；两只无 PVC 探针已删除。Rocky Docker Pod 中新建的 nginx 子容器通过 bridge DNS、外部 HTTPS、发布端口 HTTP 200、继承的 14 个 `sysruncfs` 挂载及虚拟读取；子容器已删除。Ubuntu systemd 仍为 `running`，journald active。外层专用 rootfs Pod 在升级后以新 UID `ed1c987d-507c-43c4-aa53-79577e920923` 恢复 2/2 Ready、零重启，原 rootfs 标记可读，PVC 保留且 Bound。

内层原 rootfs Pod 升级后 2/2 Ready，旧 `/root/marker` 为 `inner-rootfs-218-20261218-a3f7`，应用 `Seccomp: 2` 且 `/proc/cpuinfo` 为真实 `fuse sysruncfs`。仅删除该应用 Pod、保留 PVC 后，新 Pod UID `0c2eb04b-095e-4af7-b192-3d71202ccd87`，2/2 Ready、零重启，读回同一标记；PVC UID `f16d6580-15f3-4a35-a2a7-877bcbdddba7` 未变。内层 HTTP FS Pod 的 seccomp 与真实挂载正常，`127.0.0.1:8080` 返回 `sysrunc-inner-fs-ok`。K3s 重启期间该旧 Pod 的累计重启数增加，因此本次只以重启后的稳定观察判断新版本状态。

同一 218 节点、BusyBox rootfs 和上游运行时对旧版与候选版各预热 5 轮、计时 100 轮、RSS 100 轮；原始数据为[旧版 CSV](skills/sysrunc-runtime-validation/data/refactor-rpc-baseline-218-20261222.csv)和[候选版 CSV](skills/sysrunc-runtime-validation/data/refactor-rpc-candidate-218-20261222.csv)。按[门槛](skills/sysrunc-runtime-validation/references/refactor-performance.md)比较，crun/runc 的墙钟 P99 分别为 251.95→220.95/404.83→404.64 ms，CPU 中位数为 106.44→91.93/187.59→173.22 ms，RSS P95 为 12768→11500/12772→13032 KiB，六项全部通过。正常负载的 seccomp 槽位等待最大约 84 µs，拒绝计数为零。结束后共享宿主恢复预检为 `80/80`、`problems=[]`，broker FD Store 80，四项服务 active；专用性能 rootfs 的 containerd overlay 已卸载，本轮三个具名 `/tmp/sysrunc-refactor-*` 目录已删除，临时性能 unit 为 inactive。


### 协议版本补齐与逐项审计（2026-12-22）

TAPD `1162789787001016491` 原方案的五阶段 RPC 还要求显式版本字段。提交 `d81864f` 为所有阶段加入 `protocol_version=1`，服务端拒绝版本 0 和未知版本；没有保留旧协议适配，符合本功能无需兼容升级的要求。取消请求测试同时检查 `context.Canceled`，避免被缺少版本字段的错误提前拦截而假阳性。

镜像 `ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:it-218-refactor-protocol-20261222-d81864f` 的远端 digest 为 `sha256:96c3d8243a2f0f9fafda3b59bd1850b6d4e23b2ae9565b46725e2e64add7daa9`。外层 Helm revision 127、内层 revision 7 deployed。外层 installer Ready、日志出现 `Done.`，imageID 匹配；内层升级引起 K3s 重启，当前 installer 日志为空，以 release、安装状态、文件哈希和真实新 Pod 验证，未将缺失日志记为通过。宿主和内层 FS SHA-256 为 `e8ce92acdf019d9e52f577bc8f38bc77aac821fae30d63b8f83754a12e269bec`，wrapper 为 `eaf98597c84e5364f9439f93314c8b8691a5ec858eebf2ad9a02c5bbc1ff75b1`。

新建 runc/crun Pod 的真实 CRI handler、snapshotter、上游路径和 wrapper 哈希均通过 runner 检查；seccomp、真实 FUSE、虚拟文件与 HTTP 200 通过，30 秒后 UID/重启数/启动时间不变。内层新 FS Pod UID `6d205823-561a-41f3-ad9b-57d25e39f949`，handler 为 `sysrunc`、snapshotter 为 `sysrunc`，实际 wrapper 来自 revision 7 的 release 目录，上游 `/bin/runc`。其真实 FUSE、Seccomp 2、1 CPU/512Mi 虚拟资源和 HTTP 响应通过，后续复核仍 Ready、零重启。

外层 rootfs Pod UID `f0c67cff-feba-49f4-a5ef-a8a57b383b08`，2/2 Ready、零重启，保留 PVC 后读回原标记 `179e164d-371b-4a89-925c-d199851afa0f`。内层只删除 rootfs 应用 Pod，保留 UID 为 `f16d6580-15f3-4a35-a2a7-877bcbdddba7` 的 PVC；新 Pod UID `9ee7abbd-ffb8-4be7-9849-540ff2bb59d9`，2/2 Ready、零重启，重建后和稳定观察后均正常，读回 `/root/marker=inner-rootfs-218-20261218-a3f7`，真实 FUSE、Seccomp 2 生效。

本轮在同一 218 节点用 BusyBox 1.36、runc/crun 各预热 5 轮、计时 100 轮、RSS 100 轮，新增[原始 CSV](skills/sysrunc-runtime-validation/data/refactor-protocol-candidate-218-20261222.csv)。以上一节升级前采集的 `8b0dfd0` 候选 CSV 为本次基线，crun/runc 墙钟 P99 为 220.95→221.91/404.64→388.52 ms，CPU 中位数为 91.93→94.80/173.22→176.99 ms，RSS P95 为 11500→11628/13032→12328 KiB，六项门槛通过。两个外层探针和内层 Pod/Service 已删除；性能 rootfs 已卸载，恢复预检回到 80/80、problems=[]，broker FD Store 80，四项服务 active。

原 35 个 FS Pod 中，专用 rootfs Pod 按 installer 规则重建；另四个 sysctl 长期探针重启数各增加 1，但 UID 不变，前一实例恰好运行 86400 秒后以 exitCode 0、Completed 退出，与它们的 `sleep 86400` 命令一致。其余原 FS Pod 的 UID、Ready、重启数不变。不能把四个计划退出写成零重启，也不能归因为此次 RPC 变更。完整 Docker/systemd 和隔离 broker crash 矩阵仍引用上一节对应版本的结果，本节没有将旧矩阵标成新代码全量验收。

#### 方案与实际边界

按 `go list` 的实际包导入，顶层模块关系如下；箭头表示编译依赖，虚线表示跨进程协议。模块保留各自的 cmd/internal，未机械合并成单一根模块。

```mermaid
flowchart LR
  admission --> policy[libs/fsPolicy]
  admission --> containerdUtils[libs/containerdUtils]
  adapter[fs/cmd/sysrunc-oci-*] --> oci[fs/internal/oci]
  oci --> policy
  oci --> rpc[ipc/sysruncFsGrpc + api/fs/v1]
  lifecycle[fs/internal/lifecycle] --> rpc
  lifecycle --> state[fs/internal/state]
  lifecycle --> worker[fs/internal/worker]
  lifecycle --> recovery[fs/internal/recovery]
  lifecycle --> domain[fs/internal/domain]
  rpc -. Unix gRPC .-> daemon[sysrunc-fs]
  runtime[上游 OCI runtime] -. SCM_RIGHTS .-> seccomp[FS seccomp]
  seccomp -. Unix packet + SCM_RIGHTS .-> broker[sysrunc-fd-broker]
  broker -. FD Store .-> systemd
```

- **目录与构建**：FS 实现移入 `fs/internal`，可执行入口保留 `fs/cmd`；admission/snapshotter 各自拥有入口和 internal。`domain` 承载内部接口，IPC 模块不反向依赖 FS。`libs/fsPolicy` 由 admission 和 adapter 共用，formatter 由 FS/IPC 共用，其他 Linux 工具依赖保留原模块，避免无收益的 import path 改写。`go.work` 的本地 replace 还承担历史伪版本解析和 bazil fork 定位，不能一概删除。本轮删除了被无版本 replace 覆盖的重复 bazil 精确版本条目；删除前后 `go list -m -json bazil.org/fuse` 输出完全相同，其余解析所需条目保留。
- **RPC 与授权**：传输层使用五种专用请求、版本、类型化 special mounts；Unix socket 0600 且校验 SO_PEERCRED UID 0。调用者须为 FS 所在命名空间的可信 root；这不是面向不可信多租户的容器级授权 API。普通请求 20 秒，mount 有独立上限；按容器串行锁的等待可取消。
- **幂等和提交**：PreRegister 以 ID/netns 标识预注册；注册后的操作以 `(ID, init PID, start time)` 标识资源代次，无需再添加不参与校验的随机键。Register 顺序为状态/FUSE、worker、proc snapshot、checkpoint、退出监听，checkpoint/监听失败允许同代次重试且不重建 FUSE。Update 拒绝时间倒退；Unregister 的有界 tombstone 只接受同代次重试，新预注册清除旧 tombstone。对应证据在 lifecycle 的 retry/identity/order 测试和 state 的注册回滚测试中。tombstone 不作为跨 daemon 重启的持久请求日志，资源已不存在时按 NotFound 处理。
- **seccomp 与进程**：`listener_protocol.go` 接收 FD，`broker.go`/`fdStore.go` 保活，`notifScheduler.go` 调度，`tracer_handlers.go`/各 syscall 文件处理，`recovery.go` 恢复。独立 broker 入口、systemd unit、Makefile、镜像及安装路径已存在；没有另起通知执行进程。调度最多 128 个执行槽位，等待 1 秒后 EAGAIN。逐项审计发现 helper 执行阶段缺请求时限，另有截断 FD 消息可能泄漏的路径；后续 `b220c2d` 修复及其独立验收见下一节。
- **Rust 决策**：原方案要求评估并以收益为迁移前提，没有要求上线 Rust。保持 Go；broker 原型仍需真实故障隔离、P99、CPU/RSS/FD 和维护成本的对照证据，不能仅凭改语言预期收益进入生产路线。


### helper 执行时限与 FD 回收补齐（2026-12-22）

提交 `b220c2d` 为 nsenter 整次请求（包括 bootstrap 和 SCM_RIGHTS/JSON 响应）设置 30 秒上限。超时使用 socket shutdown 唤醒阻塞读写，错误返回前终止已知 helper，后台 reaper 回收；异步 helper 只限制启动交接，不限制其正常后台生命周期。完成请求先停止并等待定时器，随后才关闭 socket，避免定时器操作复用后的 FD。正常完整响应与超时在边界竞争时，以已完成响应为准。该限制覆盖用户态 helper 交互，不承诺能立即终止处于内核不可中断睡眠的进程。

同时修复两种 FD 泄漏：截断的 listener 消息必须先关闭内核已交付的 FD；helper 传来 FD 后若响应 JSON 缺失或损坏，必须关闭接收副本，只有成功的 openat2 响应才移交所有权。增加真实 Unix socket 超时、取消定时器、半响应 FD 回收及截断 SCM_RIGHTS 的自动化用例。`make test`、`make chart`、相关 nsenter/seccomp/IPC race 测试通过；构建完成。218 私有 mount/PID namespace 中用本轮二进制完成 runc/crun 各 26 个真实 FUSE 子用例、各一次 broker crash 恢复，全部通过；没有杀死共享 FS/broker。

修复镜像 `ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:it-218-refactor-timeout-20261222` 已推送，远端 digest 为 `sha256:aa8a7905e2044773cbe7c968c43f364b88af6b5b312fc49fa5d6143abe500272`。外层 Helm revision 128、内层 revision 8 deployed；installer 的 imageID 匹配。外层 installer Ready、日志出现 `Done.`，宿主四项服务 active。内层 installer 在 K3s 重启后 Ready、status 命令成功，当前日志为空，未将内层 `Done.` 当作已观察证据。宿主和内层实际 FS SHA-256 为 `3173c5ad440453ebf9dcc89be312af2b89cc0475469373f0e9212b26fc97db41`，wrapper 为 `2f60ff9358d3ab65d31a784de821e2b144e9e151bcd5538ca63629f7021f82fb`。

外层新建 runc/crun Pod 的 fresh runner 验收、HTTP 200 和 hostname 读取通过；UID 分别为 `c78332da-05d8-41cd-b88a-a074d870f27c`、`7f7cf50d-88fb-4b7b-864c-9fdd64a70acd`，稳定 30 秒后零重启，实际 handler、snapshotter、上游路径及哈希符合预期。两只探针已删除。Ubuntu 和 Rocky 现有 Docker Pod 中分别新建具名 nginx 子容器，systemd running、Docker active、bridge DNS、外部 HTTPS 200、发布端口 HTTP 200、14 个继承的 sysruncfs 挂载及虚拟读取均通过；首次发布端口探测早于 nginx 就绪，有限重试后成功。子容器已清理。

外层专用 rootfs Pod 按安装器规则重建，新 UID `99b78fa7-fb54-47e5-af77-4c6721d2bcdd` 为 2/2 Ready、零重启，保留原 PVC 后旧 `/root/sysrunc-refactor-marker` 可读。内层升级恢复后只重建 rootfs 应用 Pod，PVC UID `f16d6580-15f3-4a35-a2a7-877bcbdddba7` 保持 Bound；新 Pod UID `9f9ff576-fb27-4d16-8031-77dd8677b5ba` 为 2/2 Ready、零重启，`/root/marker=inner-rootfs-218-20261218-a3f7`，真实 FUSE、Seccomp 2 通过，30 秒后身份不变。新内层 FS HTTP Pod UID `c5f021da-e710-426e-9574-ab1577741cae` 同样稳定零重启，1 CPU/512Mi 虚拟资源、本地 HTTP 和另一 Pod 经 Service 的响应通过。最初访问错把 Service 80 写成容器端口 8080；停止该 wget 后用实际 Service 端口通过，属于测试命令错误。临时内层 Pod/Service 已删除，PVC 保留。


当前修复镜像的 runc/crun 各预热 5 轮、计时 100 轮、RSS 100 轮全部完成，[原始 CSV](skills/sysrunc-runtime-validation/data/refactor-timeout-candidate-218-20261222.csv)与上一节协议版数据比较：crun/runc 墙钟 P99 为 221.91→230.82/388.52→357.18 ms，CPU 中位数为 94.80→96.60/176.99→180.36 ms，RSS P95 为 11628→11564/12328→12840 KiB，六项性能门槛全部通过。正常负载 seccomp 槽位等待最大 96.319 µs，拒绝数 0。测试容器退出并等待 30 秒后，恢复预检为 80/80、problems=[]，broker FD Store 80、恢复失败数 0，四项宿主服务 active。

本轮 34 个原有 FS Pod 的 UID、Ready、重启数逐项不变；另一个专用 rootfs Pod 按 installer 规则重建并通过持久化复核。性能 rootfs 已卸载，两个本轮具名宿主临时目录、预检脚本和旧 crun wrapper 备份已删除；所有临时 systemd 测试 unit 已停止，端口转发已结束，Docker 子容器无残留。保留外层和内层专用 PVC 及长期 rootfs 测试 Pod。

工单实施项已逐项核对：模块/进程边界、五阶段 RPC 与显式版本、身份/重试/顺序约束、共享策略、通知调度/执行等待、FD 保活和故障回收、构建/安装、真实功能及性能门槛均有对应实现和证据。目录方案采用各模块内部 cmd/internal 的稳定边界；Rust 保留为有收益证据后才启动的评估路线。无需兼容升级的要求已按用户说明执行，未实现旧协议迁移层。上述结论限于该工单的 Go 重构和 runc/crun 验收范围，不扩展为历史 gVisor 等额外运行时的缺口已解决。

## 2026-12-22 CKM CSI 挂载传播由 Sysrunc 处理

`ckm-smkct` 外层由 `sysbox-runc` 切换到 `sysrunc` 后，内层 FS 的 seccomp `EBUSY` 消失，但 cert-manager CSI 因 `/var/lib/kubelet` 只有 slave 属性而无法创建容器。kubelet 后续叠加 shared bind mount 仍不足以解除 containerd 对底层挂载的检查。

FS 安装特殊挂载时，对 `/var/lib/kubelet` 先执行递归 `MS_SLAVE`，再执行递归 `MS_SHARED`，建立容器内的 shared-slave 挂载。先断开宿主 peer group，保证内层 CSI 挂载不会传播回宿主 PVC。其余内置特殊目录保持原有 slave 策略。CKM 系统模板继续不执行挂载命令。

验证：

- `go test ./internal/recovery ./internal/oci` 通过；具备权限的环境中 `TestKubeletSharedSlavePropagation` 实际执行通过，验证重复设置、容器内 peer 接收子挂载及宿主路径不出现标记；无权限的本地运行会跳过实际 mount 测试。
- 218 宿主 Helm revision 129 使用 `ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:it-218-csi-fs-only-20261222`，digest `sha256:ad2dd945aa18919c2962a86e69d4c77ecaebb9a6e1cddee426a6e79e81e7cabd`。该镜像基于此前部署镜像，仅替换本次源码构建的 FS；wrapper/prep 哈希不变，避免无关 OCI 二进制更新触发 Pod 重建。完整构建另推送 `it-218-csi-shared-slave-20261222`，该完整构建未用于集群验收。
- 实际 `/usr/bin/sysrunc-fs` SHA-256 为 `6525c212a4eb4637fff1a64467fad4e1eba7c33fab9deeb8325421b732db3f57`，installer 输出 `Done.` 且完成标记存在。更新前恢复预检 80 个 checkpoint/挂载、`problems=[]`；更新后四项服务 active，broker FD Store 为 80，原有 35 个 FS Pod 的 UID、Ready 和重启数不变。
- 保留 `disk-4dr6m` 重建专用 CKM，生成 Pod `k3k-ckm-smkct-server-7b78989668-6jhch` 的 `/var/lib/kubelet` 直接具有 `shared`、`master` 属性，无叠加挂载；启动命令无 `mount` 补丁。内层 `cert-manager-csi-driver-kf25w` 恢复 `3/3 Running`。外层重建引起内层工作负载重启，不能记为全程零重启。
- 外层重建后内层 agent 自动丢弃旧 PID namespace checkpoint 并恢复，最终 20 个运行中 Pod 全部 Ready；排除 Completed Job，41 秒窗口内 UID、containerID 和重启数无变化。FS 测试当前 sandbox handler 为 `sysrunc`，PID 1/exec 均 `Seccomp: 2`，CPU=1、MemTotal=524288 kB；`/proc/cpuinfo` 的实际设备号 `0:24774` 与 sysruncfs 挂载匹配，双向跨 Pod Service HTTP 成功。
- rootfs 应用 Pod 从 `hzvxc` 重建为 `4nzpk` 后，以及随后外层 CKM 重建后，`/root/marker` 均为 `smkct-sysrunc-rootfs-20261222`。普通 PVC `/data/marker` 与重建前保存文件逐字节相同。外层 PVC UID `50d57fb5-2afc-4b60-81fa-116bb186cb8e`、普通 PVC UID `93821a3a-d1b8-458a-a7f0-3659b444a79e`、rootfs PVC UID `6c796c02-2b21-4c16-8cb6-d7b1605f01f4` 均保留。

## 2026-12-23：无 rootfs 持久化时使用内核 overlayfs（源码验收）

- 根据用户要求，`sysrunc` snapshotter 在未匹配 `sysrunc.io/rootfs-rw-layer` 时返回内核 `overlay` 挂载；无父层和单层只读视图沿用 bind。镜像解包、普通应用和 rootfs sidecar 不再使用 FUSE。是否设置 `sysrunc.io/fs` 不参与此选择。
- 匹配持久化配置的应用继续使用 PVC `upper/work` 和 FUSE；嵌套 user namespace 中仅此路径保留物化加 bind。配置错误或 sidecar 信息缺失时返回错误，不回退到节点本地可写层。
- 普通容器的映射参数改为 containerd 原生 `uidmap/gidmap`，新建可写层根目录按映射设置属主；嵌套环境使用 `userxattr`。插件名称和元数据目录仍为 `sysrunc`，没有切换 CRI handler 到另一个插件。
- `snapshotter/` 中 `go test ./...` 通过，候选 snapshotter 静态二进制构建成功。新增分流、错误传播、映射解析和 opt-in 实际挂载测试；普通沙箱未执行特权项。
- 218 宿主经 offline-agent 进入宿主并创建私有 mount namespace，预编译测试的 `TestKernelOverlayIntegration` 普通及 UID/GID 映射两项通过。核对实际文件系统类型为内核 overlay，验证读写、重新挂载、whiteout 和映射后的文件/根目录属主。`TestPersistentOverlayIntegration` 通过：移除并重建快照后，同一模拟 PVC 目录中的标记和 whiteout 保留。此项使用专用临时目录模拟 PVC 路径，没有创建/删除 Kubernetes PVC。
- 同一宿主私有 mount namespace 以 `-test.root` 运行 containerd `TestOverlayFS` 标准快照套件通过，包含 128 层挂载、分层文件更新、重命名、删除、目录权限和元数据操作。
- 对具名 `ckm-smkct` 的 `k3s-server`，通过宿主进入其 user/mount/PID namespace 后再创建私有 mount namespace，在 `/var/lib/rancher/k3s` 下专用临时目录测试。普通内层 overlay 读写/whiteout/重挂载，以及 PVC rootfs 物化路径的快照重建持久化均通过。内层额外 userns 映射用例显式跳过，不能据此宣称双重 UID 映射通过。直接容器 exec 缺少 unshare 工具且隔离权限不足；第一次宿主进入时缺少 PID namespace 导致 `/proc/self` 无效，修正命令后通过。
- 原始日志：`/tmp/sysrunc-overlay-host-1223.log`、`/tmp/sysrunc-overlay-suite-1223.log`、`/tmp/sysrunc-overlay-inner-1223.log`。以上是源码和隔离挂载验收，尚未发布候选镜像、替换 218 snapshotter 或完成新版本 Kubernetes systemd/Docker 工作负载验收；已有 Pod/PVC 均保留。
- 补测 CRI 镜像 `VOLUME` 初始化使用的临时挂载协议：对原生挂载参数追加 `ro`，调用当前 containerd 依赖的 `RemoveIDMapOption`，实际挂载并核对镜像文件 UID/GID 均为未偏移的 0。218 私有 mount namespace 测试通过，日志为 `/tmp/sysrunc-overlay-cri-mount-1223.log`。这验证所返回参数经过该 helper 后可用，不等同于完整 Kubernetes 镜像 VOLUME 创建流程；部署验收仍需覆盖该工作负载。

### 218 已发布镜像验收（2026-12-23）

本节补齐上述源码验收之后的实际部署结果。镜像为 `ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:it-218-overlay-default-20261223`，远端 digest 为 `sha256:ba677aab34ec1ca95f78bac6132f23de47a25d77f8e135dfb0a5bad0145ed589`。外层 Helm revision 130 为 deployed；installer imageID 匹配、完成标记存在，安装日志出现 `Done.`。宿主与独立内层 K3s 安装的 snapshotter SHA-256 均为 `1df43b646423d35ae1f635b167023e215e243472fa9a661df46ca60a67c487c4`。候选镜像保留此前已部署的 FS/adapter 二进制，更新 snapshotter 和安装脚本；snapshotter 单独升级不再触发删除既有 sysrunc Pod，35 个安装脚本 Bats 用例通过。

| 位置与组合 | 根目录文件系统 | 对应应用的 fuse-overlayfs | 结果 |
| --- | --- | --- | --- |
| 外层无 rootfs 注解、rootfs=false、仅 FS；各覆盖默认 hostUsers 与 hostUsers:false | overlay | 无 | 6 组通过 |
| 外层 PVC rootfs；两种 hostUsers | fuse.fuse-overlayfs | 有 | 2 组通过，保留 PVC 重建后标记可读 |
| 外层 Ubuntu 22.04 / Rocky 10，hostUsers:false、FS，无 rootfs | overlay | 无 | 2 组 systemd 通过 |
| 内层无 rootfs 注解、rootfs=false、仅 FS；省略 hostUsers | overlay | 无 | 3 组通过 |
| 内层 PVC rootfs；省略 hostUsers | ext4，物化加 bind | 无 | 重建后标记可读 |

- 外层基础 8 组和内层 4 组均使用带 `VOLUME /image-volume` 的探针镜像，镜像 seed、根目录读写和 Kubernetes DNS 正常。FS 组合有 14 个 sysruncfs 挂载，核对 `/proc/cpuinfo` 的实际设备号与挂载记录匹配。无 rootfs 不使用 `fuse-overlayfs`，不表示启用 FS 时禁止虚拟 `/proc` 使用 sysruncfs。
- 外层 systemd 两组为 running、失败单元为零、SSH/journald 活跃，真实 TTY resize 从 `24 80` 变为 `40 100`。初始清单使用 `sh` 未匹配 systemd 准备条件；改为 skill 的 `/bin/sh` 启动格式后通过，没有据此修改 adapter。
- 内层为独立 `default/sysrunc-overlay-k3s-1223` Deployment，使用专用 20Gi PVC。初始 K3s native snapshotter 的镜像处理持续超时，测试环境改为 K3s 默认 `overlayfs` 后恢复。安装 Sysrunc 后，应用实际 handler 为 `sysrunc`、snapshotter 为 `sysrunc`，adapter 指向 K3s 的 `/bin/runc`（1.4.2）；内层 installer imageID 匹配，status 检查成功，当前日志为空，不声称观察到内层 `Done.`。
- 内层 4 组本地及跨 Pod HTTP 通过。无 rootfs 组写入 `/root/nonpersistent-marker` 后重建，新 Pod 中文件不存在；rootfs 组 `/root/persistent-marker=inner-rootfs-1223` 在重建后仍存在，PVC UID `8b319a68-0683-41f8-b17b-10667f707981` 不变。外层 K3s 自身重建后 `/root/accept-marker=overlay-k3s-1223` 也保留。
- Docker 29.1.3 位于新 Ubuntu 无 rootfs Pod 内。使用 VFS、独立 data-root `/var/lib/docker-vfs` 并关闭 containerd image store 后，镜像拉取、子容器退出码、bridge DNS、外部 HTTPS 200、发布端口 `127.0.0.1:18083` HTTP 200、子容器 `/proc` 读取及 14 个继承的 sysruncfs 挂载通过。保留子容器 `overlay-accept-nginx` 供人工检查。
- **Docker 限制**：默认 containerd image store 的 overlayfs 在该无独立数据盘的 overlay 根目录上解包失败，嵌套 overlay 挂载返回 `invalid argument`。未将 VFS 通过记作默认 overlay 驱动通过，也未为绕过错误恢复 rootfs FUSE。初始发布端口检查因 Ubuntu 缺少 curl 报 127，改用容器已有 Python HTTP 客户端后通过。
- 最终外层 10 组、内层 4 组在 37.3 秒窗口内 Ready，UID、containerID、重启数均不变；当前应用零重启。升级前原有 40 个 FS/人工检查 Pod 的 UID、Ready、重启数和 containerID 与最终状态一致。宿主四项服务 active、节点 Ready，broker FD Store 为 92（本轮保留了新增 FS 工作负载，不要求回到 84 的升级前基线）。
- 所有本轮 Deployment、Pod、PVC 和 Docker 检查环境保留。原始挂载、运行时身份、Pod 身份、稳定窗口、Docker 输出及持久化结果保存于 [overlay-default-218-20261223.json](skills/sysrunc-runtime-validation/data/overlay-default-218-20261223.json)。此次未变更 RuntimeClass 多上游配置，也未提交或推送源码。

## 2026-12-23：由 OCI adapter 统一配置 FS seccomp

### 实现

- 删除 Admission 的 `sysrunc.io/seccomp-profile` 开关、Localhost profile 注入和单独的 `additionalSeccompRuntimeClasses` 配置。新 Pod 仅需 `sysrunc.io/fs=true`；RuntimeClass 仍须使用已验证的 adapter handler。
- 删除 FS 启动时生成 kubelet profile 的逻辑和 `--seccomp-profile-root` 参数。未删除测试节点上已有 profile 文件；新 Pod 的实际 OCI 配置和通知验收不依赖这些文件。
- Admission 保留用户的 Pod/应用/init seccompProfile。FS 与 privileged 或有效 `Unconfined` 配置冲突时明确拒绝；未启用 FS 时保留原行为。
- 修复合并规则时无条件替换 `mount`、`umount2`、`sysinfo` 限制的问题：与读取类 syscall 一样，只把原策略无条件允许的调用转为通知，保留拒绝规则、参数限制和默认动作。已有其他 listener 时仍报冲突。
- adapter 仍是按需调用的 OCI 启动程序，本次没有新增常驻服务或每 Pod 的常驻 adapter 进程。

### 构建与功能验收

- `admission`、`fs`、`libs/fsPolicy` 的单测通过；策略回归覆盖七类 syscall 的拒绝规则和参数限制，以及默认拒绝策略。`make chart`、`make build` 通过。普通单测中的特权 opt-in 项不算实际挂载证据；下面另列真实运行时结果。
- 候选镜像 `ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:it-218-adapter-seccomp-20261223` 已推送，digest 为 `sha256:e77735cc64598501bd20991bead650a3d6710fd31840f73b3cb1382d9ff9812c`。仅升级独立 `default/sysrunc-overlay-k3s-1223` 内的 Sysrunc release，revision 2；共享宿主仍为上一节的 overlay 候选镜像，没有替换共享运行时。
- 内层 installer/admission imageID 与候选 digest 一致，installer status 成功。安装的 wrapper、prep、hook、FS、admission 与镜像载荷哈希匹配；通过宿主读取实际 FS 进程的 `/proc/.../exe`，四个进程的哈希均匹配候选 FS。内层 adapter 选定 `/bin/runc`（1.4.2）。
- 218 宿主私有 mount/PID namespace 使用候选 FS/adapter，分别以 runc 1.3.7、crun 1.30.1 执行 52 个真实 FUSE 用例通过，覆盖 standard/nested-system、create/run/exec、前台退出/信号/TTY/FD、rootfs-only 和 FS+rootfs。未运行本轮 containerd-shim/CRI 子测试，Kubernetes 结果单列如下。

| 内层新 Pod 配置 | PID 1 / exec 的真实 syscall 结果 | OCI 配置 |
| --- | --- | --- |
| FS，未设置 seccompProfile | `Seccomp: 2`，`sysinfo.totalram=268435456` | adapter 添加通知和 listener |
| FS，Pod 级 RuntimeDefault | PID 1、exec、init 容器均返回 256 MiB | 原默认动作、拒绝及参数限制保留 |
| FS，自定义 Localhost 拒绝 sysinfo | PID 1 和 exec 均返回 `EACCES` | 用户 `errnoRet=13` 规则保留 |
| 无 FS，RuntimeDefault | 返回内核内存值 `64980594688` | 无 FS listener |

- 四组 Pod 的服务端 dry-run 和实际 spec 均没有注入容器 Localhost profile；用户的 Pod 级 RuntimeDefault/自定义 profile 保持原值。实际 handler 为 `sysrunc`。四组根目录均为内核 overlay；FS 三组的 `/proc/cpuinfo` 实际设备号与 14 个 sysruncfs 挂载匹配，无 FS 组为零。
- 探针直接调用 `sysinfo()`，并用 `PR_SET_NAME` 设置为 `free` 以匹配既有虚拟化规则。最初未设置该进程名的探针返回内核内存值，属于测试前提错误；修正探针后通过，未扩大产品的 sysinfo 虚拟化范围。可复用源码为 `skills/sysrunc-runtime-validation/scripts/seccomp-notify-probe.c`。
- rootfs 对照 Deployment 保留 PVC 重建后，新 Pod 读回 `/root/persistent-marker=inner-rootfs-1223`。新四组 Pod 在 36.7 秒窗口内 Ready、UID/containerID/重启数不变，应用零重启。
- 候选 FS 的 974 次通知全部落在 1 ms 以下槽位等待桶，最大等待 13.331 微秒，拒绝计数为 0。这是采样时的累计指标，不是与旧版的性能提升结论。
- 对照升级前 63 个外层 FS/测试 Pod，仅专用 K3s 的 `k3s-server` 因内层安装器重启而从 1 次增至 2 次重启，Pod UID 和 rootfs sidecar 不变；其余 62 个身份及状态不变。测试 Deployment、Pod、PVC 均保留。
- 原始身份、真实 syscall、OCI 规则、稳定窗口及隔离测试日志保存在 [adapter-seccomp-218-20261223.json](skills/sysrunc-runtime-validation/data/adapter-seccomp-218-20261223.json)。源码尚未提交或推送。

### 最终 Admission 边界修正与性能门槛

- 补齐 rootfs sidecar 的校验边界：先生成 canonical sidecar，再对应用/init 校验 FS 安全配置，跳过不启用 FS 的 sidecar。覆盖 Pod 级 Unconfined、应用覆盖为 RuntimeDefault 的组合以及 webhook 再次调用；单测和真实 Pod 服务端 dry-run 通过，应用策略保留，sidecar 不被错误拒绝。
- 最终镜像为 `ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:it-218-adapter-seccomp-v2-20261223`，digest `sha256:cd5bbf063f98d16b8d86b949bd063f55304334af6b33e4c19973f146c18fead7`。独立内层 release revision 3；installer 和 admission imageID 匹配，installer status 成功。相对上一候选只替换 Admission，运行中的 Admission `/proc/1/exe` 哈希为 `9bb961a57376a7c3bea20d8e015e94302a23df28ffdec301f11c071e93769fe9`；FS/adapter 二进制保持一致。四组 syscall 探针再次通过，UID、containerID、重启数未改变。共享宿主仍未升级此候选。
- 在同一 218 节点、相同可写镜像 rootfs、同一共享 FS 和相同上游运行时上，分别用旧版及候选 adapter 执行 `adapter-fs`：每种运行时预热 5 轮、计时 100 轮、独立 RSS 100 轮。测试期间未部署或重建其他测试工作负载。结果全部通过 skill 门槛：

| 运行时 | 启动墙钟 P99：旧 → 新（ms） | CPU 中位数：旧 → 新（ms） | 峰值 RSS P95：旧 → 新（KiB） |
| --- | --- | --- | --- |
| runc | 535.94 → 429.92 | 206.91 → 208.32 | 12780 → 12580 |
| crun | 281.18 → 220.25 | 118.02 → 118.32 | 12264 → 12068 |

这组采样检查 adapter 启动路径是否退化，不测 Admission webhook 延迟，也不能据此将共享节点墙钟变化归因于取消 Pod 注入。原始数据为 [旧版 CSV](skills/sysrunc-runtime-validation/data/adapter-seccomp-old-218-20261223.csv) 和 [候选 CSV](skills/sysrunc-runtime-validation/data/adapter-seccomp-new-218-20261223.csv)，哈希与比较结果已补入同节 JSON。

性能测试的专用 rootfs 挂载已卸载；结束超过 30 秒后，broker FD Store 为 92，checkpoint/已知挂载均为 92，恢复预检 `problems=[]`，宿主四项服务 active。没有新增常驻 adapter 进程；保留的常驻进程来自人工检查用 Deployment 和原有 FS/broker/snapshotter。


## 2026-12-23：无持久 rootfs、无特殊目录的验收复测

按 `skills/sysrunc-runtime-validation/SKILL.md` 在 218 复测。源码为 `3fc4d26`，本轮未改产品代码、未安装或升级组件。宿主仍为 Helm revision 130 的 `it-218-overlay-default-20261223`；独立 K3s `default/sysrunc-overlay-k3s-1223` 内为 revision 3 的 `it-218-adapter-seccomp-v2-20261223`。二者的 installer imageID、实际 adapter 路径、上游路径和哈希分别保存在[本次数据](skills/sysrunc-runtime-validation/data/no-rootfs-retest-218-20261223.json)，不能把内层新版 seccomp 结论当作共享宿主已升级。

- 新建 6 个 `default/sysrunc-no-rootfs-{plain,false,fsfalse}-{host,userns}-1223` Pod：分别无注解、`rootfs-rw-layer=false`、再显式 `fs=false`，覆盖省略 `hostUsers` 和 `hostUsers:false`。使用 skill runner 的 `fresh`，6/6 通过，35 秒内 UID、应用启动时间、重启数和运行时身份不变，重启数为零。
- 逐一核对当前 CRI sandbox、adapter 和上游哈希：实际使用默认 handler 的 `/usr/bin/sysrunc-oci-runtime`、上游 `/usr/bin/sysrunc` 及 `sysrunc` snapshotter。实际根挂载为内核 `overlay`；按 container ID 检查对应 `fuse-overlayfs` 进程为空；容器无 FUSE 挂载、无特殊目录挂载、无 FS seccomp listener、无 rootfs sidecar、无 PVC。读取真实 OCI bundle 和 `/proc/self/mountinfo`，不以共享 daemon 是否存在判断。
- 6 组根目录写入/读取、镜像 `VOLUME` 初始文件、集群 DNS、本地 HTTP 及跨 Pod HTTP 全部通过。
- 仅重建本次新建的 `sysrunc-no-rootfs-plain-userns-1223`：UID 改变，写入 `/root/no-rootfs-recreate-marker` 的临时文件消失，镜像 `VOLUME` 初始文件仍可读，根挂载仍为 `overlay`；重建后再次稳定观察至少 35 秒，重启数为零。BusyBox `stat` 将 overlay 名称显示为 `UNKNOWN`，改用 mountinfo 校验后通过，这是探针识别限制。
- 复测原外层 10 组和内层 4 组，稳定观察 37.5 秒通过。无 rootfs 及 `false` 均走内核 overlay，FS-only 仍是内核 overlay 加 14 个有效 `sysruncfs` 挂载。外层两组 PVC rootfs 保留对应 `fuse-overlayfs`，内层 PVC rootfs 保留物化后的 ext4 bind。内层无 rootfs 三组无特殊目录挂载，只有 FS-only 有 FS listener。此轮 PVC 对照未重建，不能替代先前的持久化重建验收。
- Ubuntu 与 Rocky 的 systemd 均为 `running`、失败单元为空、journald 活跃。最终核对原有 70 个 FS/验收 Pod 的 UID、容器 ID、Ready 和重启数无变化，宿主四个 Sysrunc 服务均 active。

测试环境保留：新增 6 个 Pod 位于 `default`，标签 `sysrunc-test=no-rootfs-retest-1223`；原 Deployment、Pod、PVC 均保留。本轮为无 rootfs 范围验收，未重跑 Docker 驱动、性能或故障恢复矩阵。


## 2026-12-23：218 default 安装 K3s Chart 0.1.1 与面板

外层 release `default/sysrunc-k3s-chart-1223` revision 2 为 `deployed`，Deployment `sysrunc-k3s-chart-1223-k3s` 2/2 Ready，同名 20Gi `disk-default` PVC Bound 并保留。内层 `w7panel-offline` HelmChart 按用户指定 URL、`version: v1.1.115`、`targetNamespace: default` 和两个 `set` 参数安装。内层主 Deployment 与 agent 均 1/1 Running，首页 HTTP 200；与外层一起稳定观察超过 35 秒，UID、容器 ID、Ready 和重启数不变。数据见 [安装记录](skills/sysrunc-runtime-validation/data/k3s-chart-install-218-20261223.json)。

本次包含现场修复，不能视为 0.1.1 包完全自动安装已通过：

- 先前 0.1.0 保留的环境后来已自动安装内层 Sysrunc。本次删除其 HelmChart，执行卸载 hook，保留 PVC 重启专用 K3s；核对 release Secret 和 RuntimeClass 消失后清理残留 webhook 与 HelmChart finalizer。内层默认 handler 已恢复 K3s 上游 runc，最终不存在 Sysrunc HelmChart。
- 面板默认需要 cert-manager Certificate CRD；额外安装 cert-manager v1.16.2、创建初始 issuer，面板初始化脚本随后管理正式 CA。
- 在持久 rootfs 中建立 `/var/run/k3s -> /run/k3s`，满足面板 agent 的 hostPath。agent 的 privileged sandbox 在外层用户命名空间下挂载 sysfs 返回 EPERM；仅对本次内层 agent DaemonSet 关闭 privileged，显式添加 SYS_ADMIN、SYS_PTRACE 后启动成功。此为现场 patch，后续面板 Helm 更新可能覆盖。
- 补齐面板镜像自带的 Higress CRD 与 namespace。核对新环境的初始化失败发生在旧 Sysrunc webhook 引用已不存在的 Service 后，使用独立 `w7panel-bootstrap-resume-1223` Job 重跑初始化，最终 Complete。

剩余限制：cert-manager-csi-driver 仍因 privileged sandbox 的 sysfs 挂载 EPERM 未启动；最终观察 Higress controller 0/2、gateway 0/1。内层没有 Cilium，用户指定 `io.cilium/node` 的面板 LoadBalancer 尚无外部地址。面板主服务正常不代表上述附加组件已通过。保留全部测试资源，本次未改共享宿主运行时或删除 PVC。

## 2026-12-23：K3s chart 内置组件及端口

`sysrunc-k3s` 0.1.3 内置 w7panel/manifests 的 cert-manager 1.20.1、Higress 2.2.3 和面板 1.1.115 清单，排除 Cilium，内层 Sysrunc 默认关闭。源面板清单和 chart values 均删除 servicelb.loadBalancerClass。外层容器声明 TCP 6443、9090、80、443、8000；不代表端口已建立转发。Helm lint、三个清单逐对象比较、启动脚本语法和端口渲染断言通过。218 原专用 release 保留 PVC 升级。

现场面板 LB Service 因不可修改 class 而重建，保留原 ClusterIP/NodePort。面板 webhook 把空 SVC_LB_CLASS 注入非法空 class，需临时移除面板 Deployment 环境变量；尚未固化上游 chart。面板升级也曾因 agent privileged 人工 patch 的 SSA 字段归属冲突失败，已处理字段归属并重试。cert-manager CSI 的 sysfs EPERM 与 Higress 缺少 higress-ca-root-cert 等就绪问题仍需独立解决，不能声称整个内层系统验收通过。

最终外层 release revision 4（chart 0.1.3）deployed，K3s Pod 2/2 Running、零重启；实际 Deployment 端口为 TCP 6443/9090/80/443/8000。面板与 agent Ready，HTTP 检查成功；Higress controller 2/2、gateway 1/1 已恢复。面板 LB Service 已无指定 class，K3s servicelb Pod 1/1。cert-manager CSI 仍 0/3，面板 Helm revision 2 失败历史仍存在、重试 Job 运行中，本轮未宣称全组件验收通过。
