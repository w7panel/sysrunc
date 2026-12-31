# 218 内层 shim 代理实验验收

本记录仅对应 `experiment/runtime-agnostic-fs` 分支和 218 隔离 release。原始 Pod、PVC、checkpoint、日志、指标及 kubeconfig 留在仓库外。本实验由 `sysrunc.io/inner-shim-proxy=true` 与宿主 `installer.shimProxy=true` 显式开启；默认值仍为关闭。

## 方案与制品

- 内层安装器在代理 socket 可见时，于 `/usr/local/bin/containerd-shim-runc-v2` 安装包装器；普通 shim 请求直接调用内层原生 shim。内层 FS Pod 的 `start` 请求交给外层 `sysrunc-fs`，由宿主启动原生 shim 并进入外层 K3s 的 user、mount、PID、cgroup、net 等 namespace。启动器先进入请求者的外层容器 cgroup，避免继承 `sysrunc-fs.service` 的生命周期，同时保持内层 cgroup 委派权限。目标 PID namespace 内的 shell 等待 shim 启动，保证 shim 的父 PID 非零。
- 宿主代理验证 Unix `SO_PEERCRED`、已注册外层容器的 namespace/cgroup、bundle 目录 FD 与 OCI spec。OCI prep 只为带注解的外层 `k3s-server` 挂入 `/run/sysrunc/shim-proxy` 目录。admission 要求 FS、`hostUsers:false` 和具名 `k3s-server`。原生 runc 仍负责基础 `/proc`、`/sys` 挂载。
- 按 Makefile 和 `deploy/Dockerfile.sysrunc-k3s` 构建并推送 `ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc-experiment:v0.1.13-inner-shim-proxy-20261230-5`，远端 digest 为 `sha256:4542c00c3e0f7bea183e05d7e2328a4f0690374e475e5fabb7478d9a139ee412`。宿主 release `default/w7panel-sysrunc` 为 revision 173；隔离 K3s release `default/sysrunc-view-k3s` 为 revision 20；内层 `kube-system/sysrunc` 为 revision 7。隔离 PVC UID 保持不变。

## 现场结果

- 宿主安装器输出 `Done.`；`sysrunc-fs`、FD broker、snapshotter 均为 active。真实外层 `k3s-server` OCI bundle 的 listener 为 `/run/sysrunc/sysfs-seccomp.sock`，`SCMP_ACT_NOTIFY` 仅含 `sysinfo`。内层 FS/rootfs 容器 bundle 无 listener、无 notify 规则。
- 内层 FS 探针达到 Ready，可 `exec`，宿主原生 `containerd-shim-runc-v2` 位于外层 K3s cgroup 和 PID namespace，shim 的 `Seccomp: 0`；外层 K3s init 的 `Seccomp: 2`。探针进程同样显示 `Seccomp: 0`，证明未继承外层过滤器。其 `/proc/meminfo` 读得 `MemTotal: 524288 kB`，`/sys/devices/system/cpu/online` 为 `0`，`memory.max` 为 `536870912`，mountinfo 有 14 个 `/proc` 与 `/sys` 的 `sysruncfs` 子挂载。
- 内层 cert-manager CSI 证书卷探针 Ready，容器启动命令验证 `tls.crt`、`tls.key` 非空。内层 rootfs Pod 的应用在 `/root` 写入标记；Deployment 先缩至 0、等旧 Pod 退出，再恢复 1。新 Pod UID 与旧 UID 不同，原 PVC UID 保持不变，标记读回一致，两个容器均 Ready。
- 宿主 FS 重启前以宿主 checkpoint 加内层 checkpoint 扫描活进程 mount namespace：4 个宿主容器、573 个 mount namespace、`problems=[]`。重启后原生 shim PID 仍在，代理 socket 重建，存活 FS Pod 的视图与 `exec` 正常，新建 FS Pod Ready。临时 FS/CSI 探针均已删除。
- 恢复后空闲 10 秒采样：`sysrunc_fs_seccomp_notification_origin_total` 增量为 `outer=244`、`inner_pod=20`；宿主 FS 主进程 CPU 约 2.3%。这是单次短窗读数，不能当作长期 CPU 或通知负载结论。

## 排障与限制

最初的宿主代理先后遇到 `nsenter` 工作目录参数、socket 文件 bind 的旧 inode、PID namespace 内父 PID 为 0、独立 cgroup 无内层写权限；最终镜像均已修正。隔离 K3s 首次更新时，旧内层安装器仍使用旧 socket 路径，需在隔离实例临时恢复原生 shim 链接后完成内层安装器更新。一次手工 `kubectl set image` 与 Helm 字段管理冲突使内层 revision 6 失败；字段归属修复后，revision 7 为 deployed。此后 K3s API 启动 hook 曾停滞，正常重启一次后恢复 Ready。入口自恢复的后续补验见下文；长时间稳定性仍需验证。

源码 `make test`、`deploy/tests/sysrunc-inner-adapter.bats`、`helm lint charts/sysrunc` 和 `git diff --check` 通过。运行时验收 skill 的 100 轮 runc/crun 对照性能门槛尚未执行；该脚本测 OCI adapter，不能直接覆盖此次新增的内层 shim 代理路径。因此当前结论限于**隔离实例功能可行**，不作为生产默认开启的依据。

## 入口自恢复补验

外层 `k3s-server` 的 OCI prestart hook 现在会在 K3s/containerd 启动前检查内层发布标记与代理 socket。新版发布存在 `sysrunc-oci-shim` 时，原子恢复 `/usr/local/bin/containerd-shim-runc-v2` 的受管链接；旧发布尚无该二进制时，暂时链接内层原生 `/bin/containerd-shim-runc-v2`，使升级安装器 Job 可启动。新安装器接受这个临时链接并切回代理。恢复只处理显式开启 `inner-shim-proxy` 的 `k3s-server`，遇到无关文件或链接立即拒绝覆盖。

- 镜像按项目 Makefile 和 Dockerfile 构建并推送：`ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc-experiment:v0.1.13-inner-shim-recovery-20261230-1`，远端 digest `sha256:2d5f6c1089644997f71e04b7e3cbdac8b4f64319d1df27d73c5c64758491e8fb`。宿主 `default/w7panel-sysrunc` 升至 revision 174，installer 输出 `Done.`；宿主 `sysrunc-oci-hook` 哈希与本地构建一致，FS、broker、snapshotter 均 active。
- 更新前恢复预检扫描 4 个宿主 checkpoint 容器和 573 个活跃 mount namespace，`problems=[]`。在隔离 K3s 中删除受管 shim 链接，再将 Deployment 缩至 0、等待旧 Pod 退出、恢复为 1。新链接的修改时间早于新 `k3s-server` 进程启动时间，说明恢复发生在 OCI prestart 阶段，无需手工补链接；外层 Pod `3/3 Running`，原 PVC UID 不变。
- 内层节点 Ready。新建并删除的 FS Pod 可 `exec`，`/proc/meminfo` 为 `524288 kB`，CPU online 为 `0`，有 14 个 `sysruncfs` 子挂载，进程 `Seccomp: 0`。CSI 证书卷探针 Ready 后已删除。原 rootfs Pod 能读取保留的两个标记文件。重建初期 admission 和 metrics-server 短暂未就绪，随后恢复；最后 35 秒窗口中，非 Job Pod 全部 Ready，内层容器重启数未增加，外层三个容器均 Ready 且未重启。
- `make test`、内层安装 Bats、Chart lint/render 和 diff 检查通过。旧发布缺少代理二进制的回退路径已由本地自动化测试覆盖，但本次现场仅复现了新版发布的入口缺失；未在 218 现场降级内层安装器或执行长期稳定性与代理吞吐测试。代理仍保持显式 opt-in。

## 最终镜像冷重建回归

宿主隔离 release 升至 revision 175，镜像为 `ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc-experiment:v0.1.13-inner-shim-recovery-20261230-2`，远端 digest `sha256:470e936f766dda1f2213775a7714479a9e5d6d79e4ee8688c06d69bc1163a923`。安装器输出 `Done.`，宿主 FS、broker、snapshotter active；宿主 hook 哈希与构建件一致。更新前恢复预检 `problems=[]`。再次删除受管 shim 链接，外层 Deployment 先缩至 0、等旧 Pod 退出，再恢复至 1，PVC UID 保持不变。

重建后外层 Pod `3/3 Running`，链接存在，但新建内层 FS Pod 的 PID 1 为 `Seccomp: 2`。其 OCI spec 没有自身 seccomp 过滤器或 listener；宿主查到 sandbox shim 是由内层 K3s 派生的原生 `/bin/containerd-shim-runc-v2`，本身也是 `Seccomp: 2`。该 Pod 仍有 14 个 `sysruncfs` 子挂载、512 MiB 内存和 1 CPU 视图。链接最终修改时间晚于首批内层 shim 启动时间，且内层安装器也会重写链接；现有证据不能单凭修改时间区分 prestart hook 和安装器的写入。**最终镜像的整 Pod 冷重建自恢复未通过。**

在链接已存在时仅重启隔离外层的 `k3s-server` 容器，再新建的内层 FS Pod PID 1 为 `Seccomp: 0`，14 个 FUSE 子挂载和限额视图正常。这证明代理路径可用，但需要额外重启才恢复，不能作为冷重建通过。临时 FS Pod 已删除；外层 Pod Ready，原 PVC UID 未变。此次重启后，内层 admission、metrics-server 和一个 cert-manager webhook 因健康探针超时仍未 Ready，故本轮整体验收也未通过。

负载在同一隔离实例中再次出现峰值：实时恢复指标的三个连续 10 秒窗口分别有 30,377、33,289、30,692 次通知，FS 主进程使用 1,273、1,289、1,209 个 CPU tick（`CLK_TCK=100`），128 个处理槽满载且有等待，拒绝增量为 0。另一个 10 秒窗口的来源增量为 `outer=30,753`、`inner_pod=16`。低谷的 30 秒窗口为 `outer=917`、`inner_pod=52`，FS 主进程 84 tick。先前内核探针已将峰值调用者定位到外层 `/bin/k3s init`；其内部触发高频 `sysinfo` 的原因仍未证实。结论已补充到对应 TAPD 需求，原始指标保存在仓库外。

## 冷重建时序修复与复验

上游 runc `v1.3.7` 在 `prepareRootfs` 中于 `pivot_root` 之前执行 `prestart`。因此原 hook 通过 `/proc/<init-pid>/root` 恢复链接时，尚不能保证读到最终容器根目录。先尝试从该进程的 mount namespace 定位 OCI `bundle/rootfs`，发布实验镜像 `v0.1.13-inner-shim-recovery-20261231-3`（digest `sha256:e191844956cd55b75a851189540a53eeb3b76a9fa67ab5ce80b7e43f3ce35490`），宿主 revision 176。整 Pod 冷重建后链接直到容器启动约 25 秒后才出现；新建内层 FS Pod 为 `Seccomp: 2`。这次尝试**未通过**，没有作为最终方案保留。

最终将恢复动作移到 OCI adapter 的 `runc create` 返回后、`runc start` 前。此时 init 已切换到最终 rootfs、仍暂停，adapter 调用显式 `--recover-shim` hook；只对带 `inner-shim-proxy` 注解的 `k3s-server` 执行。恢复失败会使 create 返回错误，避免 K3s 以错误入口启动。原有 socket、发布标记、可执行文件及受管链接校验仍生效。`make test`、内层安装 Bats、Chart lint/render 和 `git diff --check` 通过。

- 按 Makefile 和 Dockerfile 构建并推送实验镜像 `ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc-experiment:v0.1.13-inner-shim-recovery-20261231-4`，远端 digest `sha256:5db5feb26261183473f78e35f4f96ea57f983948df01c2d524781da673570fe3`。宿主隔离测试安装 release 为 revision 177，installer 输出 `Done.`，宿主 hook 与 adapter 哈希均和构建件一致，FS、broker、snapshotter active。更新前恢复预检扫描 4 个宿主 checkpoint 容器和 565 个活跃 mount namespace，`problems=[]`。
- 删除隔离外层 Pod 内的受管 shim 链接，将具名 Deployment 缩至 0，等旧 Pod 完全退出再恢复至 1。新 Pod `3/3 Ready`；链接修改时间与容器启动同秒，启动后即时检查已存在，未靠安装器在约 25 秒后补链。PVC UID 仍为原值。
- 重建后新建内层 FS Pod 的 PID 1 `Seccomp: 0`，真实 OCI 无 listener 和 notify 规则；`/proc/meminfo` 为 `524288 kB`，CPU online 为 `0`，有 14 个 `sysruncfs` 子挂载。真实外层 OCI listener 为 `/run/sysrunc/sysfs-seccomp.sock`，notify 规则仅 `sysinfo`。内层 rootfs Pod 读回原有持久标记；新建 cert-manager CSI 证书卷 Pod Ready，`tls.crt`、`tls.key` 非空，进程 `Seccomp: 0`、14 个 FUSE 子挂载；临时 CSI Pod 已删除。
- 冷重建后的 30 秒稳定窗口中，21 个非 Job 内层 Pod 均 Ready，重启数未增加；外层 3 个容器 Ready、重启数为 0。同期宿主 FS 主进程消耗 85 CPU tick（`CLK_TCK=100`，约单核 2.8%），通知增量为 `outer=921`、`inner_pod=48`。另一个 120 秒内核探针对外层 `k3s init` 仅记录约 105 次 `sysinfo`，没有重现高峰；用户栈因 Go 程序展开不完整，不能据此认定调用源。此前间歇性高峰是否消失仍未证实。内层 API 在节点 IP 切换后曾对 `kubectl exec` 返回旧 kubelet 证书地址的 TLS 错误；本次容器内核状态通过内层 `crictl exec` 直接验收。

## 间歇性 FS 高负载复查

2026-12-31 在同一 218 隔离实例只读复查，外层 Pod `3/3 Running`，FS 主进程 PID 未变。一个 15 秒窗口中 `outer` 通知从 829,847 增至 874,019，`inner_pod` 仅从 2,594 增至 2,626；FS CPU 从 33,540 增至 35,355 tick，处理槽达到 128。低谷 10 秒窗口通常只有约 200–400 次外层通知，FS CPU 为约 20–60 tick。负载仍有间歇性峰值，冷重建修复并未消除它。

先前使用 `syscalls:sys_enter_sysinfo` 的探针在峰值时仍显示每个 K3s 进程约每秒一次；该探针位于 seccomp 拦截之后，不能用于统计被用户通知拦下的调用。改用内核 `seccomp_do_user_notification` kprobe 后，捕获到目标外层 Pod 的 `containerd` 进程（宿主 PID 662188，属于外层 `k3s-server` 容器的 `init.scope`）在一个 10 秒窗口出现 9,454 次通知；同一时段 FS `outer` 计数增加约 6,249 次，CPU 增加 230 tick。其余内层 Pod 通知占比很小。宿主还有其他 K3s 实例，已用目标 Pod UID 的 cgroup 确认此 PID 的归属。此前将热点归于 `/bin/k3s init` 缺少直接证据；不同窗口的热点进程可能不同，具体高频调用代码路径尚未证实。

对该 PID 另做 180 秒、每 128 次通知采一条用户栈的有界探针，该窗口未复现峰值，仅记录 2,930 次通知。K3s Go 二进制的用户栈展开不完整，离线符号化产生不一致的帧，不能据此判定调用函数。原始计数和栈保存在仓库外；本次没有修改工作负载、策略或现场服务。

源码路径表明，外层 `sysinfo` 通知会先进入 `processSysinfo` 并经 IPC 调用 proc worker 的 `read_sysinfo_memory`；worker 对每次请求读取 `/proc/<pid>/exe` 和 `/proc/<pid>/comm`，只为进程名 `free` 生成虚拟内存数据。上述热点 `containerd` 因不匹配而最终收到 `CONTINUE`。这解释了为何没有改写视图的 `sysinfo` 也能消耗 FS CPU：峰值仍要经过来源分类、通知调度、IPC 和进程名判断。高频调用的上游业务触发点尚未从可靠用户栈中查明；后续 240 秒有界采样未再次捕获大峰值。

随后持续高峰再次出现，内核探针在一个 10 秒窗口记录目标外层 Pod 的 `k3s server` 进程（宿主 PID 661366）产生约 60,652 次通知，而同窗 `containerd` 仅 124 次。再按线程统计，约 61,869 次请求集中于单个 TID 663871。FS 指标在约 11 分钟内累计新增超过 100 万次 `outer` 通知，现场 `in_flight=128`、`waiting=1`，内层 admission 和 metrics-server 曾因健康探针超时而重启；仅凭时间相关性尚不能断定重启由 FS 引起。故高峰发起进程并不固定：`containerd` 曾有较小峰值，较大的持续峰值来自外层 `k3s server` 的单线程密集调用。针对该线程的采样只得到系统调用入口地址，不能可靠归因到 K3s 的具体函数。一次内层 `crictl stats` 读取 57 个容器时，目标 `containerd` 的 5 秒通知最高仅 172 次，未重现峰值。

宿主核对 `/bin/k3s init`、`k3s server` 和 `containerd`：三者均在目标外层 Pod 的 cgroup 与同一 PID namespace 中，且均为 `Seccomp: 2`、`Seccomp_filters: 1`。新建内层 FS Pod 的 shim 与容器进程为 `Seccomp: 0`。因此 shim 代理避免了新内层进程继承外层过滤器，但外层 K3s 进程自己的 `sysinfo` 仍会通知 FS。复查结论已写入 TAPD 需求评论 `1162789787001014545`。

后续已优化外层通知处理并增加内存快照缓存，固定调用量下的 CPU 对照、实际 Pod 验证和限制见 [218 sysinfo 缓存验收](sysinfo-cache-218-validation.md)。
