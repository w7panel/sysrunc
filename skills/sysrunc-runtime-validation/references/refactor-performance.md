# 重构性能验收门槛

RPC、seccomp 或进程边界重构后，在同一节点、同一镜像 rootfs、同一上游运行时和相同 FS 工作负载下，分别采集旧版与候选版本。先采集旧版，再升级候选版本；每版对 runc、crun 分别预热 5 轮，计时 100 轮，RSS 100 轮。测试过程不得并行改变节点上的其他测试工作负载。原始 CSV、运行时路径、FS/adapter SHA-256 和镜像 digest 一起保存在仓库外。

使用 `compare-oci-overhead.py --modes adapter-fs --runtimes runc,crun --warmup 5 --rounds 100`；候选 wrapper 可以用 `--adapter` 指定具名绝对路径。两份 CSV 用 `check-refactor-performance.py <旧版.csv> <候选版.csv>` 比较。P99 采用 100 个样本的最近秩，即第 99 个有序值。

| 指标 | 候选版上限 |
| --- | --- |
| OCI `run` 墙钟 P99 | 旧版 P99 × 1.25 + 10 ms |
| OCI `run` CPU 中位数 | 旧版中位数 × 1.20 |
| adapter 峰值 RSS P95 | 旧版 P95 × 1.20 + 4096 KiB |

这些门槛用于发现明显退化，不代表生产 SLO。seccomp 正常负载另要求通知槽位等待 P99 不超过 10 ms、`notification_rejected_total` 不增加；饱和故障测试要求等待不超过 1 秒后向 tracee 返回 `EAGAIN`。所有容器退出并等待 30 秒后，broker FD Store 与恢复 checkpoint 数量应回到测试前基线，原有 FS Pod 的 UID、Ready 和重启数不变。任何一项失败先分析原因，再决定是否安装或合入。
