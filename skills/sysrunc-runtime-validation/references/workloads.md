# Systemd 与 Docker 工作负载

在本次要求的 L0 或 L1 目标上检查。只要求 systemd 或 Docker 时，分别执行相应检查；若同一容器以 systemd 服务运行 Docker，两组断言都记录。选择已知包含所需二进制的镜像；存在 `docker` CLI 不代表 daemon 正在运行。

## Systemd

先按[系统容器安全约束](system-container-security.md)配置显式注解及权限；RBAC 开关开启时另需授权。此前仅凭 systemd 镜像、rootfs 或 `nested-system-container` 注解自动补权限的验收结果不适用于当前代码。先显式挂载 `/run` 和 `/run/lock` 内存卷，配置示例见安全约束文档。模板没有内置通用 Docker/K3s 权限集；必须按镜像和用途逐项声明并验证。

本 skill 提供[外层 Ubuntu fixture](../fixtures/systemd-ubuntu-26.yaml)和[检查脚本](../scripts/check-systemd.sh)。它创建同层 Pod，只能作为辅助对照，不能充当 L0 CKM 证据。fixture 使用 `registry.cdn.w7.cc/oowy/systemd:ubuntu-26.04`、默认 RuntimeClass（显式测试时设置 runc/crun）、`hostUsers:false`、Sysrunc FS 和专用 rootfs PVC。启动脚本生成 SSH host key；因 Pod 网络由 CNI 提供而 mask `netplan-configure.service`，随后执行 `/sbin/init`。OCI adapter 将 `/dev/kmsg` 映射至 `/dev/null` 时必须提供 `ReadKMsg=no`；测试清单应显式 drop `SYS_RAWIO`，让 systemd 跳过 debugfs、tracefs、configfs 挂载；adapter 不再改写 capabilities。按目标调整 namespace、镜像、storage class 和 rootfs 路径，不复用被占用的 PVC。启用 `sysrunc.io/system-container=true` 时，L0/L1 均必须显式设置 `hostUsers:false` ，RBAC 开关开启时还须通过授权；目标不支持该隔离方式时记录失败，不能用外层已有用户命名空间代替。普通 L1 FS/rootfs 应用可省略此字段，但不获得系统容器支持。若测试 L0 CKM 自身的 systemd，使用明确准备且运行 systemd 的 CKM Server 镜像，并核对具名 CKM Pod UID 与 CRI sandbox。

要求 Pod Ready、PID 1 为 `systemd`、`systemctl is-system-running=running`、失败单元为零、journald/SSH 活跃、`/sys/fs/cgroup` 为 cgroup2、委派的 `init.scope/cgroup.procs` 可写、`basic.target` 和 `multi-user.target` 活跃。记录应用容器重启数与 `startedAt`，稳定窗口内必须不变。需要 rootfs 层时，在专用 PVC 支持的路径写入标记，用同一 PVC 重建具名 Pod，并从新 UID 的 Pod 验证标记。

宿主 `hostUsers:false` 交互检查，对每种要求的镜像和运行时组合执行 `kubectl exec -it`。通过会话发送命令，容器内 `test -t 0`、`test -t 1` 必须通过，并读取 `stty size`；随后核对 Pod Ready、UID 和重启数不变。非交互式 `kubectl exec -- command` 不能覆盖 TTY 输入。每种要求的运行时至少选一个 `hostUsers:false` Pod，用 `python3 skills/sysrunc-runtime-validation/scripts/check-tty-resize.py --kubeconfig "$L0_KUBECONFIG" --pod POD --container CONTAINER` 测试真实 kubectl resize；同一会话调整前应报告 `24 80`，调整后为 `40 100`。结束后复查 Ready 和重启数。

FS 服务重启后排查所报 systemd CPU 100% 症状时，至少 10 秒采样 PID 1 与 `systemd-resolved` 的 CPU ticks，并读取应用 cgroup 的 `cpu.stat usage_usec`；同时记录 Pod UID 和进程 PID。旧的已打开描述符可能仍挂在断开的 FUSE 连接上，即使路径已恢复；此时 `systemd-resolved` 可能在 epoll 中忙等，而 PID 1 空闲。等待 FS 恢复扫描结束，在同一 Pod 重新读取虚拟文件。若具名一次性测试 Pod 中的旧 `systemd-resolved` 仍忙，只重启该服务，再在不重建 Pod 的情况下采样 CPU。保持业务工作负载不动，把残余忙进程作为待解决问题报告。Pod Ready 或路径已恢复，不能证明此前打开的描述符健康。


## Sysrunc 工作负载内的 Docker

使用具有**自身** `dockerd` 和可写数据目录的一次性系统容器。L0 CKM 证据要求 daemon 位于具名 CKM Server Pod；同层 Pod 只能对照。使用系统容器支持的 L1 Docker Pod 同样必须具备独立用户命名空间；无法创建时停止，不能降级为共享宿主用户空间。不要挂载 L0/L1 宿主 `/var/run/docker.sock`，否则实际测试的是宿主 daemon。确认 daemon 进程属于工作负载、`docker version` 同时返回 client/server、`docker info` 报告预期 root 目录和存储驱动。使用 systemd 时还要确认 `docker.service` 活跃；其他情况用工作负载预定的进程管理方式启动 `dockerd`。

用本地已有或可拉取的已知镜像执行 `docker run --rm`，验证输出和退出码。只有存储在测试范围内时才增加 bind 或 named volume 子容器。持久化测试在工作负载的 Docker 数据卷中写入唯一标记，以同一 PVC 重建外层 Pod，用新 UID 证明 daemon 与标记仍在。镜像拉取失败与嵌套运行时失败分开记录。

重建 Pod 后，Kubernetes Ready 可能早于 `docker.service` 启动。拉取镜像前分别检查 `systemctl is-enabled docker` 与 `systemctl is-active docker`。专用测试 rootfs 中服务被禁用时，先显式启动；只有测试第二次重建后的自动启动时才启用。外层 Pod 替换后，Docker 持久化数据中的子容器可能处于停止状态；显式重启具名子容器，等待 HTTP 端点后再查发布端口。`kubectl exec` 或测试 shell 中断后，在具名外层 Pod 内检查 `docker ps -a`：detached `docker run` 可能已成功，只是客户端退出中断。完成剩余检查后仅删除具名测试子容器，并确认其消失。

对 PVC 支持的 `/var/lib/docker`，还要在 Docker 子容器运行时删除 Pod。删除前检查外层容器的 `/var/lib/docker` 挂载传播及宿主 PVC 挂载树；删除后要求 kubelet 在无 `Resource busy`、无手工清理子挂载的情况下卸载 PVC。用同一 PVC 重建具名 Pod，要求新 UID、Docker 服务活跃、镜像与标记保留，显式重启子容器后可用。即使删除前子容器 HTTP 正常，宿主 PVC 的 `special/var/lib/docker` 下出现可见 overlay 挂载仍表明传播边界失败。

在**工作负载内**执行最小检查：

```sh
pidof dockerd
docker version --format '{{.Server.Version}}'
docker info --format '{{.DockerRootDir}} {{.Driver}}'
docker image inspect "$DOCKER_TEST_IMAGE"
docker run --rm "$DOCKER_TEST_IMAGE" sh -ec 'printf "nested-docker-ok\n"'
```

示例镜像须有 `/bin/sh`。`docker image inspect` 可区分镜像缺失和 daemon/子容器运行时失败；失败时收集 daemon 日志及 `docker run` 退出码。外层 crun 测试用 CCR nginx 子容器有 `getent hosts`、`curl`，但没有 `wget`；`wget: not found` 的退出码 127 是测试命令错误，不是网络失败。先确认子容器可用客户端，再运行 `docker exec <child> curl -fsS --max-time 10 -o /dev/null -w '%{http_code}' http://example.com/`，要求 HTTP 200；外层 Pod 发布的本地端口另行检查。

启用 FS 时，在测试 Docker 子容器前，必须先在**外层**工作负载确认真实 `sysruncfs` 挂载与虚拟文件读取。子容器 `docker run` 成功，不能单独证明 FS 注册、seccomp notification 或持久 rootfs 正常。

CKM 系统容器内运行 Docker 时，还要检查运行中的子容器：`/proc` 必须是 procfs 挂载，`/proc/cpuinfo` 可读，`/proc/self/mountinfo` 中具有预期 `sysruncfs` 子挂载。记录 `/proc` 所有者；继承用户命名空间时，若可选 post-mount chown 被拒绝，可能显示 `65534:65534`。以真实 proc 读取和子容器行为判断，并与 `hostUsers:false` 的默认 runc Pod 对照，再认定 Sysrunc 回归。若子容器 runc 报 `error mounting "proc" ... operation not permitted`，先检查内层 FS seccomp mount 结果，勿归因于 Docker 网络或镜像拉取。
