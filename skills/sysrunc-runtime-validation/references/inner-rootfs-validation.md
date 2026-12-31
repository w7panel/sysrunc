# 内层仅 rootfs 验收

## 必须满足的条件

- 外层 K3s 显式开启 `sysrunc.io/fs=true`，保留外层用户命名空间隔离；内层测试 Deployment 只设置 `sysrunc.io/rootfs-rw-layer`，默认省略 `hostUsers`，不设置 FS 或旧 seccomp 注解。
- 内层 containerd 对应 CRI runtime 插件的生效配置包含 `restrict_oom_score_adj = true`。这是内层运行时配置，不修改宿主全局 OOM 参数或外层安装配置。仅检查模板不算通过。
- 内层节点 Ready，普通 Pod 和 rootfs Pod 能创建 sandbox；rootfs 应用及 sidecar 均 Ready。rootfs 不得自动赋予系统容器 capabilities 或开启本层 FS。
- 在应用 `/root` 写唯一标记，记录 Pod UID 与 PVC UID。缩容到 0，等待旧 Pod 完全退出，再恢复到 1；必须读回同一标记，Pod UID 改变而 PVC UID 保持不变。
- 重建后至少观察 30 秒，全部容器保持 Ready，无异常重启。首次 sidecar 尚未就绪错误只有在重试后恢复并完成上述读写时才能忽略。
- 内层仅 rootfs 可以继承外层 `/proc` 虚拟视图；这不代表本层资源视图隔离通过。内层 Admission 和 OCI prep 应拒绝 FS 注解。

## 2026-12-25 CKM 实例现场验证

原外层仅启用 rootfs，K3s 因 iptables 权限不足及 `/dev/kmsg` 缺失退出。显式开启外层 FS 后 API 恢复，但内层 sandbox 报 `failed to update /proc/self/oom_score_adj: Permission denied`。外层进程继承的 OOM 分数为 999；在内层模板增加 `restrict_oom_score_adj = true` 并主动重启内层 K3s 后，普通 Pod、CoreDNS、面板和 admission 恢复。

内层原测试模板同时带 FS 及旧 seccomp 注解，本次移除这两项，并修正遗留的命令转义错误；保留原 rootfs PVC。实际 Pod 只有 rootfs 注解，`hostUsers` 未设置，应用 `CapEff=00000000a80425fb`、`Seccomp=2`。在应用 `/root` 写入唯一标记，按先停后启顺序重建后，新 Pod UID、原 PVC UID、原标记内容核对通过；两个容器均 Ready，观察超过 30 秒，重启数为 0。外层 K3s 两个容器 Ready，内层节点 Ready。

本记录是既有 CKM 实例的现场配置验证，内层仍使用原有安装版本，不能替代本次源码改动发布后的安装升级验收。源码已将该项加入内层配置生成及 agent 生效检查，并覆盖 containerd 配置版本 2、3、4；宿主生成路径保留原值或原先缺省状态。尚未发布包含本次修改的新镜像。原始配置、UID 和日志保存在仓库外。

## 2026-12-28 独立 K3s 实测

使用独立 K3s 测试实例，未使用 CKM。外层 Pod 保留 `sysrunc.io/fs=true`、`hostUsers:false`、FS listener 和真实 `sysruncfs` 挂载；PID 1 为 `Seccomp: 2`。内层 HelmChart 已更新到 rootfs-only 镜像 digest `sha256:9c5466e96f5cb587992f209a0545e2c47a16e802e9e49926bebae954a50f9b47`，安装 Job Completed，installer 与 Admission Ready，生效的 containerd 配置含 `restrict_oom_score_adj = true`。内层 Admission 参数为 `-rootfs-only=true`，对 `sysrunc.io/fs=true` 的 Pod 和 Deployment server-side dry-run 均明确拒绝；已安装 OCI prep 也拒绝该请求。普通 Pod 和 rootfs Pod 均可运行。原内层 FS 测试 Deployment、独立 Pod 和 Service 已移除；两份原 PVC 保留。

内层 rootfs Deployment 保留原 PVC，先缩容为 0 并等待旧 Pod 完全退出，再恢复为 1。新 Pod UID 改变，PVC UID 不变，`/root/marker` 读回原内容；应用和 sidecar 为 `2/2 Ready`、重启数均为 0，观察超过 30 秒。独立特权探针只读运行成功，内层 UID/GID 0 映射到非物理宿主 0，user、mount、PID namespace 与物理宿主不同。普通 PVC 测试 Pod 过去累计重启的最近一次为 `sleep 3600` 正常退出，不能记作异常崩溃。外层 K3s 在内层安装器更新配置时受控重启一次，此后恢复 `2/2 Ready`。原始日志和现场身份保存在仓库外。

### 最终 rootfs-only 制品复验

补上内层 release 同目录 `sysrunc-oci-prep.rootfs-only` 标记后，重新构建并发布 `w7panel-sysrunc-rootfs-only:20261228-3`，远端 digest 为 `sha256:ba9df49e7c119052d8fe3097997da18734635d93fe01fa065f256d8356aec8f8`。独立 K3s release 升级到 revision 17；内层安装 Job Completed，安装器实际 imageID 与 digest 一致，新的 release 标记存在。Admission 实际参数为 `-rootfs-only=true`，内层 Pod 的 FS 请求经 server-side dry-run 被拒绝；清除 `SYSRUNC_ROOTFS_ONLY` 环境变量后，已安装的 OCI prep 仍通过 release 标记明确拒绝 FS bundle。生效配置仍包含 `restrict_oom_score_adj = true`。

升级使外层 K3s Pod 受控重建，内层配置安装又使其应用容器重启一次；最终外层恢复 `2/2 Ready`，PID 1 为 `Seccomp: 2`，`/proc/cpuinfo` 仍为 `sysruncfs` 挂载。保留原内层 rootfs PVC，先缩容到 0 并等待旧 Pod 删除，再恢复到 1；新 Pod UID 与旧 UID 不同，PVC UID、原 `/root/marker` 内容均不变，最终 `2/2 Ready`、两个容器重启数均为 0，继续观察 35 秒无异常重启。源码定向 Go 测试、36 项部署 Bats、两套 Chart strict lint、host/nested 参数渲染和 `git diff --check` 通过。本次未升级共享宿主的 Sysrunc 服务。
