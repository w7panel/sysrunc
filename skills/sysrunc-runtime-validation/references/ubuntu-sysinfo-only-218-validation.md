# 218 Ubuntu systemd Pod 的 sysinfo-only 对照

2026-12-30 在 218 `server1` 临时创建 Ubuntu 22.04 systemd FS Pod，显式设置 `sysrunc.io/seccomp-scenario=sysinfo-only`、`hostUsers:false`、1 CPU / 1 GiB 限额。不使用 PVC；现场清单保存在仓库外。原有独立 K3s release 未改动。

- 临时 Pod Ready，`systemctl is-system-running` 为 `running`；30 秒后仍 Ready，重启数为 0。真实 OCI `config.json` 的 `SCMP_ACT_NOTIFY` 仅有 `sysinfo`；基础 `/proc`、`/sys` 挂载类型分别为 `proc`、`sysfs`。
- 初始挂载点存在 14 个 `sysruncfs` FUSE 子挂载。`/proc/meminfo` 的 `MemTotal` 为 `1048576 kB`，`/sys/devices/system/cpu/online` 为 `0`，cgroup `memory.max` 为 `1073741824`。`free -b` 的 Mem total 为 `1073741824 B`。这些初始视图与资源限制一致。
- 在容器内新建并卸载 1 MiB 的 `tmpfs` 挂载，文件读写成功；systemd 持续运行。
- 在容器内新挂载 `proc` 到临时路径后，该路径没有 FUSE 子挂载，`meminfo` 的 `MemTotal` 为宿主的 `63457628 kB`；原 `/proc/meminfo` 仍为 `1048576 kB`。
- 新挂载 `sysfs` 到临时路径后，该路径的 CPU `online` 为宿主的 `0-71`；原 `/sys/devices/system/cpu/online` 仍为 `0`。两个临时挂载均卸载成功，没有残留。

结论：此 Ubuntu systemd Pod 在 `sysinfo-only` 下能启动，初始 FUSE 视图及普通 `tmpfs` 挂载正常；但容器运行后新建 `proc`、`sysfs` 挂载不会自动获得 FUSE 子视图，可能暴露宿主资源读数。不能将本次结果视为 Ubuntu 系统容器可普遍关闭 `mount`、`umount2` 通知的验收。临时 Pod 已删除；原独立 K3s Pod 仍 `3/3 Ready`、重启数均为 0，默认策略及 PVC 未改动。原始命令输出保存在仓库外。
