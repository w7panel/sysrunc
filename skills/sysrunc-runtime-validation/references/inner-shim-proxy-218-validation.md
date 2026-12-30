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
