# 内层仅 rootfs 验收

## 必须满足的条件

- 外层 K3s 显式开启 `sysrunc.io/fs=true`，保留外层用户命名空间隔离；内层测试 Deployment 只设置 `sysrunc.io/rootfs-rw-layer`，默认省略 `hostUsers`，不设置 FS 或旧 seccomp 注解。
- 内层 containerd 对应 CRI runtime 插件的生效配置包含 `restrict_oom_score_adj = true`。这是内层运行时配置，不修改宿主全局 OOM 参数或外层安装配置。仅检查模板不算通过。
- 内层节点 Ready，普通 Pod 和 rootfs Pod 能创建 sandbox；rootfs 应用及 sidecar 均 Ready。rootfs 不得自动赋予系统容器 capabilities 或开启本层 FS。
- 在应用 `/root` 写唯一标记，记录 Pod UID 与 PVC UID。缩容到 0，等待旧 Pod 完全退出，再恢复到 1；必须读回同一标记，Pod UID 改变而 PVC UID 保持不变。
- 重建后至少观察 30 秒，全部容器保持 Ready，无异常重启。首次 sidecar 尚未就绪错误只有在重试后恢复并完成上述读写时才能忽略。
- 内层仅 rootfs 可以继承外层 `/proc` 虚拟视图；这不代表本层资源视图隔离通过。内层再次开启 FS 的 listener 限制单独记录。

## 2026-12-25 CKM 实例现场验证

原外层仅启用 rootfs，K3s 因 iptables 权限不足及 `/dev/kmsg` 缺失退出。显式开启外层 FS 后 API 恢复，但内层 sandbox 报 `failed to update /proc/self/oom_score_adj: Permission denied`。外层进程继承的 OOM 分数为 999；在内层模板增加 `restrict_oom_score_adj = true` 并主动重启内层 K3s 后，普通 Pod、CoreDNS、面板和 admission 恢复。

内层原测试模板同时带 FS 及旧 seccomp 注解，本次移除这两项，并修正遗留的命令转义错误；保留原 rootfs PVC。实际 Pod 只有 rootfs 注解，`hostUsers` 未设置，应用 `CapEff=00000000a80425fb`、`Seccomp=2`。在应用 `/root` 写入唯一标记，按先停后启顺序重建后，新 Pod UID、原 PVC UID、原标记内容核对通过；两个容器均 Ready，观察超过 30 秒，重启数为 0。外层 K3s 两个容器 Ready，内层节点 Ready。

本记录是既有 CKM 实例的现场配置验证，内层仍使用原有安装版本，不能替代本次源码改动发布后的安装升级验收。源码已将该项加入内层配置生成及 agent 生效检查，并覆盖 containerd 配置版本 2、3、4；宿主生成路径保留原值或原先缺省状态。尚未发布包含本次修改的新镜像。原始配置、UID 和日志保存在仓库外。
