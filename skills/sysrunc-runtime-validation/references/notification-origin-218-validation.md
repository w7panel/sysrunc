# 218 的 seccomp 通知来源识别

2026-12-30 在唯一保留的 FS 隔离实例 `default/sysrunc-view-k3s` 上，识别外层 listener 收到的通知是否由内层 Pod 发起。原始进程、cgroup、OCI、指标快照保存在仓库外。

- 通知携带调用者的宿主 PID，listener 只关联外层容器 ID；内层 Pod 继承外层过滤器，因此不能凭 listener 的容器 ID 判定来源。现场内层 Pod 进程的宿主 cgroup 位于外层容器 scope 下的 `kubepods/<QoS>/pod<UID>/<container>`，且 PID namespace 与外层 init 不同。
- 新增 opt-in `installer.seccompOriginMetrics=true`。开启时，`sysrunc-fs` 按调用者 PID 读取宿主 cgroup；符合上述内层 Pod 路径的通知计入 `inner_pod`，其余以 PID namespace 区分 `outer`、`nested_other`，读取失败计入 `unknown`。恢复指标 socket 暴露 `sysrunc_fs_seccomp_notification_origin_total{origin=...}`。默认关闭此项逐次读取，不改变 syscall 响应。当前识别适用于 218 内层 K3s 的 cgroup v2 / cgroupfs 路径；其他 cgroup 布局需单独验证，不能把 `nested_other` 直接当作外层 Pod。
- 项目 Makefile 和 Dockerfile 构建镜像。原 CCR 仓库达到 100 个 tag 上限，故推送至独立实验仓库 `ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc-experiment:v0.1.13-sysinfo-origin-20261230-1`，远端 digest `sha256:dd7fc1d6e0f237b6fb0606d452898e94134f5322eb70aa296a923e4dfff45d7e`。更新前宿主及内层恢复预检：4 个 checkpoint 容器、422 个 mount namespace、`problems=[]`。
- 宿主 Helm revision 168 安装器输出 `Done.`，imageID 与远端 digest 一致；FS、broker、snapshotter active。外层 release 仍为 revision 17，Pod `3/3 Ready`，真实 OCI `SCMP_ACT_NOTIFY` 仍仅有 `sysinfo`。
- 内层 Pod 连续执行 100 次 `free` 的采样区间，`inner_pod` 从 110 增至 214（+104），`outer` 从 112478 增至 112484（+6）。外层 K3s 连续执行 100 次 `free` 的区间，`outer` 从 112869 增至 113030（+161），`inner_pod` 保持 234。计数含并发背景调用；这两个受控区间分别证明内外来源落入预期类别。
- 最终三个连续 10 秒窗口的 `sysrunc-fs` CPU 为 75、30、31 tick，通知为 403、339、343 次；拒绝增量、等待数和处理中数量均为 0。内层视图仍有 14 个 FUSE 子挂载，虚拟内存和 CPU 文件可读，原 rootfs 标记可读。
- `go test ./internal/seccomp ./cmd/sysrunc-fs`、32 项部署 Bats、两种 Chart render 与 `git diff --check` 通过。

## 2026-12-30：内层 `free` 的原生 `sysinfo` 对照

在同一内层 Pod 中，`/bin/free` 与 `/bin/busybox free` 运行同一个 BusyBox v1.36.1 二进制及其 `free` applet。当前外层规则仍通知 `sysinfo`；处理器只为进程名 `free` 虚拟化该调用，因此第二种调用走原生内核 `sysinfo` 响应。此对照不修改隔离 release 或默认策略，也不等同于实际撤除外层 seccomp 规则。

| 内层 Pod 内存限制 | `/bin/free -b` 的 Mem total | `/bin/busybox free -b` 的 Mem total | `/proc/meminfo` 的 MemTotal |
| --- | ---: | ---: | ---: |
| 512 MiB | 536870912 B | 64980611072 B | 524288 kB |
| 1 GiB | 1073741824 B | 64980611072 B | 1048576 kB |

宿主节点报告 `63457628Ki`，换算为 `64980611072` 字节，与两次原生 `sysinfo` 读数一致。原生调用时 BusyBox `free` 的 `available` 列仍分别约为 512 MiB、1 GiB，说明它混合使用了内层 FUSE `/proc/meminfo`；不能只凭这一列判断 `sysinfo` 已虚拟化。内存限额仍由 cgroup 执行。原始命令输出保存在仓库外。
