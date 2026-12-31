# 218 sysinfo 处理与缓存优化验收

2026-12-31，仅在 `experiment/runtime-agnostic-fs` 的 218 隔离实例实施。原始 OCI、指标、CSV、checkpoint、Pod/PVC 清单及日志留在仓库外。

## 改动与发布

- 非 `free` 的外层 `sysinfo` 在进入 proc worker 前返回 `CONTINUE`，省去 JSON 管道请求、worker 调度和重复进程名查询。来源分类仍保留，内层请求仍 `CONTINUE`。
- 每次重新读取进程身份判断是否需要虚拟化，删除原来只在备用路径使用的 2 秒进程判断缓存；避免 `exec` 或改名未改变 PID/启动时间时误用判断。
- `free` 的虚拟内存字段使用内存结构体快照，默认 TTL 200 ms，复用 `--resource-cache-ttl`。缓存键包含容器注册实例、cgroup 路径及设备/inode、PID namespace 设备/inode。并发缺失合并，同一批等待者共享失败结果，避免逐个重试放大 RPC 超时；错误、无可用视图和 `CONTINUE` 不缓存，后续新请求仍重试；listener 释放清理容器数据，并使等待中的旧查询失效。条目上限为 4096。
- `uptime`、load、进程数等原生 `sysinfo` 字段仍逐次获取。FUSE 动态文件继续使用 memfd 缓存，没有恢复 FUSE 快路径或其他 syscall 的 notify。
- 代码提交：`dd2fc1c`、`2556abe`、`aa6aebd`。最终镜像：`ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc-experiment:v0.1.13-sysinfo-cache-20261231-3`；digest：`sha256:b4074e05afe5c4e785be8fce4bec5a4f6656c93ecb59c6a7b4b00752a77dd46d`。宿主测试安装 release 为 revision 180，installer 输出 `Done.`，imageID 与 digest 一致。
- 宿主 FS SHA-256 为 `a54bccdf77a84ea9dbb60f9f67eedcdebbf3710e963a0a3bfa8bff24b9916a04`，与构建件一致。上游仍为 runc 1.3.7、crun 1.30.1；runc 哈希与基线镜像一致。安装器确认 K3s 配置无需变更，不需要重启 K3s。

## 固定调用量对照

在同一个外层 K3s 容器内运行静态编译的 `scripts/sysinfo-cache-probe.c`。服务 CPU 来自 `sysrunc-fs.service` cgroup，包含主进程和 worker；主进程 CPU 来自 `/proc/<pid>/stat`。采样窗口包含相邻指标查询和少量现有业务流量。表中为该窗口消耗的 CPU 秒数，不是瞬时 CPU 百分比。

| 场景 | 基线耗时 | 最终版耗时 | 服务 CPU：基线 → 最终版 | 主进程 CPU：基线 → 最终版 |
| --- | --- | --- | --- | --- |
| 原生 `sysinfo` 连续 20,000 次 | 8.033 s | 2.829 s | 12.644 → 4.087 s，降低 67.7% | 8.00 → 3.97 s |
| `free` 连续 20,000 次 | 25.399 s | 4.079 s | 41.826 → 6.276 s，降低 85.0% | 9.59 → 6.12 s |
| 原生调用 10,000 次，每次后等待 1 ms | 14.407 s | 12.568 s | 6.752 → 4.024 s，降低 40.4% | 3.84 → 3.42 s |

最终版原生连续调用窗口的 worker 请求增量为 0；`free` 窗口的 worker 请求为 21、缓存命中为 19,979，命中率 99.895%。各探针调用均成功。原生调用继续返回宿主内存信息，`free` 始终返回外层的 8 GiB 限额。缓存没有消除内核通知，每次仍需要通知接收、来源判断和回复；各窗口含少量现有业务流量，不能把这些降幅直接等同于长期空闲 CPU 的降幅。

单独的约 15 秒空闲窗口中，服务 CPU 为 1.103 → 1.499 秒、主进程 CPU 为 0.38 → 0.68 秒，该窗口没有测得空闲 CPU 下降。固定调用量测试和空闲观察应分别解释。

两个临时 cgroup 并发各执行 2,000 次 `free` 调用：第一组由 512 MiB 调整到 768 MiB，结果从旧限额刷新为新限额；第二组始终为 1 GiB，未出现交叉取值。临时 cgroup 已清理。

## 功能、恢复与测试范围

- 最终升级前恢复预检包含 4 个宿主 checkpoint 容器、内层 checkpoint 和 564 个活跃挂载命名空间，`problems=[]`。FS、broker、snapshotter 均 active。
- 外层真实 OCI listener 仍为 `/run/sysrunc/sysfs-seccomp.sock`，notify 规则只有 `sysinfo`；外层 PID 1 为 `Seccomp: 2`，`free` 与 `/proc/meminfo` 都显示 8 GiB，CPU online 为 `0-3`。
- 新建内层 FS＋CSI 探针 Ready。真实内层 OCI 的 seccomp 为 null，进程 `Seccomp: 0`、过滤器数 0；有 14 个 `sysruncfs` 子挂载，`/proc/meminfo` 为 524288 kB，CPU online 为 `0`，cgroup 内存限额为 536870912。CSI 的 `tls.crt` 和 `tls.key` 均非空，探针已删除。
- 原内层仅 rootfs 和 FS＋rootfs Pod 的历史标记仍可读，新临时标记完成写入、读回和清理。本次没有为验证缓存而重建这些持久化 Pod。
- 最终源码 `make test`、sysinfo race 测试、部署 Bats 36 项、Chart 的 host/nested lint/render 检查通过；测试包含改名立即生效、缓存身份隔离、过期、容量限制、错误不缓存、并发合并、释放失效和统一 TTL 配置。
- 完整真实 OCI 集成套件在基线与首版候选二进制下都出现相同的历史失败，通过项也相同，无新增失败。遗留断言仍要求非阻塞 hostname 为 memfd、`/sys` 卸载被通知拦截；shim 子用例运行时创建失败；CRI 夹具解析空运行时路径时抛出 `PosixPath('.') has an empty name`。因此本记录不宣称完整历史套件通过。最终版的实际内层 Pod、CSI 和 rootfs 验证结果如上。

## 最终版本的性能门槛

同一节点、同一 rootfs、相同 runc/crun 路径，基线和最终版本分别预热 5 轮、计时 100 轮、RSS 100 轮。使用分支 skill 的比较脚本，所有门槛通过。

| 运行时 | OCI 墙钟 P99：基线 → 最终版 | OCI CPU 中位数：基线 → 最终版 | adapter RSS P95：基线 → 最终版 |
| --- | --- | --- | --- |
| runc | 359.77 → 393.42 ms | 193.95 → 190.14 ms | 12664 → 14188 KiB |
| crun | 158.17 → 154.73 ms | 107.18 → 107.39 ms | 12520 → 13676 KiB |

最终固定调用量各窗口的通知槽位等待 P99 均不超过 1 ms，拒绝计数没有增加。启动墙钟有小幅波动，但在既定门槛内；本次收益集中于通知处理，不应宣称 OCI 启动变快。

## 最终现场状态与结论

最终镜像完成测试后继续观察 62.4 秒：FS 主进程平均占单核 3.56%，每约 10 秒窗口为 1.92%–8.74%；FS 服务整体平均 7.98%，各窗口为 4.65%–13.55%。所有采样点的通知等待队列和处理中数量均为 0，worker 请求和通知拒绝计数增量均为 0。该窗口仍有 2,124 次 `outer`、115 次 `inner_pod` 通知；本次只验证代理新建的内层 FS Pod 没有继承过滤器，不能据此认定所有既有内层进程都没有过滤器。

外层 Pod 与 PVC 的 UID 保持基线值，外层三个容器 Ready、零重启；既有内层容器的 UID 与重启计数相对本次基线均未变化，非终态 Pod 的容器均 Ready。临时 CSI Pod、临时 cgroup 和外层探针二进制已清理。测试容器退出并观察超过 30 秒后，broker FD Store 和宿主 checkpoint 容器数均回到基线 4；恢复预检再次通过。

本次已消除无需改写的外层请求反复进入 proc worker 的开销，并让 `free` 数据缓存实际覆盖正常路径。固定调用量的服务 CPU 消耗明显下降，限额视图、FS 恢复和内层代理功能保持正常。内核通知本身仍逐次发生；K3s 高峰调用的具体业务函数尚未定位，本记录不把处理开销下降表述为通知风暴来源已经消除。
