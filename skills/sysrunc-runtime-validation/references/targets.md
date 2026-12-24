# L0 与 L1 测试目标

明确目标名称和 kubeconfig。以下检查应按实际安装的 containerd 版本和部署方式调整；先查看已加载配置，不要假设路径或 handler 名称。

| 目标 | Kubernetes、CRI 命令执行位置 | 必查身份 |
| --- | --- | --- |
| 宿主集群上的 L0 CKM Server Pod | 对具名 CKM Pod 使用 `kubectl --kubeconfig "$L0_KUBECONFIG"`；宿主 CRI 查看节点或安装器日志 | CKM Pod UID 与对应 sandbox handler、`hostUsers:false`、已加载的 containerd `BinaryName`、已安装 wrapper 和 `.runtime` 文件（或环境变量选择）、上游二进制及哈希、CKM 内 FS 和 snapshotter 行为 |
| L1 CKM K3s | 从明确指定的 L0 CKM Server Pod 执行 `/bin/kubectl --kubeconfig /etc/rancher/k3s/k3s.yaml` 和 `/bin/crictl --runtime-endpoint unix:///run/k3s/containerd/containerd.sock` | 外层 Server Pod 的 `hostUsers:false`、RuntimeClass 和 `/dev/fuse`；内层 handler 的 `BinaryName`、所选上游二进制、FS/snapshotter socket、当前应用 sandbox handler |

Chart 的 `ociAdapter.upstreamRuntimePath` 只显式选择默认 handler 的上游二进制；留空时继承该 handler 的 `options.BinaryName`，其他兼容 OCI handler 各自继承配置。源配置未设置 `BinaryName` 时按目标 containerd 进程的 PATH 解析 runc。宿主和内层都不假设固定路径，也不自动回退到镜像携带的 runc。安装保留 `default_runtime_name`，将兼容 handler 的已加载 CRI `BinaryName` 指向各自的 `sysrunc-oci-runtime-*` 副本，再读取相邻 `.runtime` 文件。记录每个上游二进制的版本和 SHA256。L1 Pod 要核对当前 CRI sandbox UID、handler 与 Pod UID；直接检查加载的 `BinaryName`，不只看 RuntimeClass 名称。

执行 L0/L1 检查前，用明确名称、namespace 和测试 CKM 确定 L0 Server Pod。嵌套系统测试要求外层 `hostUsers:false`；普通内层 agent、admission 和应用 Pod 不继承这个要求。检查当前 L1 工作负载 UID 对应的 sandbox；`crictl pods` 可能仍列出旧 sandbox。不能用另一个 L0 Pod 代替 CKM systemd 或 Docker 工作负载证据。

通过 `w7panel-ckm` 的 `Ckm` CR 新建 CKM 时，先检查生成的 Server Deployment，再评估 K3s。当前控制器只对字面值 `sysrunc` RuntimeClass 添加 `sysrunc.io/rootfs-rw-layer`。若控制器不支持 `sysrunc-crun`，K3s rootfs 不可写，无法据此得到外层 crun 结果。保留新 CKM 的 system PVC，并在重建 Server Pod 前后记录其 UID 和内层 K3s 节点状态。

安装或切换运行时后，检查已加载的 containerd 配置和当前 Pod sandbox。Helm 渲染值或暂存二进制不能证明 containerd 已加载。查看 FS daemon 的注册、挂载活动，并在新工作负载内读取真实 FUSE 文件。rootfs/PVC 用例记录 claim、storage class、重建前后 Pod UID 和持久标记；不能通过删除 claim 让重试通过。

218 上，`k3s crictl pods` 有时把 sandbox 列为 `SANDBOX_READY`，但 `crictl inspectp` 对同一 ID 返回 NotFound；默认 runc 和 `sysrunc-crun` 都出现过，不能据此认定是 Sysrunc 特有故障。先核对 sandbox ID 未变且 Pod UID 匹配，再用 `k3s ctr -n k8s.io containers info` 检查该 ID。其 `Runtime.Options` 含实际 adapter `BinaryName`；将其与已加载 handler 配置和相邻 `.runtime` 文件对照。单独记录 CRI 检查失败，不能只凭 RuntimeClass 标签判断运行时。`crictl inspect` 需要容器 ID；传入 sandbox ID 返回 NotFound，不表示 sandbox 已退出。

比较**外层 Kubernetes crun** 时，配置专用 CRI handler 和 RuntimeClass，保留默认 runc handler 和原 Pod 的选择。直接 `crun` handler 验证该二进制的 Kubernetes 兼容性；`sysrunc-crun` handler 将 `BinaryName` 指向独立的 Sysrunc OCI adapter 副本，相邻 `.runtime` 文件指向 crun，用于验证 FS adapter。核对两者都在已加载 CRI 配置中，并检查每个新 Pod 的当前 sandbox：Pod UID、`runtimeHandler`、`binary_name` 和 snapshotter 均须符合预期。FS Pod 还要有真实 `sysruncfs` 挂载、seccomp 模式 2 和成功的虚拟文件读取。systemd、Docker 工作负载分别检查；Docker 内的 crun 子容器不能证明外层 Kubernetes sandbox 使用 crun。若测试 handler 通过节点本地 containerd drop-in 配置，记录该配置和必要的 K3s reload，并标明这不是 Chart 管理的安装。

在 218 直接对比 youki 前，先运行 `youki features`，再尝试创建 `hostUsers:false` Pod。官方 youki v0.8.0 的 GNU 和 musl 构建均报告 `linux.mountExtensions.idmap.enabled=false`；v0.8.0 源码及上游 main 的 `e3559c7` 提交均拒绝 ID 映射挂载。因此，218 的 K3s/containerd handler 会在创建 sandbox 前拒绝 `hostUsers:false`。单独测试省略 `hostUsers` 的情形，并将用户命名空间情形记录为不支持。不要修改报告的 OCI features 绕过此检查，运行时随后仍会拒绝所需 ID 映射挂载。

Oowy Ubuntu 22.04 镜像下，直接以 `/sbin/init` 启动的新 crun Pod 可能 Ready，但 `systemctl is-system-running=degraded`：缺少 `/etc/ssh/ssh_host_*`，导致 `ssh.service` 的 `sshd -t` 预检失败。这属于镜像启动准备问题，不能判为 crun 或 Sysrunc FS 故障。用 `command: ["/bin/sh", "-ec", "ssh-keygen -A; exec /sbin/init"]` 重建具名测试 Pod；新 UID 必须满足 systemd 为 `running`、`ssh.service` 活跃、失败单元为零。省略 `hostUsers` 和设置 `hostUsers: false` 两种模式都使用相同启动准备。默认 runc 下的相同行为见 [Oowy 验收](oowy-default-runc.md)。

L1 还要验证 FS 状态通道本身：若安装版本支持，运行 `sysrunc-oci-prep --check-fs`。`sysfs.sock` 能监听不代表路径连到 FS；RPC 返回 `unknown service` 时，对照 Unix `SO_PEERCRED` PID 和 `sysfs.pid`。还需检查 snapshotter socket 路径存在且 RPC 有响应。rootfs 工作负载依赖 FS 和 snapshotter 时，先收集 socket 路径、listener inode、peer PID 和 daemon 日志，再恢复，不要破坏仍运行的进程。

仓库的 `RUNTIME_AGNOSTIC_VALIDATION.md` 记录上游 runc/crun 的源码级 FUSE/CRI 证据，不能替代 L0/L1 已安装节点检查。
