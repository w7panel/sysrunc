# 默认 runc handler 下的 Oowy systemd 镜像验收

在**外层宿主集群**分别验收 `registry.cdn.w7.cc/oowy/systemd:ubuntu-22.04` 和 `registry.cdn.w7.cc/oowy/systemd:rockylinux-10`。Pod 不设置 `runtimeClassName`，须经过默认 CRI handler、Sysrunc OCI adapter 和未修改的上游 runc。每个镜像分别测试省略 `hostUsers`、设置 `hostUsers: false`，四项独立记录。旧 Pod Ready 或 `runtimeClassName: sysrunc` 的通过结果不能替代。

## 准备节点和一次性 Pod

218 使用宿主集群 kubeconfig 和 `server1`。记录 kubeconfig context、节点、adapter 二进制哈希、所选上游 runc 路径/哈希，以及已加载的 containerd 配置。可选 Helm 值为 `ociAdapter.defaultRuncSystemd: true`；`ociAdapter.upstreamRuntimePath` 指向现有 K3s runc。已加载的 `/var/lib/rancher/k3s/agent/etc/containerd/config.toml` 中，`runc.options.BinaryName` 应指向 `/usr/bin/sysrunc-oci-runtime`，相邻 `/usr/bin/sysrunc-oci-runtime.runtime` 文件应包含上游 runc 绝对路径。保持原业务 Deployment/PVC 不变。

每行矩阵新建一个具名一次性 Pod，设置 `restartPolicy: Always`、`nodeName: server1`、单个 `systemd` 容器、`imagePullPolicy: IfNotPresent` 和 `command: ["/sbin/init"]`。不设置 `runtimeClassName` 或 FS/rootfs 注解；`hostUsers` 严格按表设置。全新 Ubuntu 22.04 rootfs 可能缺 SSH host key；直接启动 `/sbin/init` 会使 `ssh.service` 报 `sshd: no hostkeys available`，`is-system-running` 为 `degraded`，即使 adapter 和 systemd target 正常。先记录直接启动结果，再在同一运行时/`hostUsers` 模式下新建具名 Pod，改用 `command: ["/bin/sh", "-ec", "ssh-keygen -A; exec /sbin/init"]`；要求 `running`、失败单元为零、`ssh.service` 活跃。镜像缺 host key 不能归因为运行时故障。

| Pod 后缀 | 镜像 | `hostUsers` |
| --- | --- | --- |
| `ubuntu-no-userns` | `registry.cdn.w7.cc/oowy/systemd:ubuntu-22.04` | 省略 |
| `rockylinux-no-userns` | `registry.cdn.w7.cc/oowy/systemd:rockylinux-10` | 省略 |
| `ubuntu-userns` | `registry.cdn.w7.cc/oowy/systemd:ubuntu-22.04` | `false` |
| `rockylinux-userns` | `registry.cdn.w7.cc/oowy/systemd:rockylinux-10` | `false` |

省略字段的 Ubuntu Pod 示例：

```yaml
apiVersion: v1
kind: Pod
metadata:
  name: oowy-ubuntu-default-runc-no-userns-218
  namespace: default
spec:
  nodeName: server1
  restartPolicy: Always
  enableServiceLinks: false
  containers:
    - name: systemd
      image: registry.cdn.w7.cc/oowy/systemd:ubuntu-22.04
      imagePullPolicy: IfNotPresent
      command: ["/sbin/init"]
```

Rocky Linux 需改名称和镜像；另两个 Pod 在 `spec` 下增加 `hostUsers: false`。测试名称不能与业务资源重复。四个基线 Pod 通过后，每个镜像再用一个一次性 Pod 检查 Oowy 业务 Deployment 的入口：将直接 init 改为 Deployment 的 `/bin/sh`、`-ec`、cloud-init 准备脚本，结尾执行 `/sbin/init`。使用 `hostUsers: false`，省略 `runtimeClassName`，重复下方 systemd/CRI 断言。此项覆盖直接 init 探针无法发现的命令识别问题；不修改业务 Deployment。

```yaml
command:
  - /bin/sh
  - -ec
  - |-
    config_file=/etc/cloud/cloud.cfg.d/99-zpk.cfg
    if [ -n "${CLOUD_INIT_CONFIG:-}" ]; then
      mkdir -p /etc/cloud/cloud.cfg.d
      printf 's\n' "$CLOUD_INIT_CONFIG" > "$config_file"
    else
      rm -f "$config_file"
    fi
    exec /sbin/init
```

## 逐项检查

Pod Ready 后对**每个**存活容器运行：

```sh
kubectl -n default get pod "$POD" -o jsonpath='{.metadata.uid}{" "}{.spec.runtimeClassName}{" "}{.spec.hostUsers}{" "}{.status.containerStatuses[0].restartCount}{" "}{.status.containerStatuses[0].state.running.startedAt}{"\n"}'
kubectl -n default exec "$POD" -- sh -ec '
  test "$(ps -p 1 -o comm=)" = systemd
  test "$(stat -fc %T /sys/fs/cgroup)" = cgroup2fs
  test -w /sys/fs/cgroup/init.scope/cgroup.procs
  test "$(systemctl is-active basic.target)" = active
  test "$(systemctl is-active multi-user.target)" = active
  cat /proc/self/uid_map
'
```

省略 `hostUsers` 时，`/proc/self/uid_map` 应为宿主映射 `0 0 4294967295`；`hostUsers: false` 要求非恒等映射。断言失败时检查 `kubectl describe pod` 和容器日志。用节点 `crictl pods --name "$POD" -o json` 将 Kubernetes UID 与当前 CRI sandbox UID 对照，要求该 sandbox 的 `runtimeHandler: ""`。空 `runtimeClassName` 本身不足以证明运行时；Pod 创建后再次核对已加载的 `runc.options.BinaryName` 和 `.runtime` 文件。

若 Pod 早于 handler 配置变化，用 `crictl inspectp SANDBOX_ID` 检查其 sandbox：`info.runtimeOptions.binary_name` 必须指向 OCI adapter，`info.snapshotter` 符合测试路径。containerd 保留创建 sandbox 时的选项；当前默认 handler 配置不会追溯改变旧 Pod。检查新配置时只重建具名一次性 Pod。

记录重启数和 `startedAt`，等待至少 30 秒，再检查 Ready、重启数、启动时间、PID 1、cgroup 和 systemd target。只有身份和重启数不变且断言全部通过才算通过；短暂 Ready 随后 systemd 失败不算通过。四行分别报告，包括 Pending、StartError、拉取失败及事件。这些 Pod 未请求 rootfs 层，不能证明 rootfs 持久性或 FS 挂载。

## 两种镜像的 CPU/内存视图

资源虚拟化在验收范围内时，每个镜像和外层运行时另建启用 FS 的 Pod，明确设置 CPU/内存上限，例如 2 CPU、3Gi；记录当前 CRI handler、Pod UID、`sysruncfs` 挂载及已安装 FS 哈希。保留无上限 Pod 作对照。核对 `/proc/cpuinfo` processor 条目、`/proc/stat` 各 CPU 行、`/sys/devices/system/cpu/online` 和 `/proc/meminfo` 的 `MemTotal` 是否与有效 cgroup `cpu.max`、`memory.max` 一致；无限额 Pod 与节点容量比较。

运行短时间、有上限的 CPU 负载，对照 `cpu.stat usage_usec` 与 `/proc/stat` busy ticks 增量；创建并删除临时内存文件，对照 `memory.current` 与 `/proc/meminfo` `MemFree`。将 `btime` 与 `/proc/uptime` 对照，确认负载期间 `procs_running` 上升、结束后回落。删除负载和文件。仅在共享节点 FS 重启已获授权且受控时，重启后复查相同文件。

单独报告 `/proc/stat` 的 `processes`、`nproc` 和 `/proc/self/status` 的 `Cpus_allowed_list`。`processes` 是累计 fork 数，当前任务数不能替代；`nproc` 和 `Cpus_allowed_list` 反映调度器 affinity，CPU 时间配额本身不限制 affinity。`/proc/cpuinfo` 和 `/proc/meminfo` 符合限额，不代表所有 CPU/进程视图都已虚拟化。

## 带注解业务 Pod 的 FS/rootfs 后续检查

添加 rootfs/PVC 前，先建无 RuntimeClass、无 PVC、省略 `hostUsers` 的一次性 nginx Pod，设置 `sysrunc.io/fs: "true"` 和 `sysrunc.io/seccomp-profile: "true"`，以便单独检查 TAPD seccompProfile webhook 路径。API server 服务端 dry-run 必须向容器注入 `Localhost/sysrunc-fs.json`；现有 `RuntimeDefault` seccomp profile 必须作为冲突拒绝。真实 Pod 要求当前 CRI `runtimeHandler` 为空、adapter `binary_name` 正确、`Seccomp: 2`、真实 `sysruncfs` 挂载、虚拟 sysctl 可读、HTTP 正常且 Ready 稳定 30 秒。检查宿主生成的 `/var/lib/kubelet/seccomp/sysrunc-fs.json`：listener 固定为 `/run/sysrunc/sysfs-seccomp.sock`，包含七个 notify syscall。再用 `hostUsers: false` 重复。结束后删除该无 PVC Pod。

验证 Rocky Linux 模板的 `sysrunc.io/fs` 和 `sysrunc.io/rootfs-rw-layer` 时，启用 `ociAdapter.defaultRuncRootfs: true`、`ociAdapter.defaultRuncSystemd`、`snapshotter.enabled`、`admission.enabled`。新建的默认 handler Pod 会经 Sysrunc snapshotter；此可选路径与 systemd 基线分开测，并监控其他新默认 Pod。使用专用 PVC 和相同注解，增加 `sysrunc.io/seccomp-profile: "true"`。`local-path` StorageClass 采用 `WaitForFirstConsumer` 绑定时，用 `nodeSelector: {kubernetes.io/hostname: server1}` 选择节点；固定 `nodeName` 会绕过调度，可能使 PVC Pending。重建 Pod 时保留 PVC。

每个镜像使用不同 PVC/rootfs 路径。可建 `oowy-ubuntu-rootfs-218`、`oowy-rockylinux-rootfs-218` 两个 `ReadWriteOnce` `local-path` claim，再分别套用下方模板。Ubuntu 设置 `IMAGE_NAME=ubuntu`、`IMAGE_TAG=ubuntu-22.04`；Rocky 设置 `IMAGE_NAME=rockylinux`、`IMAGE_TAG=rockylinux-10`；`PVC_NAME` 对应该镜像 claim。`rootfs-rw-layer` 是 YAML 字符串编码的 JSON 数组，其中 `volumeName` 必须与 Pod volume 一致。

```yaml
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: PVC_NAME
  namespace: default
spec:
  accessModes: [ReadWriteOnce]
  storageClassName: local-path
  resources:
    requests:
      storage: 1Gi
```

```yaml
apiVersion: v1
kind: Pod
metadata:
  name: oowy-IMAGE_NAME-rootfs-default-runc-218
  namespace: default
  annotations:
    sysrunc.io/fs: "true"
    sysrunc.io/seccomp-profile: "true"
    sysrunc.io/rootfs-rw-layer: '[{"name":"systemd","volumeName":"system-rootfs","path":"system-rootfs/oowy-IMAGE_NAME-default-runc-218/system","persistentSpecialMounts":true}]'
spec:
  nodeSelector:
    kubernetes.io/hostname: server1
  restartPolicy: Always
  hostUsers: false
  volumes:
    - name: system-rootfs
      persistentVolumeClaim:
        claimName: PVC_NAME
  containers:
    - name: systemd
      image: registry.cdn.w7.cc/oowy/systemd:IMAGE_TAG
      imagePullPolicy: IfNotPresent
      command: ["/sbin/init"]
```

Ubuntu 把直接 init 命令替换为上方 cloud-init shell 命令。验证 Deployment 环境时还要设置 `IMAGE_VERSION`、`PVC_NAME`（Ubuntu `22.04`，Rocky `10`）。Rocky 先测直接 init 模板，再用其 Deployment 的 cloud-init shell 命令重复。应用容器名必须与 rootfs 注解中的 `name` 一致；不要将 Deployment 的 UID、resourceVersion、status 复制进测试 Pod。

原 Ubuntu 模板使用 `sysbox/rootfs-rw-layer`；迁移到默认 runc 时改为 `sysrunc.io/rootfs-rw-layer`。218 上旧注解在省略 `runtimeClassName` 时会被现有 Sysbox webhook 拒绝，服务端 dry-run 已证实。测试迁移模板时使用一次性 Pod，保持原业务 Deployment 不变。

Admission webhook 必须注入 `sysrunc-rootfs` 和应用容器的 `securityContext.seccompProfile: {type: Localhost, localhostProfile: sysrunc-fs.json}`，且 `runtimeClassName` 仍为空。已加载默认 `runc` handler 的 `pod_annotations` 应转发 `sysrunc.io/rootfs-rw-layer`、`sysrunc.io/rootfs-specialmounts`、`sysrunc.io/fs`、`sysrunc.io/ticker`。核对当前 CRI sandbox 的空 `runtimeHandler`、应用内真实 `sysruncfs` 挂载、seccomp 模式 2、虚拟 `/proc` 或 `/proc/sys` 读取，以及前述 systemd 检查。在 `/root` 写唯一标记，只删除并以相同 PVC 重建具名 Pod；新 UID 中必须看到标记。初次 `sysrunc sidecar oci spec unavailable` 仅在应用重试且最终 Ready 时可接受；一直 `StartError` 算失败。

若 admission 构建把 `sysrunc-rootfs` 排在最前，还需检查 `.spec.containers` 顺序、新 UID 对应事件和应用初始重启数。sidecar 应先于应用创建；首次 spec 错误即使后续恢复，也需作为回归调查。rootfs 注解条目只能指向普通应用容器。init container 比普通 sidecar 更早启动，不是有效目标；`sysrunc-rootfs` 是保留名称，条目不得以此为目标并被静默替换。

每次重建记录旧/新 Kubernetes UID，确认不同。在应用内检查 `grep '^Seccomp:' /proc/self/status`、`grep 'sysruncfs' /proc/self/mountinfo` 和 `/proc/sys/kernel/hostname` 读取。向 `/root` 写其他内容前先检查标记。再次要求 Ready 稳定、PID 1 为 systemd、cgroup2、`basic.target`/`multi-user.target` 活跃、用户命名空间映射符合预期、CRI sandbox handler 为空。记录所有重试与事件；反复出现 `openat2: resource temporarily unavailable` 即使最后成功，也属于可靠性问题。

启用 snapshotter 后还要建一个无注解的默认 handler Pod。其投射的 ServiceAccount volume 应在 systemd 等 init 重新挂载 `/run` 前，从 `/var/run/secrets/kubernetes.io/serviceaccount` 可读。常见镜像中 `/var/run` 链接到 `/run`，OCI prep 可能把挂载目的地设置为 `/run/secrets/kubernetes.io/serviceaccount`；同时检查实时挂载与原路径。两种 Oowy systemd 镜像启动时重新挂载 `/run`，新旧测试 Pod 都会隐藏该卷；不能把 systemd 启动后的 token 可见性作为通过标准。若 runc 报 `securejoin.OpenInRoot ... openat2 ... resource temporarily unavailable`，记录镜像 `/var/run` 链接和 OCI 挂载目的地；在 FUSE rootfs 上解析该链接曾复现此错误。

## 218 源码构建历史结果（2026-12-11）

218 的源码构建曾通过上述两种镜像与两种 `hostUsers` 模式的默认 runc 基线。该日期的结果属于单节点历史记录，不替代当前安装制品的验收；详细 Pod 身份和日志见 `RUNTIME_AGNOSTIC_VALIDATION.md`。

## Deployment 系统盘验收

验证控制器路径时，每个镜像建一个具名、单副本测试 Deployment。顶层 annotations 设置 `sysrunc.io/rootfs-disk-size: 1Gi`、`sysrunc.io/rootfs-disk-storage: local-path` 和唯一的 `sysrunc.io/rootfs-disk-volume` claim 名；Pod template 设置 `sysrunc.io/fs: "true"`、`sysrunc.io/seccomp-profile: "true"`。设置 `hostUsers: false`、指向 `server1` 的 `nodeSelector`、匹配的 Oowy 镜像及上方 cloud-init shell 入口；省略 `runtimeClassName`。服务端 dry-run 应保持该字段缺失，为应用生成 rootfs 条目且不创建 PVC。实际 Deployment 应仅创建并绑定其具名 PVC；Pod webhook 应注入排在第一位的 `sysrunc-rootfs` sidecar 和应用 localhost seccomp profile。`kubectl.kubernetes.io/default-container` 应为应用名；验证省略 `-c` 的 `kubectl exec` 进入应用，pause sidecar 没有 shell。

每种镜像要求 2/2 Ready、应用重启数零、PID 1 为 systemd、cgroup2 可写、`basic.target`/`multi-user.target` 活跃、`Seccomp: 2`、真实 `sysruncfs` 挂载及非恒等 UID map。当前 Pod UID 必须与 CRI sandbox 一致，`runtimeHandler` 为空、`binary_name=/usr/bin/sysrunc-oci-runtime`，且使用 Sysrunc snapshotter。在 `/root` 写唯一标记，观察至少 30 秒 Ready 与启动时间不变，再只删除具名测试 Pod；要求 Deployment 新 Pod UID、保留标记及全部运行时/工作负载检查再次通过。保留两个专用 PVC 供检查。

若要求在这些 rootfs 支持的 systemd Pod 内测试 Docker，在各专用测试工作负载内安装 daemon，使用自身数据目录。要求 `docker.service` 活跃、存在本地 `dockerd` PID、client/server 版本均可取、子容器 `docker run` 成功。Docker 29 默认 overlayfs image store 可能启动 daemon，但在外层 FUSE rootfs 上挂载子容器失败；此时用独立数据目录测试 `vfs` 并明确报告配置。本地导入 shell 镜像可区分嵌套运行时失败与 registry 访问失败。若关闭 bridge/iptables 测试，使用 `--network none`，并将网络记为未测。要求联网时，在保留独立 `vfs` 数据目录和 legacy image store 的同时启用 Docker 默认 bridge；重启前验证 daemon 配置。四种镜像/`hostUsers` 组合均要求子容器经 `docker0` 有默认路由、经集群 DNS 成功解析，以及外部 TCP 连接得到 HTTP 状态行。例如本地导入的 BusyBox 执行 `busybox ip route`、`busybox nslookup example.com`，本地 Bash 镜像通过 `/dev/tcp/archive.ubuntu.com/80` 发送最小 HTTP 请求。记录实际状态码；403/404 证明请求到达 HTTP server，但不证明目标内容可取。子容器失败时，从外层 Pod 对同一目的地做对照。registry 拉取和子容器联网分别测试，之后复查 Docker 服务、Pod Ready 与重启数。

218 的 Oowy Docker 验收还需从**每个工作负载自己的 Docker daemon** 拉取 `ccr.ccs.tencentyun.com/afan-public/nginx:latest`。记录 registry digest，在默认 bridge 上以具名子容器运行并设置 `-p 18080:80`；要求 `docker ps` 显示运行中及 `18080->80/tcp`，`curl` 子容器 80 端口返回 HTTP 200。外层镜像有 `curl` 时，分别请求子容器 bridge IP 的 80 端口和外层 Pod 的 `127.0.0.1:18080`；否则对外层 Pod 的 18080 端口临时 `kubectl port-forward`，本地 `curl`。记录具体路径。两个镜像各在省略/设置 `hostUsers:false` 时重复，并检查 2/2 Ready、重启数不变；结束后停止临时转发。

比较 Docker 子容器 OCI 运行时时，在**测试工作负载的** `/etc/docker/daemon.json` 注册备用运行时，验证配置，再只重启该工作负载的 Docker 服务。用 `docker run --runtime crun` 运行相同 CCR nginx 镜像，使用不同名称和发布端口。`docker inspect` 必须显示 `HostConfig.Runtime=crun`；记录 crun 路径、版本、哈希，重复子容器直接端口和发布端口的 `curl`。Docker 子容器使用 crun 不证明外层 Kubernetes Pod 使用 crun；后者需要专用 CRI handler 与当前 sandbox 身份。旧运行时兼容性失败须与网络或 Sysrunc FS 失败分开记录。

两个镜像还要在省略 `hostUsers` 时完整重测 Deployment/rootfs 路径，使用**新的** Deployment 名和 PVC，不复用 `hostUsers:false` Deployment 已挂载的 claim。服务端 dry-run 与真实 Pod 均须保持 `hostUsers`、`runtimeClassName` 缺失。重复 CRI、seccomp、FUSE、systemd、CPU、UID map、标记、Pod 重建和稳定性检查；UID map 必须是 `0 0 4294967295`。验收报告分别列出四种 Deployment 模式及其 PVC。

对两个镜像（包括 Pod 重建后）按时间区间测 CPU：至少 20 秒记录应用 cgroup 的 `cpu.stat usage_usec` 和 PID 1 `/proc/1/stat` CPU ticks 增量。Ubuntu 还记录 `systemd-resolved` ticks；Rocky 记录最忙的 systemd 服务进程。Pod Ready 时仍可能占满一个 CPU 核。CPU 接近一核时，检查进程 epoll FD 注册、所引用 FUSE 文件，以及该进程 mount namespace 中的 `/proc/PID/mountinfo`。`epoll_wait -> fuse_file_poll` 热点与断开的 `/proc/sys/kernel/hostname` 同时出现，是 TAPD `1162789787001016458` 在 218 发现的回归。FS daemon 重启后验证专用 Pod 的 FUSE 路径仍可读。业务 Pod 依赖共享 FS daemon 时，不要仅为此检查重启它；可用隔离真实 FUSE abort 测试 poll 行为，受控发布前将共享 daemon 重启检查记为未运行。

## 218 安装与回归历史结果

2026-12-11 的宿主 `server1` 上，两种镜像在省略 `hostUsers` 和设置 `hostUsers:false` 时，四个基线 Pod 均稳定 Ready 30 秒以上，零重启，CRI sandbox handler 为空。业务 cloud-init 入口的两个补充 Pod 也通过。默认 handler 的 `BinaryName` 指向 `/usr/bin/sysrunc-oci-runtime`，相邻文件选择 K3s runc。这是已安装源码构建，不是已发布 Chart/镜像验收。

同日默认 handler 转发四项 Sysrunc 注解并启用 Sysrunc snapshotter 后，无 RuntimeClass 的 FS/seccomp nginx Pod 通过 profile 注入、`Seccomp: 2`、真实 FUSE、虚拟 hostname 和 HTTP 检查。两种 Oowy 镜像的 `hostUsers:false` 专用 PVC rootfs Pod 在保留标记的情况下以新 UID 重建成功；首次 sidecar spec 错误经应用重试后恢复。Rocky 的一次启动还出现 `openat2: resource temporarily unavailable`，应保留为可靠性观察。

2026-12-14，本地导入的安装器镜像 `docker.io/library/sysrunc-runtime-agnostic:it-218-20261214` 用于 218 installer DaemonSet 与 admission Deployment；**未推送发布**。两种 rootfs Pod 使用原 PVC 重建，均在一次首次 sidecar spec 错误后达到 2/2 Ready，标记、systemd、cgroup2、seccomp、FUSE 和非恒等 UID map 通过。无注解 nginx Pod 走空 handler 和 adapter/Sysrunc snapshotter，ServiceAccount 投射卷可读。另建四个全新直接 init Pod，均保持 Ready 30 秒以上、零重启；两种省略 `hostUsers` 的 UID map 为恒等映射，两种 `false` 为非恒等映射。

同次测试中，无 userns/rootfs 的 TAPD seccomp webhook dry-run 注入 `Localhost/sysrunc-fs.json`，对已有 `RuntimeDefault` 报冲突。宿主生成的 profile 包含固定 listener 和 `mount`、`umount2`、`sysinfo`、`openat`、`openat2`、`statx`、`getdents64` 七项 notify syscall；真实 nginx Pod 的 seccomp、FUSE 和 HTTP 通过。Rocky 专用 rootfs Pod 改用业务 cloud-init 入口后，保留 PVC 标记并通过稳定性检查。

随后仅更新本地 admission 镜像，使 `sysrunc-rootfs` 排在应用前面。两个专用 Pod 使用原 PVC 重建后，首次应用启动即达到 2/2 Ready、零重启，且无 sidecar spec 错误。另一次本地构建修复了保留名校验：将 `sysrunc-rootfs` 当作 rootfs 条目目标的请求会被拒绝，普通请求仍注入 sidecar。两次镜像都未发布；Helm release 中仍可能是先前镜像值，之后升级前须核对。完整镜像 ID、二进制哈希、Pod UID、标记和时间见 `RUNTIME_AGNOSTIC_VALIDATION.md`。

## `/proc` CPU 与内存验收

判断虚拟化前，每个 Oowy 镜像先创建已知 CPU/内存限额的具名 FS Pod。218 的一次性探针设置 `hostUsers: false`、`sysrunc.io/fs: "true"`、`sysrunc.io/seccomp-profile: "true"` 和 2 CPU、3 GiB 限额。默认 runc handler 与需要时的 `sysrunc-crun` 分开检查。要求 `/proc/cpuinfo`、`/proc/meminfo`、`/proc/stat` 均有 `sysruncfs` 挂载；两个 `processor` 条目、两条编号 `cpu` 行、`MemTotal: 3145728 kB`、`cpu.max=200000 100000`、`memory.max=3221225472`。记录 Pod UID、容器启动时间和重启数。`getconf _NPROCESSORS_ONLN`、`free -m` 可辅助核对。`nproc` 可能返回宿主 affinity 集合（218 为 72），因为 CPU quota 本身不会缩小 `sched_getaffinity`；与虚拟 `/proc` 结果分开报告。

FS 恢复在测试范围内时，正常重启 `sysrunc-fs` 后，在不重建 Pod 的情况下复查原有 Pod 的这些文件。还要检查有独立 mount namespace 的 systemd 服务进程，例如 `systemd-resolved`；其 `/proc`、`/sys` 上层可能是共享挂载且包含嵌套 FUSE。应用 namespace 与服务 namespace 都要可读，Pod UID 和应用启动时间不变，且没有持续的 `FUSE recovery incomplete` 错误。保持业务 Deployment 不动。
