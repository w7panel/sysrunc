# 218 的 sysinfo-only 隔离实验

2026-12-30 在 218 的独立 `default/sysrunc-view-k3s` release 上验证外层 `sysrunc.io/seccomp-scenario=sysinfo-only`。原始 Pod、OCI、指标与 PVC 快照保存在仓库外。本记录只保留验收摘要。

## 实现与镜像

- 新增显式 `sysinfo-only` 策略，外层只对 `sysinfo` 使用 `SCMP_ACT_NOTIFY`；`normal` 和 `mount-sysinfo` 均保持原行为。Admission 与 OCI prep 要求同时启用 FS；内层 view-only 不接受该场景。
- 按项目 Makefile 和 Dockerfile 构建、推送 `ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:v0.1.13-sysinfo-only-20261230-1`，远端 digest 为 `sha256:38c96cfded3e11ed0adc239d10bb1eaaa934923fdba74ed7e4130ed5fe4835c6`。策略、OCI prep、Admission 的相关 Go 测试，以及部署 Bats 与两种 Chart render 通过。
- 更新宿主前，恢复预检纳入宿主和内层 checkpoint，宿主 31 个 checkpoint 容器，`problems=[]`。安装器输出 `Done.`；镜像和宿主 `sysrunc-oci-prep` 哈希一致，FS、broker、snapshotter 均 active。

## 功能结果

- 实验 Pod 的真实 OCI `config.json` 中，FS listener 为 `/run/sysrunc/sysfs-seccomp.sock`，通知规则仅 `sysinfo`。`/proc` 和 `/sys` 的 OCI 基础挂载仍分别为 `proc`、`sysfs`，由原生 runc 创建；没有迁出基础挂载。
- 外层 Pod `3/3 Ready`。内层 view-only 容器无 listener、无通知规则；`/proc` 和 `/sys` 基础挂载可见，14 个 `sysruncfs` 子路径实际挂载，虚拟 hostname、内存和 CPU 视图可读。
- 内层临时 view-only Pod 创建后 Ready，删除成功。cert-manager CSI driver `3/3 Running`；使用现有 CA issuer 的临时证书卷 Pod Ready，实际读到非空 `tls.crt` 与 `tls.key`，探针已删除。
- 内层 rootfs 应用在 `/root` 写标记后先缩容到 0、等待旧 Pod 删除，再恢复到 1；新 Pod UID 不同，原 PVC UID 不变，标记读回成功。外层 PVC 也始终 Bound 且 UID 不变。

## 单实例负载对照与最终状态

按本次要求，删除目标之外的 11 个带 FS 注解的 Deployment，包括两个 CKM 实例，并删除一个独立 FS 测试 Pod。删除 CKM 前先移除其 PVC 的 ownerReferences；CKM 删除 finalizer 未自行完成，确认 Deployment 和 Pod 已退出后移除 finalizer。关联的 9 个 PVC 逐一比对，均仍 Bound 且 UID 未变。最终 218 上只有 `default/sysrunc-view-k3s-k3s` 一个带 FS 注解的 Pod。

同一宿主的 `sysrunc-fs` CPU tick 与通知计数按连续 10 秒窗口取样；计数属于宿主 FS 进程，不是单 Pod 指标。清理其他 FS 工作负载前，CPU 为 189–264 tick、通知为 7,811–9,107 次；清理后，`mount-sysinfo` 为 20、27、29 tick 和 165、275、427 次。单实例 `sysinfo-only` 两轮窗口分别为 35、111、39 tick 和 372、391、230 次，以及 89、38、102 tick 和 284、215、294 次。恢复 `mount-sysinfo` 后为 25、21、38 tick 和 427、255、160 次。所有窗口的 `notification_rejected_total` 增量为 0，采样时等待队列为 0。

本次负载回升主要来自同节点其他 FS 工作负载的合计通知；清理后下降约一个数量级。无法仅凭宿主总计数定位其中某一个 Pod。单实例空闲窗口没有显示稳定的 CPU 或通知降幅；这项数据用于排查负载，不是挂载功能实验的成败条件。

过程中曾因误把 CPU 降幅作为条件而短暂回切到 `mount-sysinfo`。按本实验的功能目标重新验收前再次运行恢复预检，宿主及内层 checkpoint 均纳入，`problems=[]`。最终保留宿主 Helm revision 167 的 `sysinfo-only` 测试镜像和独立 release revision 17 的 `systemContainer.seccompScenario=sysinfo-only`。安装器输出 `Done.`，运行中的 imageID 与上述 CCR digest 一致，FS、broker、snapshotter 均 active。最终外层 Pod `3/3 Ready`，真实 OCI 通知规则仅 `sysinfo`，基础挂载类型仍为 `proc`、`sysfs`，外层 PVC UID 未变。最终单实例的三个连续 10 秒窗口分别为 82、39、57 CPU tick 与 498、399、281 次通知；拒绝增量、等待数和处理中数量均为 0。

最终状态下再次创建临时内层 view-only Pod 和 CSI Pod，两者均 Ready 且可删除。前者真实 OCI 无 listener 和通知规则，mountinfo 同时显示基础 `/proc`、`/sys` 挂载与 14 个 `fuse sysruncfs` 子挂载，虚拟 hostname、内存和 CPU 视图可读；后者从 CSI 卷读到非空证书及密钥。原内层 rootfs PVC UID 未变，持久化标记仍可读。默认策略未修改；目标外 FS Deployment 按本次要求删除并保留 PVC。

后续在不改变该 Pod 的 `sysinfo-only` 策略下，宿主更新到 revision 168，开启可选通知来源计数。当前运行状态与内外层来源的受控验证见[218 来源识别验收](notification-origin-218-validation.md)。

## 2026-12-30：仅处理外层 sysinfo 与统一视图缓存

本次改动提交为 `7f6d82f`。宿主隔离 release 升至 revision 169，测试镜像为 `ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc-experiment:v0.1.13-sysinfo-cache-20261230-1`，远端及运行中的 imageID digest 均为 `sha256:993c03deb48e7d0c6a29ffced56f486d39d91bd176d368e0ad0a3f609e27aee7`。安装器输出 `Done.`，宿主 FS、broker、snapshotter 均 active。目标外层 release 保持 revision 17；其余 FS Deployment 没有重新部署，PVC 保留。

默认 `normal` 与显式 `sysinfo-only` 现在均只通知 `sysinfo`，Admission 和 OCI prep 拒绝旧 `mount-sysinfo`。只有来源明确为 `outer` 的通知由 FS 虚拟化；`inner_pod`、`nested_other`、`unknown` 返回 `CONTINUE`。移除 seccomp `/proc` 快路径、ADDFD 和预热；动态只读 `/proc` 与 `/sys/devices/system/cpu` 视图共用 memfd 缓存，沿用各资源原有 TTL。

源码 `make test`、36 项部署 Bats、`make chart`、`make build`、相关 race 测试与 `git diff --check` 通过。相同节点、rootfs、运行时下，runc/crun 各预热 5 次、计时与 RSS 各 100 次，六项性能门槛均通过：runc wall P99 403.47→393.86 ms、CPU 中位数 194.78→186.62 ms、RSS P95 12608→14184 KiB；crun 分别为 186.17→166.52 ms、107.87→104.31 ms、12588→14184 KiB。

保留原外层 PVC，先缩容到 0 并等待旧 Pod 删除，再恢复到 1。新 Pod UID 不同，持久化标记读回成功，PVC UID 不变。真实外层 OCI `config.json` 的 listener 为 `/run/sysrunc/sysfs-seccomp.sock`，唯一 `SCMP_ACT_NOTIFY` 规则为 `sysinfo`；`/proc`、`/sys` 基础挂载类型仍分别为 `proc`、`sysfs`。外层 `/proc/meminfo` 为 8 GiB、`/proc/cpuinfo` 为 4 CPU，`/sys/devices/system/cpu/online` 为 `0-3`，相关视图文件实际走 `sysruncfs`。

内层原有 512 MiB/1 CPU 与 1 GiB/2 CPU 应用的 `/proc/meminfo`、`/proc/cpuinfo` 均符合限制，14 个 FUSE 子挂载恢复。临时 view-only Pod 创建、Ready、删除成功，真实内层 OCI 无 listener 和通知规则，基础 `proc`、`sysfs` 仍存在；临时 CSI Pod 创建、Ready、删除成功，证书和私钥均非空。原内层 rootfs 应用标记仍可读，PVC UID 保持不变。外层 `free` 显示 8 GiB；内层 `free` 的原生 `sysinfo` 显示宿主总内存约 64.98 GB，而内层 FUSE `/proc/meminfo` 仍显示 512 MiB。受控内层 `free` 调用期间 `inner_pod` 来源计数增加，外层调用期间 `outer` 来源计数增加；来源计数包含并发背景流量，不直接作为单次调用数。

外层 Pod 重建后 IP 变化，持久化的内层 kubelet serving 证书仍含旧 IP，导致 `kubectl exec` 的 TLS 校验失败。仅在该隔离实例轮换 kubelet 证书并重启 K3s 应用容器后，`kubectl exec` 恢复；外层 Pod UID、PVC 均未再变化。此操作使应用容器重启一次，内层系统组件也随 K3s 重启，不能报告为零重启升级。

宿主恢复指标观察到缓存命中、未命中及条目增长，`bypasses_total=0`。指标文本文件每 15 秒刷新，不能据此计算精确的 10 秒窗口；早先由文本文件得出的 `0`、`535`、`374` 等窗口仅能说明采样时状态，不能解释成实际瞬时频率。改用恢复指标 Unix socket 实时采样后，先观察到每 10 秒 178–500 次通知、约 21–95 CPU tick，随后连续四个 10 秒窗口升至 17073、37207、38435、34860 次，FS 达到 128 个处理中请求，CPU 最高 1264 tick；拒绝数保持 0，累计槽位等待最大值 7.85 ms。内核 `seccomp_do_user_notification` 探针在峰值窗口将高频调用定位到外层容器的 `/bin/k3s init` 进程，单个窗口约 6 万次，内层 Pod 并非此次峰值主因。进程内部触发循环的调用点及其与此次代码改动的因果关系尚未证实，不能宣称长期负载下降。删除临时 Pod 后，恢复预检报告 4 个 checkpoint 容器、561 个 mount namespace、`problems=[]`。原始 CSV、指标、OCI 与运行身份均保存在仓库外。
