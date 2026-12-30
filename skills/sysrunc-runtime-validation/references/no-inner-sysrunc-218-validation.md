# 218 未安装内层 Sysrunc 的 K3s 对照

2026-12-30 在 218 `server1` 临时启动一套独立 K3s Pod，外层启用 `sysrunc.io/fs=true` 和 `sysrunc.io/seccomp-scenario=sysinfo-only`、`hostUsers:false`，内层不安装 Sysrunc，不启用内层 FS 或 rootfs。测试使用独立的临时 K3s 数据目录与网络 CIDR；原有 `default/sysrunc-view-k3s` release 和 PVC 未改动。清单及原始命令输出保存在仓库外。

- 临时外层 Pod Ready，内层 K3s 节点 Ready，内层 512 MiB / 1 CPU BusyBox Pod Ready。内层不存在 `sysrunc-inner` 安装目录和 FS socket，也没有内层 Sysrunc 组件。内层应用的真实 OCI `config.json` 无 listener、无 `SCMP_ACT_NOTIFY` 规则，基础 `/proc`、`/sys` 分别为 `proc`、`sysfs`；外层真实 OCI 只通知 `sysinfo`。
- 内层应用的 cgroup `memory.max=536870912`，但 `/proc/meminfo` 的 `MemTotal=63457628 kB`，`/sys/devices/system/cpu/online=0-71`，没有 `/proc/meminfo` FUSE 子挂载。这些文件显示宿主资源，而非内层 Pod 限额。
- 同一应用的 BusyBox `free -b` 总量为 `536870912 B`，因为内层进程继承外层 `sysinfo` 通知，外层按其 cgroup 虚拟化总量；其余列混入宿主 `/proc` 数据，`used` 出现无符号下溢。执行 `/bin/busybox free -b` 走未虚拟化的内核 `sysinfo` 响应，总量为宿主的 `64980611072 B`。
- 现场 Docker Hub pause 镜像拉取超时；仅在临时 K3s 的 containerd 中从可访问镜像仓库拉取并加本地标签后，内层 Pod 成功创建。没有修改原有 K3s 的镜像配置。

结论：内层 K3s 和普通 Pod 能在不安装内层 Sysrunc 的情况下运行，内存 cgroup 限制仍生效；但内层 Pod 没有独立 `/proc`、`/sys` FUSE 视图。外层 `sysinfo` 通知只覆盖 `sysinfo()` 调用，不能代替内层文件视图；`free` 的总量单独正确不足以判定视图正确。测试后先删除内层应用，再删除临时外层 K3s Pod；原有隔离 K3s release、PVC 和默认策略保持不变。

## 已安装内层 Sysrunc 的现场对照

同日直接读取原有 `default/sysrunc-view-k3s` 内层两个 `sysrunc.io/fs=true` 应用。内层 `sysrunc-installer` 正在运行，两个应用均 Ready。重启计数各为 19，属于本次只读采样之前的累计值，本次没有重建应用。

| 应用限额 | `/proc/meminfo` 的 `MemTotal` | `/sys/devices/system/cpu/online` 与 `present` | cgroup `memory.max` / `cpu.max` | BusyBox `free -b` 总量 |
| --- | ---: | --- | --- | ---: |
| 512 MiB / 1 CPU | 524288 kB | `0` / `0` | `536870912` / `100000 100000` | 536870912 B |
| 1 GiB / 2 CPU | 1048576 kB | `0-1` / `0-1` | `1073741824` / `200000 100000` | 1073741824 B |

两应用的 `/proc/meminfo`、`/sys/devices/system/cpu/online` 和 `present` 都在真实 mountinfo 中显示 `fuse sysruncfs`，各有 14 个 FUSE 子挂载。原外层 K3s Pod 仍 `3/3 Ready`，容器重启计数均为 0。此对照证明当前内层 Sysrunc 为两个不同限额的应用提供了独立文件视图；`/sys` 的结论限定于本次检查的 CPU 文件与挂载路径，不扩展为全部 sysfs 节点。
