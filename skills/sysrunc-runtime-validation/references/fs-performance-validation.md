# FS 性能优化验收（2026-12-28）

## 实现

1. File 保存已解析的 handler 和路由版本。注册、注销 handler 时递增版本；后续访问重新解析，不跨请求复用可变 IOnode。
2. Read/Write 的在途 IO 分散到 64 个锁分片。Quiesce 先关闭入口，再等待全部分片排空，保持恢复 checkpoint 的一致性。每个 service 增加约 8.3 KiB 固定空间。
3. root UID/GID 按目标与读取者 user namespace 缓存。保留 namespace FD 防止 inode 复用，读取映射使用绑定进程目录的 openat，并前后复核身份。最多 128 项、256 个保留 FD，固定一分钟过期；失败和空映射不缓存，过期会释放 FD。
4. 每个 FUSE 挂载的路径索引使用最多 4096 项的 LRU。淘汰只移除路径映射，不销毁仍被内核或打开句柄引用的 Node；旧 Node 的 Forget 不能删除同路径的新 Node。dentry/attr 的内核缓存期限设为一秒。

## 微基准

以下为同一开发环境的局部微基准，不代表生产吞吐或 OCI 启动收益。多轮结果取中位数；File 分派使用简化 handler 的基准，不能代替真实 FUSE 负载。原始输出保存在仓库外。

| 路径 | 修改前 | 修改后 | 变化 |
| --- | --- | --- | --- |
| File Read handler 分派 | 80.09 ns/op | 71.41 ns/op | 耗时下降约 10.8%；仍为 336 B、3 次分配 |
| IO gate，4 并发 | 13.73 ns/op | 9.639 ns/op | 耗时下降约 30%；零分配 |
| IO gate，16 并发 | 13.53 ns/op | 9.512 ns/op | 耗时下降约 30%；零分配 |
| userns root ID，缓存命中与原始解析比较 | 约 13.8 µs、8761 B | 约 10.4 µs、304 B | 耗时下降约 24.5% |

## 同镜像 OCI 启动对照

同节点、相同 rootfs 和上游运行时，先运行基线，再运行最终候选。每版每运行时预热五轮、计时一百轮、RSS 一百轮；使用独立 FS 与私有挂载/PID 命名空间。镜像 digest 为 `sha256:b7f3d86d6e84fc17718c48bcde1450807faa2d56704205c697b4bd5df7b9e29f`，版本为 BusyBox 1.36.1-glibc。镜像内容校验摘要后解包，两版使用同一映射后的 rootfs。原始 CSV、二进制和上游运行时 SHA-256 保存在仓库外。

基线使用修改前 FS，但保留同样的独立 SHM 启动探针修正，排除原有 raw clone 死锁干扰。此前人工静态 rootfs 的数据仅用于诊断，不计入本次门槛。

| 运行时 | 指标 | 基线 | 最终候选 | 结论 |
| --- | --- | --- | --- | --- |
| runc | wall P99 | 380.74 ms | 370.20 ms | 下降约 2.8%，通过门槛 |
| runc | CPU 中位数 | 167.19 ms | 165.31 ms | 基本持平，通过门槛 |
| runc | adapter RSS P95 | 15060 KiB | 15060 KiB | 通过门槛 |
| crun | wall P99 | 246.82 ms | 243.01 ms | 下降约 1.5%，通过门槛 |
| crun | CPU 中位数 | 122.29 ms | 123.52 ms | 基本持平，通过门槛 |
| crun | adapter RSS P95 | 15060 KiB | 15060 KiB | 通过门槛 |

上表为补充活 init 注销保护后的最终二进制复测，六项均通过 `check-refactor-performance.py`。上一轮四项整合版的 runc/crun wall P99 分别为 402.62/202.56 ms；复测变化说明单轮 P99 容易受现场波动影响。本负载是启用 FS 后执行 `/bin/true`，主要测 OCI 启动成本；不能据此宣称整体吞吐提升或把 crun P99 的单轮差异视为稳定收益。本轮没有新增 seccomp 饱和压力测量，本轮性能测量没有执行共享服务崩溃注入；随后完成了目标共享服务的正常重启恢复验收，见文末。

## 正确性验证

`fs` 全量 Go 测试和 nsenter/seccomp/fuse/handler/process race 检查通过。最终二进制的 runc/crun 嵌套 sysfs、新建只读 sysfs、rootfs-only、FS+rootfs 共八组真实 OCI 测试通过；不同 user namespace 的 root ID 缓存实测通过。恢复预检脚本七项回归测试通过。

继续排查上线阻塞时，补充了拒绝活 init 提前注销的保护，state/lifecycle/seccomp race 与上述八组 OCI 测试再次通过。两组独立 broker 崩溃恢复测试还验证了：提前注销被拒绝后 FUSE 可读、checkpoint 保留；仅杀死 FS 后，相同 OCI PID 能恢复读写，恢复成功各 1 次、失败为 0。该轻量恢复场景的 seccomp 槽位等待最大值分别为 1.246 µs 和 0.963 µs，拒绝数均为 0；样本仅 16 和 9 次，不作为压力负载的 P99 结论。

## 边界

路径索引有界不等于全部 Node 或 RSS 有硬上限，内核和打开句柄仍可能保留 Node。缓存期限到期不保证内核立即发出 Forget；属性仍使用现有 Node 快照，不能把一秒 TTL 解读为所有属性每秒刷新。

维护前共享升级因一个活跃会话未进入 checkpoint 而阻塞。用户授权保留 PVC 维护重建具名 CKM 后，孤立会话正常回收，全命名空间预检通过。最终验收二进制现已部署到目标节点，共享 FS 正常重启后保留 81 个原 init 身份和全部 broker listener；超过 30 秒观察及实际读写通过。本次未发布新安装镜像，后续重新安装仍可能覆盖节点补丁。详细维护过程和恢复计数见 [VFS 验收](vfs-sysfs-validation.md)。
