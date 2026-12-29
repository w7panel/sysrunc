# 218 外层 FS 负载对照

2026-12-29 在 218 的同一宿主 `server1`，以 `sysrunc-fs` 进程 CPU tick 和恢复指标 socket 的 seccomp 通知计数，连续采样 10 秒窗口。隔离 CKM `k3k-sysrunc-overlaycmp/ckm-overlay-20261228` 与独立 Chart `default/sysrunc-view-k3s` 均保留原 PVC，内层 snapshotter 使用 `overlayfs`。本记录只描述该测试节点和当时工作负载。

## 原因与处置

- 外层 FS 仍会收到内层 K3s/containerd 的 seccomp 通知。普通模式包含 `openat`、`openat2`、`getdents64` 等高频调用；内层 view-only 模式关闭自身 listener，无法撤销外层过滤器。`native` 解包曾带来更高峰值；换成 `overlayfs` 后仍有持续通知。
- 候选 `sysrunc.io/seccomp-scenario=mount-sysinfo` 保留外层 `mount`、`umount2`、`sysinfo` 通知，普通文件调用交还内核。外层 FUSE 视图、rootfs、挂载代理继续工作。内层 view-only 拒绝该注解。
- CKM 用 CR 注解 `w7.cc/sysrunc-seccomp-scenario=mount-sysinfo` 持久控制外层 Deployment；独立 Chart 用 `systemContainer.seccompScenario=mount-sysinfo`。此模式为显式选择，其他工作负载仍按普通策略运行。

## 同条件窗口

两种外层 K3s 同时运行；仅切换隔离 CKM 的场景，独立 Chart 一直保持 `mount-sysinfo`。每次重建后的首个高活动窗口不计入稳定区间。

| CKM 场景 | CPU tick / 10 秒 | 通知 / 10 秒 |
| --- | ---: | ---: |
| `mount-sysinfo`，切换前 | 195、244、147 | 4504、6649、4618 |
| `normal`，稳定窗口 | 326、260 | 11592、11034 |
| `mount-sysinfo`，回切稳定窗口 | 220、135 | 5168、4134 |
| `mount-sysinfo`，控制器升级后 | 125、189 | 4592、6277 |
| `mount-sysinfo`，CSI 传播修复与同 PVC 重建后 | 167、198 | 5332、4751 |

通知量在本次回切中约降到普通模式的一半。窗口有内层活动波动，不能据此推断所有业务的固定 CPU 降幅。恢复指标显示 `notification_rejected_total=0`，采样时 `waiting=0`、`in_flight=0`。

## 功能检查

- 宿主候选镜像为 `ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:v0.1.13-mount-sysinfo-20261229-1`，digest `sha256:70c9a86971948b75c63e1397da7c0da9c192ae8f349260738e353bd02710bc8a`。安装器完成，更新前恢复预检为 24 个 checkpoint 容器、`problems=[]`。
- CKM 外层 Pod `2/2 Ready`，内层 cert-manager CSI `3/3 Running`；外层 K3s 容器真实 OCI `config.json` 的 listener 为 `/run/sysrunc/sysfs-seccomp.sock`，`SCMP_ACT_NOTIFY` 仅有 `mount`、`umount2`、`sysinfo`。控制器镜像 `ccr.ccs.tencentyun.com/afan-public/w7panel-ckm:218-fs-light-20261229-2`，digest `sha256:38c92c3ced8828c7164532385ab3e8e8079df2bb8773da8314681eb5ebf74eb8`。从 Deployment 模板改写场景注解后，控制器根据 CR 自动恢复，并添加所有权标记。
- 独立 Chart 外层 Pod `3/3 Ready`，内层 CSI 从 `1/3 CreateContainerError` 恢复为 `3/3 Running`。Chart 为 `/tmp/cert-manager-csi-driver` 增加 special mount 后，实际 mountinfo 显示 `shared`；临时 CSI 证书卷 Pod Ready，读到非空 `tls.crt` 与 `tls.key`，探针已删除，原 PVC 保留。
- 两个外层 K3s Pod 均可读取 `/proc/sys/kernel/hostname`、`/sys/fs/cgroup/cgroup.controllers`，rootfs 所需目录仍可访问。独立 Chart 的外层 `sysrunc.io/rootfs-rw-layer` 与 `sysrunc.io/seccomp-scenario` 已由 Helm values 持久记录。

## CSI 挂载传播回归与修复

首次加入 CSI special mount 后，外层容器内 `/tmp/cert-manager-csi-driver` 虽为 shared，宿主 PVC bind 挂载下也出现了 CSI `inmemfs` 子挂载，导致旧 Pod 删除时 kubelet 对原 PVC 挂载点报 `Resource busy`。这是 FS 对自定义 special path 直接设置 `MS_SHARED`、未先脱离宿主 peer group 的问题。修复后所有 special mount 先设为 `MS_SLAVE`，仅 kubelet 和需双向传播的自定义路径再设为 `MS_SHARED`。挂载命名空间测试覆盖 kubelet 与 `/tmp/cert-manager-csi-driver`：容器内 peer 能看到子挂载，宿主 PVC 看不到。

宿主更新至 `ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:v0.1.13-mount-sysinfo-20261229-2`，digest `sha256:e67f43143168c49e7f87db1fa09d1881201f2438c83fdf1bfcf6800ddefda045`。更新前检查宿主及两个内层 checkpoint：`31` 个宿主容器、`problems=[]`；安装器输出 `Done.`，宿主与镜像中的 `sysrunc-fs` 哈希一致。两个旧 Pod 的容器全部退出后，只对确认属于测试 PVC 的两层 CSI tmpfs 残留执行普通 `umount`；随后 kubelet 成功卸载 PVC bind，旧 Pod 删除。同一 PVC 启动的新 Pod `3/3 Ready`、内层 CSI `3/3 Running`；容器的 CSI special mount 为 `shared` 且有 `master`，内层 `inmemfs` 可见，宿主 PVC 路径不再出现该子挂载。

再次将独立 Deployment 缩容至 0 时，kubelet 无需人工干预便删除 Pod 和 PVC bind；恢复至 1 后原 PVC UID 保持不变，新 Pod `3/3 Ready`、CSI `3/3 Running`，宿主仍无 CSI 子挂载。临时证书卷探针再次读到非空 `tls.crt` 和 `tls.key` 后已删除。

## 待扩大验证

本次对照是单节点隔离实例和短窗口；更长时间及其他内层工作负载的性能仍需持续观测。既有存活 Pod 不会因安装器更新自动切换场景，需逐个选择并重建后验证。
