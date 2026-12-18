# FUSE I/O 优化评估

关联 TAPD：[评估 io_uring 与缓存优化](https://www.tapd.cn/tapd_fe/62789787/story/detail/1162789787001016445)。本记录区分 2026-12-15 的初始基线和 2026-12-18 的后续修复；只在证据覆盖的路径下给出结论。

## 初始基线（2026-12-15）

218 测试节点 `server1` 使用 Linux `7.0.0-48-generic` 和 K3s containerd `2.3.4-k3s1`。无 PVC 的具名 Pod `default/sysrunc-fuse-io-baseline-1215`（UID `45ba81ca-2c06-4479-9c94-0edd16db7e41`）使用 `runtimeClassName: sysrunc`、`sysrunc.io/fs=true` 和 nginx 镜像 digest `sha256:29cf9892ca1103e0b8c97db86f819fac1d9457b176bc77dd4f18ed2da4dd159f`；未设置 `sysrunc.io/seccomp-profile` 注解。Pod Ready，`ostype`、`hostname`、`meminfo` 均可读，`/proc/sys` 最后一层挂载为 `fuse sysruncfs`。另一个 FS Pod 读到自己的 hostname 和相同的 `ostype`，证明这两个值的视图属性不同。测试后已删除该 Pod。

使用[静态探针](skills/sysrunc-runtime-validation/scripts/fuse-open-read.c)分别对每个路径执行 100 次 `open/close` 和 `open/read-to-EOF/close`；下表是当时第二段顺序采样的均值与 p95，单位为 ms：

| 路径 | 仅 open 均值 / p95 | open 加 read 均值 / p95 | 视图属性 |
| --- | ---: | ---: | --- |
| `/proc/sys/kernel/ostype` | 0.096 / 0.138 | 0.085 / 0.137 | 静态、只读 |
| `/proc/sys/kernel/hostname` | 20.852 / 24.081 | 21.732 / 26.969 | UTS namespace 相关、可写 |
| `/proc/meminfo` | 1.541 / 2.582 | 1.831 / 2.776 | 动态、cgroup 相关 |
| `/proc/uptime` | 0.851 / 1.163 | 0.811 / 1.058 | 动态 |
| `/etc/hostname` | 0.099 / 0.138 | 0.092 / 0.120 | 普通文件对照 |

这些是应用端到端延迟，不是 FUSE 请求数或 daemon CPU。两种操作在不同时间顺序采样，均值之差不能直接当作 FUSE `read` 耗时。初测曾遇到旧 Oowy Pod 的原生 proc 覆盖 `/proc/sys`、另一旧挂载返回 `ENOTCONN`；这些样本不在表中。

## 已解决的 hostname 路径（2026-12-18）

源码追踪显示 hostname 的虚拟 open 会生成快照，旧实现通过 nsenter agent 读取目标 UTS 值。实验分支改为锁定 OS 线程，进入请求进程的 UTS namespace，以 `uname` 读取 hostname/domainname，再恢复原 namespace；失败时仍回退原路径。218 上验证了 `hostUsers:false`、实时改名和不同 Pod 的视图。首版发现 bind mount 覆盖 `/proc/sys/kernel/hostname` 时，seccomp 虚拟 open 仍返回 UTS 值；当前实现逐次核对目标进程 mountinfo，覆盖存在时交回内核解析。修复后的 bind mount 读到覆盖文件内容。

同一 UID、重启数为 0 的具名 FS Pod，在 Helm revision 96→97→98 的修复版、旧版、修复版 A/B/A 对照中，hostname open 每段 100 次的均值依次为 `0.598/0.700`、`18.551/18.702`、`0.613/0.703` ms；`ostype` 对照为 `0.085`、`0.070`、`0.075` ms。最终 revision 98 的 35 个原有 FS Pod 未变化，broker FD Store 为 80。完整镜像 digest、哈希、Pod 身份和测试限制见 [218 验收记录](RUNTIME_AGNOSTIC_VALIDATION.md)。这组结果支持 hostname 路径改善；未单独量化 daemon CPU 收益。

## 缓存与传输判断

| 选项 | 当前证据 | 判断 |
| --- | --- | --- |
| FUSE `passthrough_fh` | 内置 Bazil 代码的最大协议版本为 7.33；内核 passthrough 需要 7.40、扩展 init 响应、backing-file 注册以及 `FOPEN_PASSTHROUGH`。虚拟 `/proc`、`/sys` 值也没有通用、稳定的后端文件描述符。 | 暂无可安全启用的通用资源。若要试验，先在隔离环境升级协议，再逐个证明视图、权限、写入与恢复语义。 |
| 内核页缓存 | `fs/fuse/file.go` 对文件 open 设置 `OpenDirectIO`。hostname、meminfo、uptime 的值会变化，不能无条件持久缓存；静态 `ostype` 的读取已接近普通文件对照。 | 当前基线不支持改动默认缓存策略。若发现某个静态文件有可观的读取成本，应做路径级试验，并检查重复读取、`pread`、部分读取、写保护、namespace 隔离和 daemon 恢复。 |
| 批量 I/O / `io_uring` | 当前 Bazil `/dev/fuse` 请求循环没有 FUSE `io_uring` 传输；`AsyncRead`、readahead 与 `MaxBackground` 不是该传输。只看节点内核版本，也不能证明内核和用户态 ABI 已协商该能力。 | 先采集具体负载的 FUSE 请求数、排队延迟及 daemon CPU，再检查双方 ABI，并在隔离原型中对照；没有足够证据直接改写共享传输。 |

## 当前镜像复测（2026-12-18）

在 Helm revision 98 上新建无 PVC、`hostUsers:false`、1 CPU/256 MiB 的 `default/sysrunc-fuse-io-current-218`（UID `66c9dd80-b02b-4d3b-9c8a-42375d42020a`）。`/proc/meminfo`、`/proc/uptime` 均为真实 `sysruncfs` 挂载，PID 1 为 `Seccomp: 2`，容器读到 `cpu.max=100000 100000`、`memory.max=268435456`，虚拟 `MemTotal=262144 kB`。同一静态探针在这只 Pod 中顺序测得：

| 路径 | 仅 open 均值 / p95 | open 加 read 均值 / p95 |
| --- | ---: | ---: |
| `/proc/meminfo` | 1.225 / 1.894 ms | 1.425 / 1.864 ms |
| `/proc/uptime` | 0.961 / 1.898 ms | 1.079 / 2.055 ms |
| `/proc/sys/kernel/hostname` | 0.610 / 0.778 ms | 未测 |
| `/etc/hostname` | 0.053 / 0.067 ms | 未测 |

每项为独立的 100 次顺序样本；不能跨行相减来估算 FUSE `read` 成本，也不能把应用延迟直接归因于 daemon CPU。测试 Pod 已删除，原有 35 个 FS Pod 的 UID、Ready、重启数与之前逐项一致，broker FD Store 为 80。当前 meminfo 和 uptime 的应用端延迟仍高于 hostname；下一步应在相同负载下测 FS daemon CPU、请求数和 worker 阶段耗时，再决定是否存在值得优化的具体路径。
