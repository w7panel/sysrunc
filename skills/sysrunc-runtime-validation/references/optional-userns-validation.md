# FS 可选用户命名空间验收

## 版本与范围

- 验收日期：2026-12-25。
- 源码提交：`bd1de94`，实验分支 `experiment/runtime-agnostic-fs`。
- 镜像：`ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:it-optional-userns-20261225`。
- digest：`sha256:675f80d4eaa4a2c821035756cc453fe8cd996849d1ac60961ecf67719b55b015`。
- `sysrunc.io/fs=true` 开启 FS 与系统容器权限；`hostUsers` 可省略或显式设为 true/false。没有用户命名空间时，不具备该层 UID/GID 映射隔离。rootfs 持久化继续独立配置。

## 宿主验收

升级前检查 52 个 checkpoint 与 52 个已知挂载一致，`problems=[]`，broker FD Store 为 52。安装器输出 `Done.` 并 Ready，实际 imageID 与发布 digest 一致；宿主 FS、OCI adapter、OCI prep 的 SHA256 与构建产物一致，四项服务 active。containerd 配置未变，本次未重启宿主 K3s。

原有 20 组具名工作负载通过路由和资源视图检查。观察到三个升级前已处于 CrashLoopBackOff 的非验收工作负载继续重试，不能把整个集群描述为零重启或全部健康。

新增六组 Deployment，每组仅启用 FS，不启用 rootfs 持久化：

| 系统 | RuntimeClass | hostUsers | FS / systemd | Docker 与端口 |
| --- | --- | --- | --- | --- |
| Ubuntu 22.04 | 省略 | 省略 | 通过 | 独立数据卷下通过 |
| Ubuntu 22.04 | runc | true | 通过 | 独立数据卷下通过 |
| Ubuntu 22.04 | crun | false | 通过 | 独立数据卷下通过 |
| Rocky Linux 10 | 省略 | 省略 | 通过 | 独立数据卷下通过 |
| Rocky Linux 10 | runc | true | 通过 | 独立数据卷下通过 |
| Rocky Linux 10 | crun | false | 通过 | 独立数据卷下通过 |

检查了真实 `sysruncfs` 挂载、2 CPU / 2Gi 内存视图、PID 1 与 exec 的 `Seccomp: 2`、systemd running、由 systemd 启动的 Docker、CCR nginx 镜像 pull、无网络子容器 run、bridge DNS/HTTP/HTTPS，以及从宿主访问 Pod IP 的 80 端口。最终 OCI 和固定路由记录表明：仅 false 场景存在用户命名空间，应用使用私有 cgroup namespace，包含 `CAP_SYS_ADMIN` 且不包含 `CAP_SYS_RAWIO`，上游运行时与原类名一致。六组稳定观察期间 UID 不变、Ready，重启数不增加。

准入测试确认三种 hostUsers 配置均接受，继续拒绝 privileged、hostNetwork、旧 system-container 注解、内部注解与伪造路由；普通 crun Pod 保留原有选择。

### Docker 存储边界

Ubuntu 初次测试没有为 Docker 数据配置独立卷。Docker 29.1.3 的 containerd overlayfs snapshotter 在外层 overlay 上发生 `invalid argument`：无用户命名空间的两组在 run 时失败，crun + userns 组在镜像解包时失败。systemd、Docker 服务和 FS 视图正常不代表 Docker 子容器已经通过。

显式给 `/var/lib/docker` 与 `/var/lib/containerd` 挂载磁盘型 `emptyDir`，确认底层为 ext4 后，六组通过完整 Docker 测试。该结果依赖显式数据卷，不能据此宣称任意外层 overlay 上嵌套 Docker 都可直接运行。`emptyDir` 不提供 Pod 删除后的数据持久化；需要持久化时使用合适的 PVC 或独立配置 rootfs。

### 原有持久化回归

六组 Ubuntu/Rocky × default/runc/crun 的 FS + rootfs 工作负载，以及两组 rootfs-only 工作负载，按先缩容为 0、等旧 Pod 退出、再恢复副本的顺序重建。保留原 PVC，新 UID 读回应用标记；六组 Docker 读回原子容器标记，缓存镜像以 `--pull=never` 运行成功，宿主 HTTP 访问成功，35 秒稳定检查通过。rootfs-only 分别覆盖宿主用户与用户命名空间，不因 rootfs 自动启用 FS 系统权限。

## 内层 K3s 验收

内层通过 Helm 管理升级到同一镜像 digest，installer 与 admission Ready，内层 FS 与 OCI prep 二进制哈希匹配构建产物。升级触发外层测试 Deployment 重建及内层 K3s 安装重启，属于主动操作。普通应用、投射卷、DNS、Service、PVC 和 rootfs-only 恢复正常；外层重建后原 PVC 与 rootfs 文件标记保留，35 秒稳定检查通过。

**内层本层 FS 未通过，不能报告 1 CPU / 512Mi 视图验收成功。**

移除内层 FS Deployment 的 `hostUsers:false` 后，准入接受且越过原来的 UID 映射越界错误，但 sandbox 在安装 seccomp filter 时返回 `device or resource busy`。外层进程已经继承一个 seccomp filter；最小独立探针仅安装返回 ALLOW 的 filter 并请求 `SECCOMP_FILTER_FLAG_NEW_LISTENER`，在宿主成功，在外层 K3s 容器内返回 `errno=16 (EBUSY)`，复现了继承现有 listener 后不能再次创建 listener 的内核限制。

该失败发生在本层 FS 挂载之前。内层 checkpoint 的 Containers 为空，FS 挂载目录为空；rootfs-only 的 `/proc/meminfo` 仍继承外层同一 FUSE 设备，显示外层 8Gi，不能把它当成内层资源虚拟化通过。本次没有移除外层 seccomp 保障来绕过限制。解决嵌套 FS 需要另行设计 listener 协调，不是取消 hostUsers 强制即可完成。

恢复预检脚本同时修正了 Go 空 slice 序列化为 `Containers:null` 时的处理；内层无会话预检得到 0 个 checkpoint、0 个挂载和 `problems=[]`。

## 已知限制

动态 K3s base 模板仍未实现，仍使用有效配置生成静态模板。dispatcher 的 `list` 明确不支持，checkpoint/restore 未完成验收；本次结果不扩大这些能力声明。
