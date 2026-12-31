# 内层 FUSE 视图模式

内层安装目录通过 `sysrunc-oci-prep.view-only` 标记选择模式，FS 使用 `--view-only --session-recovery` 启动。Pod 仍使用 `sysrunc.io/fs: "true"`，不允许用户设置内部注解 `sysrunc.io/fs-view-only`。

## 能力边界

- 应用使用[双规格模板](../fixtures/standalone-inner-view.yaml)。pause sandbox 不创建 FUSE 会话，避免额外挂载与资源消耗。
- 只为容器挂载独立的 FUSE proc/sys 文件视图，CPU、内存等读数来自本容器资源限制；普通文件读取走 FUSE。
- 不安装内层 seccomp notification listener，不运行内层 FD broker，不预热 seccomp 快照。涉及 syscall notification 的 mount 拦截、sysinfo 模拟等不是此模式的能力。
- 不因 FS 增加 capabilities，不解除 AppArmor、用户 seccomp profile 或 proc 屏蔽。用户已有普通 seccomp 规则保留；与视图模式冲突的 notification profile 拒绝，不能静默丢弃用户安全策略。
- Linux 已继承的外层 seccomp 过滤器无法撤销。外层 proc 快照不得覆盖子 PID namespace 内的实际挂载；没有这一条件，不能宣称内层独立视图通过。
- rootfs/PVC 功能独立保留。视图模式不承诺自动获得 systemd、Docker 所需的权限或完整系统容器能力。
- 恢复检查点记录模式；存活会话不能跨模式接管。保留身份与挂载检查、注册时检查点和启动恢复扫描。视图模式周期检查点间隔 15 秒，避免每秒遍历带来的空闲负载。

## 必验项目

1. 创建 1 CPU / 512 MiB 和 2 CPU / 1 GiB 的两个应用，使用 `Always`。检查 `/proc/meminfo`、`/proc/cpuinfo` 和真实 `sysruncfs` mountinfo；读数必须不同且匹配各自限制。
2. 核对最终 OCI 与 PID 1、exec 的 capabilities、AppArmor、seccomp，确认没有额外 listener。`Seccomp: 2` 可能来自用户策略或继承，不能单凭该字段判定启用了内层 listener。
3. 确认内层 FS 启动参数包含 `--view-only`，没有内层 seccomp socket、FD broker 和 seccomp 快照预热。保留外层 listener 的正常恢复保障。
4. 观察至少 30 秒空闲窗口，记录 FS 及 worker 的 CPU 增量、RSS；测量有界的并发 proc 读取。节点 loadavg 仅作背景，不用于归因。
5. 在具名隔离实例中先保存检查点与工作负载身份，再验证 FS 正常重启及崩溃恢复；恢复后继续读取原容器，不能通过重建容器代替恢复。
6. 验证普通 Pod、FS Pod、仅 rootfs Pod、FS + rootfs Pod；rootfs 保留 PVC、重建应用后读回唯一标记，并观察至少 30 秒。

历史“内层拒绝 FS”的记录描述旧版本行为，不适用于本模式。现场验收结果应分别说明独立 OCI 测试与嵌套 K3s 实测，不能互相替代。

## 多层恢复预检

父子层各自运行 FS 时，全进程扫描可能同时看到两层设备。使用 `check-recovery-preflight.py --additional-checkpoint <另一层的实际检查点路径>` 识别另一层设备；该参数可重复。宿主可通过 `/proc/<内层 K3s 的宿主 PID>/root/dev/shm/sysrunc/fs-restart.json` 读取内层检查点。PID 必须从当前容器重新获取。

附加检查点仅补充全进程扫描的已知设备集合，不替代目标层的根目录、挂载身份与检查点检查；未知设备仍导致失败。不得使用手工拼造的检查点掩盖未恢复挂载。

## 2026-12-28：218 实测记录

Chart 已迁移至 `w7panel-k3s/charts/w7panel-k3s`，名称为 `w7panel-k3s`、版本 `0.1.5`。218 的 `default/sysrunc-view-k3s` release revision 4 为 `deployed`，外层 Deployment `sysrunc-view-k3s-k3s` 可用。升级旧资源保留 `fullnameOverride=sysrunc-view-k3s-k3s` 与 `selectorNameOverride=sysrunc-k3s`，避免修改不可变 selector。

镜像仓库为 `ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc`：宿主使用 `v0.1.13-inner-view-20261228-2`，内层使用 `v0.1.13-inner-view-20261228-3`。后者补充 pause sandbox 不创建 FS 会话；两者 FS 二进制 SHA256 均为 `9437fdff11e31165227628f40126634514569d7a6bcf75a4d393d08feda96ed3`。

### 嵌套 K3s

- 普通、FS、rootfs、FS + rootfs 四类工作负载均 Ready；DNS 查询通过。两个 FS 应用实际挂载 `sysruncfs`，分别显示 524288 / 1048576 kB 内存和 1 / 2 个 CPU。
- FS 应用的 `CapEff=00000000a80425fb` 与普通应用相同。继承过滤器显示 `Seccomp: 2`、`Seccomp_filters: 1`；OCI listener 为空，内层没有 seccomp socket 或 FD broker。pause 无 FS prestart hook 和会话。
- 内层 FS 正常终止及 SIGKILL 后均恢复全部 4 个会话，恢复失败数为 0，启动扫描约 99–101 ms。5 个测试 Pod 的 UID、containerID、restartCount 在恢复前后保持不变，原容器读数及 rootfs 标记正常。
- 两个 rootfs 工作负载保留 PVC，缩容至 0 后再恢复至 1；新 Pod UID、原 PVC UID、写入标记均核验通过，新 Pod 稳定超过 60 秒且重启数为 0。首次 sidecar 准备窗口不单独作为通过依据。
- 空闲 30 秒内，FS 和 3 个 worker 累计 CPU 0.12 秒，约占单核 0.4%，RSS 合计约 119 MiB。两个应用并发共读取 600 个 proc 文件耗时 1.05682 秒，包含 kubectl 调用。该数据为有界功能负载，不能替代长期容量压测。
- 内层恢复预检：4 个会话、4 个挂载、23 个命名空间，`problems=[]`。共享宿主观测到 notification `rejected_total=0`、`waiting=0`；共享指标不归因于单个测试实例。

### 独立 OCI 与完整模式回归

独立 OCI 使用私有 mount namespace 和独立运行目录，双规格读数、权限保留、无 listener、SIGKILL 后原容器恢复均通过。空闲 30.05 秒 CPU 0.01 秒，RSS 126640128 字节；300 次 proc 文件读取耗时 0.243 秒。

完整模式性能在同节点、同 rootfs 下，对 runc/crun 各预热 5 轮，再各测 100 轮：

| 指标 | runc 基线 | runc 最终 | crun 基线 | crun 最终 |
| --- | ---: | ---: | ---: | ---: |
| wall P99（ms） | 362.073 | 346.060 | 231.993 | 230.945 |
| CPU 中位数（ms） | 159.340 | 151.340 | 113.933 | 109.229 |
| RSS P95（KiB） | 15060 | 13092 | 15116 | 13068 |

以上满足本 skill 的性能门槛。宿主升级恢复窗口出现过短暂 ENOTCONN，随后原有视图恢复、手工 Rocky/systemd 实例保持 `running`；不将此记录表述为升级全程无中断。

### 验收范围

本次验证内层精简 FS、rootfs、恢复和有界负载。测试实例关闭了 cert-manager、Higress、w7panelOffline，未验收这些 addon，也未将内层 systemd/Docker 完整系统容器能力列为通过项。普通测试 Pod 和内层系统组件有此前升级造成的重启记录；“重启次数不变”仅指上述 FS 恢复测试窗口。

原始现场数据保存在仓库外的 `/tmp/sysrunc-view-check-20261228/`，性能 CSV 保存在宿主 `/tmp/sysrunc-vfs-check-20261228/`；不提交现场配置与凭证。
