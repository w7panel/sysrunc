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

## meminfo 重复读取修复与 218 对照（2026-12-18）

218 上另建无 PVC、`hostUsers:false`、1 CPU/256 MiB 的 `default/sysrunc-fuse-cpu-probe-218`，确认 `/proc/meminfo` 与 `/proc/uptime` 是真实 `sysruncfs` 挂载、PID 1 `Seccomp: 2`，虚拟 `MemTotal=262144 kB`。旧版 Helm revision 98 的 `perf` 采样约有 1311 个样本、无丢样；约 41.46% 的样本栈包含 `ReadMemInfoForPID`，其中 `memoryStatValues` 和寻找有效 memory cgroup 的路径占有明显份额。这是共享 daemon 的采样，不能把比例当作此 Pod 的独占 CPU。

`readV2MemoryStatFrom` 和 `readV2MemoryUsageFrom` 原先先读取叶子文件作回退，找到最近的有界 memory cgroup 后又读取目标文件确认存在，返回路径后由调用者再次读取。现改为返回已读取的文件内容；有界叶子复用回退内容，有界父级只读一次目标文件，保持“最近有界 cgroup 优先，否则回退叶子”的选择规则。`go test ./fs/handler/implementations -count=1` 通过。

每段顺序执行 3000 次 open/read/close；记录同一宿主 `sysrunc-fs.service` cgroup 的 `cpu.stat` 增量，单位为 ms。旧版 revision 98 的两段 `meminfo` 为 6241/4975，`uptime` 为 7590/7711；新版 revision 99 的两段 `meminfo` 为 3429/3712，`uptime` 为 4943/5169。为缩小时间负载影响，重建同配置测试 Pod 后在同一 UID、零重启的 Pod 上先运行旧版 revision 100，再运行新版 revision 101：

| 路径 | 旧版 rev 100，FS CPU 增量 | 新版 rev 101，FS CPU 增量 | 旧版/新版探针均值 |
| --- | ---: | ---: | ---: |
| `/proc/meminfo` | 4277 / 5626 | 3823 / 4125 | 0.917 / 1.264 ms；0.784 / 0.815 ms |
| `/proc/uptime` | 5313 / 5316 | 4989 / 4419 | 0.852 / 0.936 ms；0.716 / 0.745 ms |

每段前后的 4 秒空闲窗口 CPU 增量也有变化；`uptime` 未改代码却同向下降。因此结果支持 `meminfo` 路径改善，不能精确归因或宣称固定百分比的 CPU 收益。当前改动没有缓存动态数据，`MemTotal` 仍为 262144 kB。测试镜像 `ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:it-218-meminfo-read-once-20261218` 的远端 digest 为 `sha256:85bab0b7a44c6d00ab34ceea90f9038ac8e1846cfe1229cee524395abec1bbae`；revision 101 的 installer `imageID` 一致、日志以 `Done.` 结束，宿主 FS 与本地构建 SHA-256 均为 `09b443d2f7f4102888a7682ad7253acb2028a2200debf41856cbdd9ce444b8c3`。测试 Pod 及临时采样文件已删除；最终 35 个 FS 注解 Pod 均 Ready，FS/broker 活跃，broker FD Store 回到 80。首次升级和测试 Pod 删除后，保存的 35 个原有 Pod UID、Ready、重启数逐项一致；往返升级后只复核了数量和 Ready，未再次逐项比对身份。

## 单核配额下的 uptime CPU 路径（2026-12-18）

在 218 新建无 PVC、`hostUsers:false`、1 CPU/256 MiB 的 `default/sysrunc-uptime-cpu-probe-218`。确认 `/proc/uptime` 是真实 `sysruncfs` 挂载、PID 1 `Seccomp: 2`、`cpu.max=100000 100000`，容器读取到随时间增长的 uptime。对旧版 revision 101 执行 10000 次读取时，宿主 `perf` 对 FS 主进程及三个 worker 采集 3037 个样本、无丢样；包含 `ReadUptimeForPID` 的调用栈约占 25.09%，`effectiveCPUCount` 为 17.21%，`cpuQuotaLimit` 为 11.93%，`hostCPUCount` 为 6.71%。这也是共享 daemon 的调用栈占比，不能当作此 Pod 独占 CPU。

有界 CPU 配额向上取整后为 1 时，有效 CPU 数不可能再被 cpuset 或宿主 CPU 数压低到小于 1。现在 `cpuQuotaLimit` 直接返回 1，`effectiveCPUCount` 跳过 cpuset 读取。其他配额和无配额的路径仍按原规则计算。`go test ./fs/handler/implementations -count=1` 通过；现有 2 CPU 的 Ubuntu systemd Pod 在新版仍读到 2 个虚拟 processor、`cpu.max=200000 100000`、可读的 uptime，`systemctl is-system-running` 为 `running`。

同一具名测试 Pod（UID `159092ba-e892-440d-b3eb-bb387bfede32`，零重启）在旧版 revision 101、新版 102、旧版 103、新版 104 之间往返；每阶段顺序执行两段 3000 次 `/proc/uptime` 读取，并以 3000 次 `/proc/sys/kernel/ostype` 作为对照。稳定窗口如下；每组两个数对应前后两段：

| 阶段 | uptime 均值 | uptime p50 | FS cgroup CPU 增量 |
| --- | ---: | ---: | ---: |
| 旧版 rev 101 | 1.018 / 1.067 ms | 0.917 / 0.944 ms | 8081 / 8560 ms |
| 新版 rev 102 | 0.430 / 0.472 ms | 0.401 / 0.441 ms | 2071 / 2218 ms |
| 旧版 rev 103 | 0.740 / 0.763 ms | 0.676 / 0.703 ms | 4336 / 5136 ms |
| 新版 rev 104 | 0.496 / 0.508 ms | 0.464 / 0.486 ms | 2378 / 1970 ms |

升级后的首个空闲窗口有 FS 恢复扫描带来的 15–17 秒 CPU 增量，表中 rev 103/104 使用等待恢复结束后重复采样的稳定窗口。`ostype` 对照均值为 0.075–0.105 ms，也存在小幅波动；共享 daemon 的 CPU 增量受其他 Pod 影响，不能声称固定收益百分比。往返对照与采样热点共同支持单核快捷路径降低了读取开销；动态 uptime 和 CPU 使用量没有缓存。

镜像 `ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:it-218-uptime-singlecpu-20261218` 已推送，远端 digest 为 `sha256:9bf6361fc9f4e8fd02877b4406eee9e91c80855cf84a033aa9fca22bfb5b9d9f`。最终 Helm revision 104 的 installer `imageID` 相同、日志以 `Done.` 结束，宿主与本地 FS SHA-256 均为 `aa420d8ed1738fb6f26c118be63bb9b8c6fd0fd9ca097cd52588860bb7a7ae6f`。删除测试 Pod 后，原有 35 个 FS Pod 的 UID、Ready、重启数与升级前逐项一致，broker FD Store 回到 80；宿主 `perf` 文件和本地临时探针已清理。

## CPU 配额父级遍历早停（2026-12-18）

上一轮优化后，在同配置 1 CPU 的 218 Pod 内继续执行 10000 次 `/proc/uptime` 读取；宿主 FS 主进程与三个 worker 的 `perf` 记录 1475 个样本、无丢样。包含 `minCPUQuota` 的调用栈约占 13.81%。原逻辑每次都读取叶子到根的 `cpu.max`；当前可见 CPU 数使用配额向上取整后的整数，读到有效的 1 CPU 配额后，后续父级不可能把该整数降到 1 以下。实现改为逐级计算整数最小值并在 1 时停止。无效的零配额不再参与计算；cgroup 控制器的有效配额为正数。新增临时 cgroup 层级测试，覆盖叶子与父级不同限额；`go test ./fs/handler/implementations -count=1` 通过。

测试 Pod `default/sysrunc-fs-profile-218` 无 PVC，`hostUsers:false`、1 CPU/256 MiB，`/proc/uptime` 为真实 `sysruncfs` 挂载。稳定窗口内每段顺序读取 3000 次，`ostype` 作为独立对照；同一具名 Pod 在 Helm revision 104（旧）→105（新）→106（旧）→107（新）间保持 Running、零重启。下表的两数分别为前后两段：

| 阶段 | uptime 均值 | uptime p50 | FS cgroup CPU 增量 |
| --- | ---: | ---: | ---: |
| 旧版 rev 104 | 0.432 / 0.433 ms | 0.399 / 0.397 ms | 2032 / 2129 ms |
| 新版 rev 105 | 0.389 / 0.436 ms | 0.363 / 0.417 ms | 2032 / 2226 ms |
| 旧版 rev 106 | 0.479 / 0.479 ms | 0.443 / 0.436 ms | 2426 / 2246 ms |
| 新版 rev 107 | 0.451 / 0.447 ms | 0.430 / 0.434 ms | 2334 / 1803 ms |

rev 106/107 升级后的首个空闲窗口包含 FS 恢复扫描，CPU 增量达到约 14.5/10.2 秒，表中使用随后重复采样的稳定窗口。新版 `perf` 在同类 10000 次负载下记录 1327 个样本、无丢样，包含 `minCPUQuotaCount` 的栈约占 5.75%；由于采样总量和共享负载不同，该占比只能说明热点减轻，不能直接换算 CPU 节省量。端到端延迟变化较小，FS cgroup CPU 增量仍有波动，暂不报告固定收益百分比。

现有 2 CPU 的 Ubuntu systemd Pod 在新版仍读到 2 个虚拟 processor、`cpu.max=200000 100000`、可读的 `/proc/uptime`，systemd 为 `running`。镜像 `ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:it-218-uptime-quota-earlystop-20261218` 已推送，远端 digest 为 `sha256:8dd6fef572c2cb44e5fca6d5bcfd4fc6a2e42ef3882b2970c228c9b7b34f3621`。最终 revision 107 的 installer `imageID` 相同、日志以 `Done.` 结束，宿主与本地 FS SHA-256 均为 `350ad4188d64811cd9a9448fe01363af0468b1eb5ef7902c9615ea37bbe6baf7`。删除临时 Pod 后，原有 35 个 FS Pod 的 UID、Ready、重启数逐项与基线一致，broker FD Store 回到 80；宿主 perf 文件已清理。

## cpu.stat 解析分配与 218 复测（2026-12-18）

`cpuUsageFromCgroupV2` 原先对 `cpu.stat` 每行使用 `strings.Split`、`strings.Fields`，并把全部字段写入 map；虚拟 `/proc/uptime` 和 `/proc/stat` 只需要 `usage_usec`、`user_usec`、`system_usec`。现在逐行扫描这三个字段，仍保留“最后一个有效同名值覆盖前值”、无效值跳过及缺失 `usage_usec` 时失败的行为。新增相应单元测试，`go test ./fs/handler/implementations -count=1` 通过。

同进程临时基准各重复 3 轮：旧解析为 426.8–432.4 ns/op、400 B/op、9 allocs/op；新解析为 253.3–253.9 ns/op、0 B/op、0 allocs/op。该基准只衡量纯字符串解析，不包括 cgroup 文件读取、FUSE、worker RPC 或共享节点负载；临时基准文件已删除。

218 新建无 PVC、`hostUsers:false`、1 CPU/256 MiB 的 `default/sysrunc-cpustat-profile-218`。旧版 revision 107 与新版 revision 108 各顺序采集两段 3000 次 `/proc/uptime` 读取，`/proc/sys/kernel/ostype` 作对照：

| 阶段 | uptime 均值 | uptime p50 | FS cgroup CPU 增量 |
| --- | ---: | ---: | ---: |
| 旧版 rev 107 | 0.439 / 0.424 ms | 0.394 / 0.397 ms | 1749 / 1713 ms |
| 新版 rev 108，恢复结束后 | 0.459 / 0.408 ms | 0.437 / 0.385 ms | 1821 / 1638 ms |

rev 108 安装后的首次空闲窗口包含 FS 恢复扫描，CPU 增量约 10.2 秒，因此使用随后重复采样的稳定窗口。共享 FS CPU 与端到端延迟没有显示稳定的整体收益；本次能证明的是解析本身减少了分配。新版 1 CPU 测试 Pod 的 `cpu.stat` 读到 `usage_usec=769179`、`user_usec=154208`、`system_usec=614970`；虚拟 `/proc/stat`、`/proc/uptime` 可读，`cpu.max=100000 100000`。现有 2 CPU Ubuntu systemd Pod 仍读到 2 条虚拟 CPU 行、`cpu.max=200000 100000`，systemd 为 `running`。

镜像 `ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:it-218-cpustat-parse-20261218` 已推送，远端 digest 为 `sha256:24e0ad1b63807499eaafb287dd3dc6cd08f8b8ccce512a7bbd717dcaa5d2b636`。revision 108 的 installer `imageID` 相同、日志以 `Done.` 结束，宿主与本地 FS SHA-256 均为 `adb71f886a863f7f6b4659a050d9bca86f521f690b80b56698c692a088fa6aa2`。删除测试 Pod 后 broker FD Store 回到 80。原有 35 个 FS Pod 的 UID、Ready 均与基线一致；其中 4 个命令为 `sleep 86400` 的 sysctl 测试 Pod 恰好在各自启动满 24 小时后以退出码 0、`Completed` 结束，并按 `restartPolicy: Always` 各增加一次重启。其余 31 个 Pod 的重启数不变；没有额外变化。临时 Pod 和本地探针已清理。
