# gVisor（`runsc`）验收

在目标节点使用专用、一次性外层 Kubernetes Pod。先记录 `runsc --version`、绝对路径、SHA256、已加载的 containerd 运行时配置和 snapshotter。缺少 `runsc` 时记为未运行；只在获准的测试集群安装。

先检查 `containerd-shim-runsc-v1`，再配置 `runtime_type = "io.containerd.runsc.v1"` 的专用直接 handler。通用 runc v2 shim 不一定能启动 runsc；218 的早期测试在网络命名空间设置阶段失败。先验证直接 runsc Pod，再建立 adapter handler。当前由 FS 管理的 OCI adapter 通过 runc v2 shim 调用；在证实 shim 集成前，`sysrunc-runsc` handler 仅用于兼容性探索。直接 handler 成功后，再建立单独的 adapter handler：`BinaryName` 指向 `sysrunc-oci-runtime` 的副本，相邻 `.runtime` 文件指向 `runsc`。核对每个新 Pod 的 UID 和当前 CRI sandbox handler。测试可写 rootfs 时，adapter 用例还必须使用 Sysrunc snapshotter 与 FS 注解。分别查看 `sysrunc-oci-prep` 日志和 OCI 运行时错误。

对每个 handler，分别用 Oowy Ubuntu 22.04、Rocky Linux 10 测试省略 `hostUsers` 和设置 `hostUsers: false`，使用不同的 Pod 和 PVC 名称。按 [Oowy 验收](oowy-default-runc.md)检查 systemd、Docker、网络、`/proc` CPU/内存和 rootfs 持久化。adapter 用例还要求真实 `sysruncfs` 挂载和虚拟文件读取。gVisor 可能虚拟化或拒绝宿主 FUSE、seccomp notification、cgroup 或用户命名空间；失败时记录准确的 Pod event 和运行时日志。直接 runsc Pod 成功不能证明 FS 可用。

不要替换集群默认 runc handler。收集证据后只删除专用 gVisor 测试 handler，保留测试 PVC 供检查。

## 218 首次测试（2026-12-16）

宿主原本没有 `runsc` 或 runsc shim。测试节点安装了静态 Debian runsc 0.0~20240729.0（SHA256：`ce52e04038baa76d6069afae5fc1bee60c153bbf0276f2c3c25506553526f38f`）。直接和 adapter handler 均配置在 `io.containerd.runc.v2` 下；这是兼容性探针，并非正确的 gVisor shim 安装。直接 `hostUsers:false` Pod 在创建 sandbox 前被 CRI 拒绝，原因是 handler 声称不支持用户命名空间。省略 `hostUsers` 时，直接和 adapter Pod 都在 runsc 启动阶段报 `cannot run with network enabled in root network namespace`。Admission 拒绝 adapter RuntimeClass 上的 `sysrunc.io/fs: "true"`，因此没有测试启用 FS 的 runsc Pod。gVisor 的 systemd、Docker、联网和 `/proc` 验收均未通过。测试 Pod、RuntimeClass、drop-in、二进制和失败的 sandbox 已清理，K3s 已重启；节点和原验收 Pod 恢复 Ready。

## 218 新版 runsc 与 shim 测试（2026-12-16）

已校验的 gVisor `release-20261207.4` x86_64 包（SHA256：`bbec3ad65c71044ef77c5af01a6e963c8800ef9f3898c7310e59353f39c02959`）包含 `runsc`、`containerd-shim-runsc-v1` 和所需的 `gvisor-bin/` 辅助程序。测试时必须安装完整包；只装 runsc 和 shim 会因缺少 `gvisor_sentry` 而无法启动 sandbox。K3s 1.37.1/containerd 2.3.4 下，专用 `io.containerd.runsc.v1` handler 在 `crictl info` 中报告 `user_namespaces: true`。因此，早期的功能声明拒绝来自 2024 版 runsc 和通用 shim。

新版 `hostUsers:false` BusyBox Pod 通过 kubelet 的 handler 检查，但 runsc 创建 sandbox 时失败：`gofer: error setting namespace of type user and path .../pinned-namespaces/user: invalid argument`。gVisor 上游 [#13303](https://github.com/gvisor/gvisor/issues/13303) 和尚未合并的修复 [#14996](https://github.com/gvisor/gvisor/pull/14996) 描述了相同的 CRI Pod 用户命名空间问题。修复方案让 gofer 在宿主用户命名空间准备 bind mount：gofer 无法加入固定的 Pod 用户命名空间，而新建的映射命名空间无法访问宿主拥有的挂载源。PR 还处理 sandbox 用户命名空间准备，并拒绝 Pod 用户命名空间与 runsc host network 模式的组合。截至 2026-12-16，PR 仍未合并。`user_namespaces: true` 不算通过；须在包含修复的 gVisor 构建中启动 Pod 并检查 UID map。

2026-12-18 再查 GitHub API：[#14996](https://github.com/gvisor/gvisor/pull/14996) 仍为 `open`、`merged=false`，head 为 `c168e3e5ab444d270483802136723b135b17fe9d`；当时最新正式 release 为 `release-20261214.0`（2026-12-16 发布）。该 release 不包含尚未合并的 PR 修复，不能仅因版本更新就宣布 `hostUsers:false` 已可用。下一轮只在取得包含该修复的构建后重复具名 BusyBox sandbox 与 UID map 验证，再进行 Oowy systemd/Docker 验收。

省略 `hostUsers` 时，直接 runsc handler 可启动 BusyBox Pod。默认 sandbox 网络无法访问集群 DNS，同节点默认 runc BusyBox 却能解析相同域名。第二个 runsc handler 配置 `[runsc_config] network = "host"` 后，Pod 仍有自己的 CNI IP，可解析 `kubernetes.default.svc.cluster.local`；向外部 CCR 发起 HTTPS 请求到达 registry 并返回 HTTP 401。该选项在 Pod 网络命名空间内选择 gVisor 的宿主网络栈，不等于 Kubernetes `hostNetwork: true`。

使用该网络栈 handler、省略 `hostUsers` 时，还测试了直接 runsc 下的 Oowy Ubuntu 22.04 和 Rocky 10。Ubuntu PID 1 为 `systemd`，但 `systemctl is-system-running` 返回 `offline`，且缺少 `/run/systemd/system`；集群 DNS 可解析，`/proc` 报告设定的 2 CPU、3 GiB。Rocky 容器退出码为 255，进入 `CrashLoopBackOff`，没有应用日志。两种镜像都没有通过 systemd、Docker 或 FS 验收。保留准确失败事件，并将直接 runsc 结果与尚未测试的 FS adapter 路径分开记录。
