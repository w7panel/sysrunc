---
name: sysrunc-runtime-validation
description: 在 runtime-agnostic 实验分支验证宿主或 CKM 内不依赖修改版 runc 的 Sysrunc FS，包括运行时选择、安装、Pod、systemd、Docker 和持久化。
---

# Sysrunc 运行时验收

验证实际处理工作负载的运行时、真实 FS 行为和应用行为。L0/L1 表示测试位置，systemd/Docker 表示工作负载类型；只执行本次任务涉及的组合，并分别报告结果。218 上新建的内层 K3s 测试使用带 20Gi `disk-default` PVC 的[独立 Deployment](fixtures/standalone-k3s-disk-218.yaml)和[验收说明](references/standalone-k3s.md)。它不依赖 `Ckm` 或 k3k `Cluster` 资源，控制器不会附加变更或轮换测试 Pod。本 skill 中历史 CKM 结果只证明对应的具名 CKM，不能作为独立 Deployment 的证据。

本 skill 适用于 FS 管理 OCI adapter 的实验。安装器代理目标 containerd/K3s 中兼容的 `io.containerd.runc.v2` handler，保留 `default_runtime_name`；Pod 可不指定 RuntimeClass，也可指定已有的第三方 RuntimeClass。`ociAdapter.upstreamRuntimePath` 只覆盖默认 handler 的上游运行时；其他 handler 继承自己的 `options.BinaryName`。未指定 BinaryName 时，通过目标 containerd 进程的 PATH 解析 runc，不能使用 installer PATH 或固定路径。安装前后保存并比较各源 handler、对应 adapter 副本和节点就绪标签；旧默认接管配置需先恢复，禁止在仍有依赖的共享节点直接迁移。wrapper、准备工具及 hook 位于 `fs/cmd/sysrunc-oci-*`。RuntimeClass 名称、Ready Pod 或 FS socket 单独存在，都不能证明工作负载使用了未修改的 runc/crun。内层 rootfs 验收使用[独立 fixture](fixtures/standalone-inner-rootfs-218.yaml)：内层 Pod 省略 `hostUsers`，创建专用 PVC，验证注入 sidecar、应用 Ready，并在**仅重建内层应用 Pod、保留 PVC**后从镜像 rootfs 的 `/root/marker` 读回原标记。普通 PVC 的显式挂载测试不能替代此项；操作和 218 结果见[独立 K3s 验收说明](references/standalone-k3s.md)。

## 多 handler 的现行验收

新增或改动安装逻辑时，先记录所有源 handler、默认名称、各自的 `BinaryName` 和 snapshotter，再验证默认及用户指定的 RuntimeClass。已有专用 snapshotter（例如 Sysbox 的 `sysbox`）必须保留；启用 Sysrunc snapshotter 时，普通 `overlayfs/native` 则应被接管，否则 rootfs 注解虽然通过准入，应用仍会使用临时根目录。分别检查 runtime 与 runtime platform 的配置，并从应用 `/root` 读取原 PVC 标记，不能只看 sidecar Ready。新增的显式 `runc` RuntimeClass 只映射到已有 `runc` handler，不要求用户改用 `sysrunc`。最新 218 共享宿主和独立 K3s 的实测见 `RUNTIME_AGNOSTIC_VALIDATION.md` 的 2026-12-24 小节；2026-12-23 的独立 handler 行为仅作历史记录。测试镜像需与实际进程哈希对应。

升级时保留仍有效的 adapter 能力标签，成功后一次更新新增与失效标签。不能先清空再逐个发布：K3s/kubelet 重启时会按当前标签校验已有 Pod，导致 `NodeAffinity` 失败。记录升级前后已有 Pod 的 UID、Ready 和重启数，并分别说明是否重启 K3s、是否主动刷新 Pod。挂载预检遇到不可读 mountinfo 时，仅对已退出进程、zombie 或 mount namespace 与 root 均已消失的进程放行；其他读取错误仍拒绝升级。

## 当前 seccomp 配置入口

FS seccomp 由 OCI adapter 统一配置；新测试仅设置 `sysrunc.io/fs=true`，不再使用 `sysrunc.io/seccomp-profile` 或注入 `Localhost/sysrunc-fs.json`。服务端 dry-run 应确认用户的 securityContext 和 `runtimeClassName` 未被改写，并检查新增节点约束；运行后检查 OCI 规则、PID 1 和 exec 的 `Seccomp: 2`、真实 FS 通知行为。默认及自定义限制必须保留，无 FS 的对照容器不得增加 FS listener。不兼容 RuntimeClass 的 FS Pod 应在准入时被拒绝。下文旧版本的 profile 注入记录仅作历史证据，不是当前验收要求。

## 选择目标与证据

重复验收使用[限定范围的验收 runner](references/runner.md)：已有工作负载选 `smoke`；运行时或 FS 变更后选 `fresh`；rootfs/PVC 或恢复变更选 `persistence`；要求发布矩阵时选 `full`。明确配置一次性 Pod 名称、节点本地 CRI 命令、预期 handler/运行时及已有 PVC。runner 检查当前 sandbox、节点已安装二进制哈希、真实 FS 行为、应用断言和 Pod 身份稳定性。其 JSON 只证明实际执行的检查；需要时还应执行下文的目标、Docker 网络、恢复和已发布制品检查。`fresh` 和 `persistence` 必须观察至少 30 秒。

RPC、seccomp 或进程边界重构还需按[重构性能验收门槛](references/refactor-performance.md)在同一节点对旧版与候选版采样，并保存原始数据；功能用例通过不能替代延迟、CPU、RSS 和 FD 回收检查。

L0/L1 设置、安装及 handler 检查见[目标与运行时身份](references/targets.md)；systemd/Docker 见[工作负载检查](references/workloads.md)。在宿主测试 `hostUsers:false` 的 Ubuntu 26.04 systemd 时，使用[fixture](fixtures/systemd-ubuntu-26.yaml)和[检查脚本](scripts/check-systemd.sh)，并使用独立的测试名称和 PVC。218 新增 L0/L1 诊断优先使用独立 K3s Deployment，不创建新的 `Ckm` CR。重建 Pod 时保留其专用 PVC，比较内层 Pod 启动前后的宿主挂载传播。

宿主默认 runc 下的 Oowy Ubuntu 22.04 和 Rocky Linux 10 使用[双镜像验收](references/oowy-default-runc.md)，覆盖未设置 `hostUsers` 和 `hostUsers:false`，且不设置 `runtimeClassName`。218 上新建的 FS、`hostUsers:false` systemd 与 `/proc` 资源测试使用[双镜像 fixture](fixtures/oowy-proc-systemd-userns-218.yaml)及对应 CPU/内存断言。复测用新 Pod 名称；旧的长期探针可能留下首次启动时的 systemd 失败单元，即使 FS 读取后来已恢复。

Pod 级 cgroup 资源限额由 kubelet 管理，Sysrunc 已废弃自行改写 Pod 父 cgroup 的功能。验证时使用具名、无 PVC 的 FS 测试 Pod，并以相同资源配置、未启用 FS 的 Pod 对照；检查应用容器限额及宿主 Pod 父 cgroup 的 `cpu.max`、`memory.max`，记录实际读数，不以旧控制器的计算结果为验收标准。确认 installer DaemonSet 不再包含 `pod-cgroup` 容器。升级前后核对原 FS Pod 的 UID、Ready、重启数及 broker FD Store；删除具名测试 Pod 后计数应回基线。历史 revision 76 的旧控制器结果只作历史记录。

验证 `sysrunc-crun` 等其他宿主 OCI handler 时，两种镜像和两种 `hostUsers` 模式都要重复；区分当前 CRI sandbox handler 与 Docker 子容器运行时；每种要求的组合检查 Docker 拉取、bridge DNS、外部 HTTP 和发布端口。218 上针对 crun FS/seccomp 的 `hostUsers:false` 测试使用[一次性 Pod](fixtures/crun-fs-seccomp-userns-218.yaml)。先做服务端 dry-run，确认没有注入 Localhost profile 且用户策略保留；再查当前 sandbox handler、实际 crun 二进制、非恒等 UID map、`Seccomp: 2`、真实 `sysruncfs` 挂载、虚拟 `/proc/sys` 读取及 HTTP 200；30 秒内 UID 和重启数须不变。测试后删除此无 PVC 的具名 Pod。

218 Helm revision 72 已用新建的 `sysrunc-crun`、`hostUsers:false` Pod 复测上述 FS/seccomp 路径并通过；删除后 broker FD Store 回到 80，35 个原有 FS Pod 未变化，详见验收文档。此结果只覆盖 crun 的该一次性工作负载；youki 的直接 Kubernetes handler 和隔离 adapter CRI 结果应分别引用，不要合并成“youki adapter Kubernetes 已通过”。

验证 gVisor 时分别设置直接 `runsc` handler 和 `sysrunc-runsc` adapter handler，按[gVisor 检查](references/gvisor.md)分别报告。只有 runsc sandbox 成功启动的组合才执行对应 Ubuntu/Rocky 工作负载断言。

修改集群前确认 kubeconfig、集群、namespace、L1 专用 CKM、工作负载名称、选定上游运行时、镜像/二进制 digest、Chart release/revision 和 PVC。使用具名一次性工作负载，保留需审查的持久化数据。不能通过搜索结果选业务 CKM 或删除 PVC。本地导入镜像只证明源码构建，不证明已发布版本。

218 的最终测试镜像也必须推送到 CCR。推送后核对远端 manifest digest，让测试 Helm release 的 `installer.image.repository/tag` 指向该镜像并使用 `Always` 拉取策略；检查 installer Pod 的 `imageID` 与远端 digest、安装日志 `Done.`、宿主二进制与镜像内哈希。高频短命 FS 容器回归使用 `scripts/compare-oci-overhead.py` 的 `--modes adapter-fs --runtimes runc,crun,youki --warmup 3 --rounds 30`，在宿主私有 **mount** namespace 中使用已安装的 FS、wrapper 和相同 rootfs；通过 `ctr images mount --rw` 挂载可写测试 rootfs，默认只读挂载会在创建 `/proc` 时失败。不要给共享 FS 的测试进程另建 PID namespace，否则 FS 无法用宿主 PID 校验容器。每种运行时的计时和 RSS 阶段均须完成 30 轮，记录卡住位置和 `fusermount3` 错误。FS reaper 修复后还要检查原 FS Pod 的 UID/Ready/重启数、FS/broker 服务及 FD Store。218 revision 84 的当前已发布镜像和 180 条通过记录见验收文档；该数据只证明直接 OCI 路径，不能代替 Kubernetes 启动指标。

安装器升级前记录默认和自定义 RuntimeClass 工作负载的 UID、Ready 与重启数，以及各 handler 的上游路径。更新 OCI adapter 或其他宿主二进制后核对旧 Pod 与新建 Pod；只更新 `sysrunc-fs`、broker 或 snapshotter 时应保留存活 Pod，FS 更新须恢复既有 FUSE 挂载。版本号改变本身无需刷新 Pod。若删除具名 systemd 测试 Pod，按保存的 manifest 和同一 PVC 重建，并检查新 UID。将已删除容器的恢复错误与删除日志关联后，再判断存活工作负载是否失败。218 旧独立 handler 的刷新范围和 FS 单独升级结果见 `RUNTIME_AGNOSTIC_VALIDATION.md`，不作为多 handler 代理的通过证据。

同版本只更新 systemd unit 时，确认安装器识别 unit 变化但不删除 `sysrunc` Pod。使用 broker 时，FS 自身的 systemd FD Store 通常为零，因为 listener 在 broker 中。安装器重启前，确认 FS 进程指向存活 broker，且有挂载时 broker **确实保留 seccomp listener FD**；unit 和 socket 活跃不足以证明可恢复。比较更新前后所有 FS 和 `sysrunc` Pod 的 UID、Ready 和重启数。218 unit 单独更新与旧版预检修复见验收文档。

安装后要求 `sysrunc.service`、`sysrunc-fd-broker.service`、`sysrunc-fs.service` 活跃，启用 snapshotter 时还须检查 `sysrunc-snapshotter.service`。wrapper 使用 `Wants=`，自身活跃不代表 FS 已启动。组件失败时不能刷新 Pod 或报告安装成功。宿主安装必须等待 installer Pod 的 `/tmp/sysrunc-install-complete` readiness 标记和最终 `Done.` 日志；仅 Helm `--wait` 成功不足以证明安装结束。检查目标节点的实际 DaemonSet probe 与宿主组件。

## 验证顺序

1. 改代码后执行 `fs/` 内相关测试。真实 FUSE 与两个未修改运行时的验证按 `RUNTIME_AGNOSTIC_VALIDATION.md` 中 `TestOCIRealFuseIntegration` 的 opt-in 步骤；隔离 containerd CRI 与真实 `/dev/fuse` 不等同于模拟 mount RPC。记录缺失的前置条件。宿主无法下载 Go 依赖时，可在同架构机器预编译该测试二进制与四个 `sysrunc-fs`/`sysrunc-oci-*` 工具，将工具放在宿主专用目录并设置 `SYSRUNC_OCI_TEST_BIN_DIR`；测试仍须在私有 mount/PID namespace 中执行，且宿主需有 `cc` 编译静态探针。218 隔离恢复测试 `TestMountRecoveryPrivileged` 需要真实 `/dev/fuse`、`fusermount3` 和已挂载 tracefs。offline-agent Pod 的自身 mount/root 视图缺少后两项；编译当前 `fs/internal/recovery` 测试二进制，复制到宿主具名 `/tmp` 路径，经该 Pod 执行 `nsenter -t 1 -m -p -r`。测试会自行创建子 mount namespace。结束后删除测试二进制，检查宿主 FS 服务和挂载数。通过只证明隔离挂载恢复，不证明完整 daemon 重启或运行中容器的 pidfd 清理。替换捆绑运行时或改用上游 runc 时，新建 FS、`hostUsers:false` Pod 并查看 FS 日志是否出现 `unexpected nsenter preliminary setup byte`。旧 fork 在 PID JSON 前加字节 0，上游 runc v1.3.7 以 `{` 开头；编译成功或已有 Ready Pod 无法覆盖该边界。
2. 对要求的每个 L0/L1 目标，核对已加载 CRI handler/二进制路径、wrapper 选定的上游运行时、已安装二进制哈希、FS daemon 和 snapshotter。确认当前工作负载 sandbox 使用预期 handler；仅安装 wrapper 不能证明某个 Pod 使用了它。
3. 启用 FS 时，先在容器内确认 `/proc/self/mountinfo` 的 `sysruncfs`、读取 `/proc/cpuinfo` 等虚拟文件，并执行相关 seccomp 操作，再判断 systemd/Docker。socket 能连通仅表示健康信号。升级安装器或重启 FS 后，在原有 Pod 内重复读取。扫描恢复期间 Ready Pod 可能短暂报 `Transport endpoint is not connected`；先看恢复日志/计数，扫描结束后对同一 Pod 重试，之后仍失败才记为持久故障；明确前保留 UID。大量容器恢复时记录 metrics socket 的候选数、扫描耗时、尝试、成功、失败和旧 FD 事件；比较相同 Pod 的虚拟读取和应用启动时间。扫描时目标已退出属于过期进程，须按最终计数和工作负载行为判断。

   可控宿主 FS 重启前后，保存全部 FS 注解 Pod 的 UID、Ready、重启数。保持一个具名、无 PVC 的 `hostUsers:false` FS Pod 跨重启，要求相同 UID 恢复虚拟读取和应用响应。删除后用 app/sandbox ID 对照 FS 注销日志，并查看服务的 FD Store 数。旧 systemd Pod 若为 `degraded`，先比较失败单元时间与 FS 重启时间。

   恢复扫描 CPU 偏高时，读取 `FUSE recovery counters` 的 `scan_candidates`、`scan_duration_ms`、`attempts`、`successes`、`unsupported`、`failures`，并在相同候选规模下比较。对重启过程采样须在 `systemctl restart sysrunc-fs.service` 后获取**新** FS 主进程及 worker PID，再执行 `perf record -g -p <PID列表>`；systemd 重启会重建 service cgroup，重启前绑定旧 cgroup 的 perf 只捕获旧进程，不能据此判断扫描热点。2026-12-18 的 218 案例中，旧版 `recovery.liveDevice` 对同一次 `RepairMounts` 的每个挂载重复解析宿主 mountinfo；改为每次调用只构造一次存活设备集合后，80 个候选的扫描从约 11–12 秒降至约 5–6 秒，失败数仍为零。复测须核对原 Pod 身份、虚拟读取和 broker FD Store，完整数据见 `RUNTIME_AGNOSTIC_VALIDATION.md`。

   同日后续采样显示 `RunMountHelper` 的 mount namespace 创建仍占显著 CPU。无子挂载的计划可跳过 staging namespace；有子挂载时必须保留原克隆和暂存路径。改动后先在 218 宿主运行隔离的 `TestMountRecoveryPrivileged`，覆盖普通文件、共享 `/proc` 和嵌套子挂载，再用已推送镜像执行完整 FS 重启并核对候选数、失败数、原 Pod 身份及 broker FD Store。revision 112 的 80 候选扫描为 3343/3215 ms，失败 0；perf 采样期间的 13494 ms 不用作正常耗时对照。

   优化崩溃恢复 checkpoint 写入时，保持每秒写入、v1 JSON 可读、临时文件 `Sync` 和原子 `Rename`；不可只凭空闲采样降低频率。先用大 checkpoint 基准比较耗时和分配量，再在 218 核对脏 checkpoint 的版本、容器数与持续更新时间，受控重启后检查虚拟读取和原 Pod 身份。revision 115 的流式编码结果及共享节点 CPU 对照见验收文档。

   非正常退出测试前检查 FS 进程的 `SYSRUNC_FD_BROKER_SOCKET`。缺失时不能为 crash 探针杀死共享 FS 服务。限定范围的 FD 移交测试用独立、有限时长的临时 systemd unit 运行既有 `TestSystemdFDStoreRestart` 二进制，设置 `Restart=on-failure`、`KillMode=process`、`FileDescriptorStoreMax`、`FileDescriptorStorePreserve=yes`。首次进程应带着待处理请求退出，重启进程应通过，结束时 unit FD Store 为空。清理临时 unit/文件。此项只检查 listener 保留，并非完整 FS crash。

   完整 broker crash 的隔离测试在私有 mount **和** PID namespace 内运行 opt-in `TestOCIRealFuseBrokerCrash`，设置 `SYSRUNC_OCI_BROKER_CRASH_INTEGRATION=1`、`SYSRUNC_OCI_PRIVATE_MOUNT_NS=1` 和绝对路径 `SYSRUNC_OCI_RUNTIME`。218 上经 offline-agent 进入宿主，再执行 `unshare -m -p -f --mount-proc --propagation private`。测试隔离 `/run/sysrunc`、`/dev/shm`，启动自己的 broker/FS，只 SIGKILL 此 FS。不能在共享宿主 mount namespace 中运行，也不能为此杀死已安装 FS。私有环境缺 Go 依赖时，在同架构 Linux 构建 seccomp 测试二进制和四个 `sysrunc-fs`/`sysrunc-oci-*` 工具，编译静态 `ociFuseProbe`，复制到宿主 `/tmp`，设置 `SYSRUNC_OCI_TEST_BIN_DIR`。分别用 `/usr/bin/sysrunc` 和 `/usr/local/bin/crun-1.30.1` 执行；要求 OCI PID 不变、重启后虚拟读取成功、恢复成功数大于零且失败数为零。清理二进制，再确认宿主 FS 与原有 Pod。隔离源码测试不能证明共享宿主启用了 broker。

   启用 broker 前，若宿主已有 systemd FD Store，先在临时 unit 中运行 `TestSystemdFDStoreRestart`，让 `SYSBOX_FDSTORE_BROKER_SOCKET` 指向独立测试 broker；要求待处理 seccomp 请求完成且两处 FD Store 最终为空。还要测试 broker 起初缺失、随后启动并重启同一 unit 的恢复路径；不设置 broker 变量再测一次，保护原 systemd-only 路径。

   完整首次 Helm 迁移需要真正从旧 systemd FD Store 和存活 FS 挂载开始的一次性节点。宿主 installer DaemonSet 使用 `hostPID: true` 并将节点 `/` 挂载到 `/host`；218 共享节点上的普通 Pod 不是隔离宿主，不能为了制造初始状态回退其存活 broker。使用独立内层节点或一次性 VM，要求真实镜像入口、待处理 listener、存活 Pod 的虚拟读取，以及最终 broker/systemd FD 数通过。2026-12-17 的 218 隔离 Ubuntu 26.04 VM 已通过本地镜像首次 Helm 迁移，保留两个 listener 和原 FS Pod UID；详见验收文档。那次未在升级期间保持待处理 syscall，也未验证已发布镜像。其他 K3s v1.37 VM 对大本地镜像应使用 overlayfs 而非 `native`，并确认新生成的 containerd v3 模板保留 K3s CNI 二进制及配置目录；安装器重启后检查 Node Ready。

   用真实待处理 listener 覆盖安装器 `stop_sysrunc` → unit/二进制复制 → `start_sysrunc` 顺序时，使用支持 `FileDescriptorStorePreserve=yes` 的隔离 systemd manager：CentOS Stream 9 的 systemd 252 会拒绝，Ubuntu 26.04 的 systemd 259 可用。mount/cgroup namespace 与宿主隔离。以 `KillMode=process`、`NotifyAccess=main` 和 FD Store 保留启动测试 unit，确认一个已保存 listener 且 tracee 尚无结果；通过真实安装函数安装 broker unit 和替换 FS 测试二进制。要求待处理 syscall 返回 `424242`、两处 store 清空、所有安装 unit 活跃。只 stub 无关 sysctl 写入及其他二进制载荷。此项验证组件顺序，不等于完整 Helm 入口或运行中 Kubernetes FUSE 恢复。

   旧 broker 已持有 listener 时，安装器须先停 FS、安装新二进制和 unit、reload 仍在运行的 broker 将所有 listener 复制到 systemd FD Store、核对数量，最后才重启 broker。移交失败须保留旧 broker。前后比较 broker listener 数和 FS Pod 清单。218 本地镜像 Helm revision 66 已用 80 个 listener 验证首次 broker 移交。

   已安装宿主的 FS 非正常重启前，核对 broker unit、PID、保留 listener 数、FS 环境变量、新鲜 dirty checkpoint，以及所有 FS 注解 Pod 的 UID、Ready、重启数。只对 FS service 的 MainPID 发 SIGKILL。要求 systemd 重启 FS、broker PID/listener 数不变、恢复失败数为零，原 Pod 以同一身份恢复虚拟读取和应用响应；30 秒后重复 Pod/service 检查并核对宿主挂载数。

   broker crash 测试前要求 unit 配置 `FileDescriptorStoreMax>0`、`FileDescriptorStorePreserve=yes`，且 `NFileDescriptorStore` 等于 broker 当前 seccomp listener FD 数。记录所有 FS Pod 身份与状态后，只 SIGKILL broker MainPID。要求新 PID 自动重启、listener/FD Store 数相等、FS 恢复失败数为零，原 Pod 的虚拟读取、seccomp 操作和应用响应都正常；30 秒后再比较 Pod。FD Store 未保存全部 listener 时不能杀 broker。218 迁移及已安装节点 crash（含本地镜像 revision 68）结果见验收文档。

   修改 broker 写锁后，运行并发 `list`/`get` race 测试，再用默认 runc/crun 验证新 listener 注册与注销，并在已安装节点重启 broker；218 revision 69 结果见验收文档。同名 listener 替换时，在隔离测试中注入新 FD Store add 失败，要求旧 broker FD 和保存副本继续可用，恢复后替换能成功；共享宿主只用新 runc/crun Pod 验证正常注册，避免扰动 systemd FD Store。218 revision 70 的边界见验收文档。

   对真实 systemd 验证不确定 add 的回滚时，将编译好的 `TestFDBrokerSystemdReplacementRollback` 放在独立临时 unit，配置 `Type=notify`、`NotifyAccess=all`、`FileDescriptorStoreMax>0`、`FileDescriptorStorePreserve=yes`，并把 `SYSRUNC_BROKER_ROLLBACK_TEST_DIR` 设为专用宿主临时目录。要求测试通过、unit 以空 FD Store 成功退出、已安装 broker listener 和原 Pod 不变；清理文件。218 隔离结果见验收文档。

   218 并发注册使用缓存镜像创建具名无 PVC Pod，设置 `hostUsers:false`、FS/seccomp 注解，分别选默认 runc 和 `sysrunc-crun`。服务端 dry-run 须确认未注入 Localhost profile，实际通知由 adapter 配置。集中创建时经 Unix `SOCK_SEQPACKET` socket 查询 broker `{"op":"list"}`，记录成功、失败、p95、最大延迟。所有 Pod 至少 30 秒 Ready、零重启，FS 挂载与 HTTP 200 正常；临时 `exec` listener 退出后 broker listener 与 systemd FD Store 数须相等。只删除具名测试 Pod，要求两项计数回基线，原 FS Pod UID、Ready、重启数不变。218 本地镜像 12 Pod 结果见验收文档。

   早期 218 已安装节点的 FS crash 测试直接暂存源码二进制；后续本地镜像 Helm 升级保留 35 个原 FS Pod，并通过新 crun FS Pod，但复用了已暂存的二进制/unit，不能证明首次安装迁移或已发布镜像。

   Ubuntu 宿主的 `needrestart` 可能因无关 `apt` 操作自动重启没有 FD Store 的旧 broker，从而丢失 listener。宿主包操作前检查 `/etc/needrestart/conf.d/sysrunc-fd-broker.conf` 为此服务设置 `override_rc=0`。安装器即使二进制/unit 未变也要安装该规则，必要时创建配置目录；这样后安装 needrestart 仍能加载。意外重启后 FUSE 挂载健康不能证明 seccomp listener 保留，须比较前后 FD 数。needrestart 的 batch 模式跳过 override 决策，只列候选服务，不能证明自动重启会排除 broker。针对准确服务名和无关服务评估已安装 Perl 规则。完整选择和 apt hook 测试使用[一次性 Ubuntu 26.04 systemd Pod](fixtures/needrestart-isolated-218.yaml)，设置 `hostUsers:false`、`SYS_PTRACE`、AppArmor `Unconfined`，不带 PVC。安装 needrestart、复制宿主 override，启动由复制可执行文件构成的同名假 `sysrunc-fd-broker.service`；运行中 unlink 并替换该文件。无 override 时它应进入待重启服务列表；恢复 override 后应进入延后重启列表。再执行自动模式 needrestart 和小型 `apt` 安装（`NEEDRESTART_MODE=a`），假服务 PID 必须稳定。删除 Pod，核对真实宿主 broker PID/listener 和 FS Pod Ready。这证明包重启选择，不证明真实 broker 崩溃后的 FD 保留。

   若意外 broker 重启时没有 systemd FD Store 保存 listener，FS 重启无法为原容器重建它们。修复 218 一次性测试 Pod 时，保存原 manifest/PVC 名称，逐个重建，要求新 UID、Ready、适用时保留 rootfs 标记、虚拟文件正常及 broker 新 listener。控制器管理的 Pod 由控制器替换。修复后检查全部 FS profile Pod，不能按搜索结果重启无关工作负载。
4. 执行[工作负载检查](references/workloads.md)中的 systemd/Docker 断言。rootfs 层使用同一 PVC 重建后验证持久标记和新 UID。sidecar 启动时 app 首次出现 `StartError`，只有应用重试且 Pod 最终 Ready 才算通过。
5. 对每个目标和工作负载记录通过、失败或未运行。改实现前保存准确事件和 daemon 日志，修复后重跑相同断言。说明证据覆盖源码集成、已安装节点还是已发布制品。

`hostNetwork:true` Pod 的 FS 虚拟网络 sysctl 需单独验证写入边界。默认 AppArmor 若在进入 FS 前阻止写入，使用具名一次性 Pod 的 `Unconfined` profile。通过宿主 network namespace 读取真实值，再向虚拟 `/proc/sys/net/*` **只写回同一个值**。hostNetwork Pod 应在 open 时得到 `Operation not permitted`；独立 network namespace 的 Pod 应可写回并读出；最后核对宿主值。不能提高宿主真实 sysctl。218 结果见验收文档的 hostNetwork write guard。

218 宿主 `hostUsers:false` 的私有网络 sysctl 使用[fixture](fixtures/private-net-userns-sysctl-218.yaml)。确认 Pod network namespace 与宿主不同，且 `/proc/sys` 是 `sysruncfs`。设置 AppArmor `Unconfined`，分别读取并写回 `net.core.somaxconn`、`net.ipv4.ip_unprivileged_port_start`、`net.ipv4.ping_group_range` 的当前值，再读回；核对宿主值不变，Pod UID、Ready、启动时间和重启数 30 秒稳定。默认 AppArmor 若拦截 open，应记为 AppArmor 结果。若要验证虚拟值确实变化而不动宿主，用 `net.ipv4.neigh.default.gc_thresh1`：保存原值、加一、用 shell exit trap 恢复；改变期间读取宿主 network/mount namespace 和另一个 Pod 的同一键，要求只有测试 Pod 看到新值，最后验证恢复。

不能由 L0 推断 L1、由 systemd 推断 Docker，或由普通容器推断启用 FS 的工作负载。分支证据及剩余缺口见 `RUNTIME_AGNOSTIC_VALIDATION.md`。

持续负载对照使用[218 crun 双 Pod fixture](fixtures/steady-crun-load-218.yaml)和[宿主 cgroup 采样脚本](scripts/compare-steady-load.py)。先确认直连 Pod 无 `sysruncfs` 挂载、FS Pod 的目标文件有真实挂载，再用相同次数的 `cat` 读取 `/proc/cpuinfo` 或 `/proc/meminfo`；按空闲、直连、FS、FS、直连、空闲顺序采集应用与 FS 服务的 `cpu.stat` 和 `memory.current`。脚本需显式传入 kubeconfig、offline-agent Pod、两只测试 Pod、RuntimeClass、资源路径与输出 CSV。共享 FS daemon 还服务其他 Pod，报告原始增量与空闲窗口，不能把 daemon 内存或全部 CPU 差值归因于单一 Pod。结束后删除具名双 Pod，核对 broker FD Store 和原 FS Pod。218 高频读取结果见验收文档；这项持续负载测试不等于 systemd 空闲 CPU 检查。218 revision 88 的 proc worker 大响应使用长度头和原始字节；复测时同时覆盖大于 4096 字节的 `/proc/cpuinfo` 与小于阈值的 `/proc/meminfo`，要求真实挂载、长度与处理器条目可读，并对照原始 CSV 的墙钟、应用 cgroup 与 FS daemon CPU。镜像必须推送 CCR 并校验 installer `imageID`、宿主二进制哈希和 `Done.`；只改 FS 时检查原 FS Pod 身份及 broker FD Store。profile 如显示 JSON/base64 热点仍明显，应先核对节点实际运行的 FS 哈希。

比较 runc/crun/youki 性能时，还要比较**不使用 Sysrunc**与经过 Sysrunc OCI adapter 的同一上游运行时。FS 模式与直连若分批测量，要注明差值包含 FUSE 挂载和 FS 准备工作；短命运行时 CPU/RSS 不代表常驻 daemon 或 shim 的负载。218 revision 84 的 OCI 三运行时 FS 模式各完成 30 轮计时与 30 轮 RSS 测量；218 revision 85 已在相同 `sysrunc` snapshotter 下完成 runc、crun、youki 的 Kubernetes 三模式各 5 轮，共 45 个 Pod；FS 模式须在计时后逐个验证 `sysruncfs` 挂载及虚拟读取，原始数据见 [同条件 Kubernetes 对照](data/k8s-sysrunc-matched-218-20261217.csv)。先用 `k3s crictl info` 核对 handler 的实际 `BinaryName`；218 默认 `runc` handler 已经指向 `/usr/bin/sysrunc-oci-runtime`，不能把省略 `runtimeClassName` 的 Pod 当成 runc 直连。分别报告 Kubernetes Pod 创建到 Ready 和直接 OCI `run` 耗时。每个运行时使用相同的缓存镜像、OCI spec、节点和简单命令，先预热，再轮换顺序，重复记录 wall time、user/system CPU 和峰值 RSS。可用[OCI 对照脚本](scripts/compare-oci-overhead.py)测直连和仅经过 adapter 的开销，用[Kubernetes 对照脚本](scripts/compare-k8s-overhead.py)测真实 handler；后者要求预先加载具名直连 handler；crun 直连也应使用与 adapter 相同的 snapshotter，youki 还需专用直连及 adapter handler。测试后清理 RuntimeClass、handler、二进制并恢复 admission 允许列表。Python `wait4` 的子进程可能继承 Python 父进程在 `exec` 前的内存峰值；峰值 RSS 应用 GNU `/usr/bin/time -f %M` 在另一组相同序列中测量。稳定 Pod 内存和 containerd shim RSS 与短时 OCI runtime 进程 RSS 分开。结束后卸载临时 containerd 镜像 snapshot 并删除运行时状态。218 直接 OCI 结果和局限见验收文档；[既有原始数据](data/oci-direct-218-20261217.csv)将高精度时间/CPU 序列与 GNU `time` RSS 序列分列保存。218 新对照数据见[OCI 数据](data/oci-sysrunc-compare-218-20261217.csv)和[Kubernetes 数据](data/k8s-sysrunc-compare-218-20261217.csv)。高频短命的 FS OCI 容器曾在第 12 轮卡于 PID namespace 清理，不能无限等待；保留 PID、内核栈和 FS 日志，停止本轮具名测试并核对原 Pod 后，再评估是否重试。脚本支持 `--runtimes` 与 `--modes`，FS 路径在 Ready 计时结束后验证实际挂载和读取。

验证 youki 0.8.0 与 OCI adapter 时，区分普通 FS 用例、rootfs/PVC 用例和 `hostUsers:false` Kubernetes 用例。218 上无 userns 的 22 个标准与 nested-system FS 用例、rootfs-only 和 FS+rootfs 持久化用例均通过。prep 不应同时将 `/dev/fuse` 声明为 bind mount 和 `linux.devices` 设备。删除带嵌套 `init.scope` 的容器时，部分运行时无法先删除父 cgroup；wrapper 仅在强制删除、当前 OCI state 属于嵌套容器且定位到 `init.scope` 时，才在首次删除失败后移除已为空的子 cgroup 并重试。回归须覆盖 runc、crun、youki 的真实 FUSE 和 rootfs 用例，并确认测试未留下新的 cgroup。官方 youki 0.8.0 未实现 ID 映射挂载，因此不能将无 userns 的 OCI 成功推断为 `hostUsers:false` Kubernetes 成功。记录运行时版本、测试路径和失败原文；只清理本次测试产生且已确认无进程的 cgroup。

测试额外 RuntimeClass 时，只有 CRI handler 确实使用 Sysrunc OCI adapter，才把类名加入 `admission.additionalRuntimeClasses`；此列表默认空。当前不再提供单独的 seccomp 类名单；启用额外类前须核对应用 PID 1 和 `kubectl exec` 均为 `Seccomp: 2`，并用真实 syscall 探针确认通知生效。218 上 youki 0.8.0 经 adapter 的无 userns FS Pod 有 14 个真实挂载且 HTTP 200，但 PID 1 为 `Seccomp: 2`、`kubectl exec` 为 `Seccomp: 0`；因此不能把 youki 的 FS-only 成功视为 exec 受保护，也不能将它列为已通过完整 FS/seccomp 验收的运行时。尝试 `hostUsers:false` 时 kubelet 报 handler 不支持用户命名空间。用具名临时 handler 测试后，删除 Pod、RuntimeClass、宿主二进制和 containerd drop-in，清空 Helm 测试名单，重启 K3s 确认 handler 消失，并对照原 FS Pod 与 broker 基线。详细结果见验收文档。

在 218 验证已安装版本时，镜像须**同时**包含当前源码编译的 `sysrunc-oci-runtime` 和 `sysrunc-oci-prep`，逐一比较镜像、宿主哈希。曾只更新 wrapper，导致宿主旧 prep 仍重复声明 `/dev/fuse`，youki rootfs-only 返回 `EEXIST`。安装后等待 installer 完成标记和 `Done.`，在私有 mount/PID namespace 中以已安装二进制重跑三种运行时的 rootfs-only 与 FS+rootfs；测试用例生成 OCI spec 需要 `runc` 命令，宿主只有 `/usr/bin/sysrunc` 时可在专用临时目录建立链接并将该目录加入测试 PATH。之后创建一个新的默认 handler、`hostUsers:false` FS/seccomp Pod，确认实际 CRI sandbox 的 `binary_name`、注入 profile、真实 FS 挂载、虚拟读取及 HTTP 200，30 秒内身份和重启数稳定。结束后对照升级前原有 FS Pod 的 UID、Ready 和重启数，并确认 broker listener/FD Store 计数回到基线。218 Helm revision 71 的失败和 revision 72 的通过结果见验收文档。

完成已安装版本的 rootfs 聚焦测试后，使用相同私有 mount/PID namespace、宿主已安装的 FS/adapter 二进制和官方运行时，再运行 `TestOCIRealFuseIntegration` 中 runc、crun、youki 的完整子测试。每种运行时应覆盖 11 个 standard、11 个 nested-system、rootfs-only 和 FS+rootfs，共 24 个用例；过滤 containerd-shim/CRI 子测试时须明确记录该边界。测试前后逐项比较原 FS Pod 的 UID、Ready 和重启数，确认服务、broker FD Store 和节点状态，并仅清理本轮具名测试目录。218 revision 72 已安装版本的 72 个用例结果见验收文档。

独立验证 containerd shim/CRI 时，仍须在私有 mount/PID namespace 中启动专用 containerd，使用宿主已安装的 FS、wrapper、prep 和 hook，分别用 runc、crun、youki 创建容器；不要复用共享容器运行时的 socket 或 FS 服务。218 的 K3s 把 `containerd`、`containerd-shim-runc-v2` 放在 `/var/lib/rancher/k3s/data/current/bin`，必要时只在专用测试目录链接并加入 PATH。`oci_cri_real_fuse.sh` 构造的临时镜像必须提供进程 `PATH`；缺少它时 youki 在 sandbox 创建阶段报 `PATH environment variable is not set`，属于测试镜像配置错误。分别确认 shim 的真实 FUSE 结果、CRI 的 sandbox 创建与应用日志，再检查原 FS Pod、broker FD Store、服务和测试 cgroup。218 revision 72 的三运行时 shim/CRI 结果见验收文档。

rootfs 持久化用例须覆盖两种删除时机：第一个容器写出持久标记后用 OCI `kill KILL` 停止，等待 `state.status=stopped`，再 `delete --force`；使用同一 PVC 复建并验证标记后，对仍运行的第二个容器 `delete --force`。原探针会 `sleep(60)`，只在写出结果后直接删除无法覆盖停止后的路径。218 上 `kill TERM` 后 youki 在 5 秒内仍报告 `running`，不能把已发送信号当作停止证据；以 OCI state 为准。三种运行时的这六个停止后/运行中 rootfs 用例已在 revision 72 通过。

持续负载需要区分直连、adapter 空载和 adapter+FS 时，在[三 Pod fixture](fixtures/steady-crun-load-218.yaml)中分别使用 `crun`、无 FS 注解的 `sysrunc-crun` 和有 FS 注解的 `sysrunc-crun`；给 `compare-steady-load.py` 同时传 `--plain-pod` 与 `--plain-runtime-class`，脚本会按空闲、直连、空载、FS、FS、空载、直连、空闲顺序采样，并检查只有 FS Pod 有真实挂载。省略两个可选参数时保留原双 Pod 顺序。218 revision 88 的 cpuinfo/meminfo 三模式原始数据与限制见验收文档；直连 crun 与 adapter 的 snapshotter 仍不同，不能用 Pod 内存基线差值断言 adapter 内存开销。测试后删除三只具名 Pod 并核对原 FS Pod 与 broker FD Store。

需要同 snapshotter 的持续负载对照时，先在专用 containerd drop-in 为上游 runc、crun 建立直连测试 handler，`BinaryName` 分别指向 `/usr/bin/sysrunc`、`/usr/local/bin/crun-1.30.1`，`snapshotter` 均为 `sysrunc`；创建同名 RuntimeClass，重启 K3s 后用 `k3s crictl info` 核对实际加载值。每种运行时分别创建直连、adapter 空载、adapter+FS 三只同镜像、同节点的无 PVC Pod，对 cpuinfo 与 meminfo 用上述脚本各执行 ABCCBA 顺序；报告应用 cgroup 与共享 FS daemon 的原始 CPU 增量和空闲窗口。测试前后保存全部 FS Pod 的 UID、Ready、重启数；结束后删除具名 Pod、RuntimeClass 和 drop-in，重启 K3s 确认 handler 消失，并核对 broker FD Store。218 runc/crun 的同 snapshotter 原始 CSV 与结论见验收文档；youki 的持续负载与 seccomp 边界见下文。

三运行时空闲常驻负载使用[218 同条件流程](references/idle-runtime-matched.md)、[handler drop-in](fixtures/idle-runtime-handlers-218.toml)、[Pod 清单生成器](scripts/generate-idle-runtime-manifest.py)与[采样脚本](scripts/compare-idle-runtime-load.py)。必须核对 Pod 父 cgroup 的计数正向增长、当前 sandbox handler、目标文件有效 FUSE 挂载和 shim PSS；共享 FS daemon 的背景负载不能归因于新增单只 Pod。youki adapter 副本必须与 prep/hook 同目录，缺少它们会使 sandbox 创建失败。218 四个 15 秒窗口的原始 CSV 与限制见验收文档。

隔离 FS daemon 的单容器空闲采样可在 `TestOCIRealFuseIntegration` 中设置 `SYSRUNC_OCI_IDLE_LOAD=1` 并只筛选 `idle-load` 子测试。每种运行时用全新的私有 mount/PID namespace 和 FS 进程，先测三个 10 秒空 daemon 窗口，再验证真实 FUSE 挂载、读取及 OCI exec，测三个 10 秒单容器空闲窗口；采样结束还须复核 OCI state 为 `running`、PID 不变、14 个 FUSE 挂载仍在。CPU 和 PSS 要合计 FS 主进程及 `proc`、`fuse`、`ticker` 三个 worker，并确认窗口内 worker PID 未变化；只测主进程会明显低估总 PSS。使用 `-test.run '^TestOCIRealFuseIntegration$/^crun-1\.30\.1$/^idle-load$'` 这类逐层精确过滤，避免误执行缺少 containerd 前置条件的 shim 子测试。218 对 runc、crun、youki 各两轮的逐窗口原始数据见验收文档；CPU 粒度为 10 ms，PSS 含首次注册留下的 Go 堆，这项直接 OCI 结果不能冒充 Kubernetes 每 Pod 总开销。

比较 youki 与 runc/crun 的持续负载时，先在每只 Pod 核对 PID 1 和 `kubectl exec` 进程的 `/proc/*/status` 中 `Seccomp` 值。218 官方 youki 0.8.0 的 FS Pod 虽然有真实挂载且 PID 1 为 `Seccomp: 2`，exec shell 却为 `Seccomp: 0`；runc FS exec 为 `Seccomp: 2`。因此不能把各自通过 `kubectl exec` 启动的读取循环当作相同安全路径。`compare-steady-load.py` 现在将两个 seccomp 值写进每个工作阶段的 CSV。需要同安全路径复核时，用同镜像的具名 FS Pod，让 PID 1 shell 预先设置 `USR1` trap，在 trap 内运行固定次数的读取；从外部发信号并读取宿主应用及 FS 服务 cgroup 前后计数。先确认两只 Pod 的 PID 1 都是 `Seccomp: 2`、文件有真实 FUSE 挂载，再交替执行。218 runc/youki PID 1 各两段的结果和清理情况见验收文档；共享 daemon 和触发/轮询开销仍限制精确归因。

核对 FS 挂载时不能只搜索 `/proc/self/mountinfo` 中是否出现 `sysruncfs`：旧挂载可能已被覆盖。`compare-steady-load.py` 同时读取目标文件的 `stat -c %d` 设备号，并要求它匹配目标路径的 `sysruncfs` 挂载记录。218 revision 90 的三 Pod 短测通过此检查；其他手工验收也应核对有效挂载。

排查高频虚拟 `/proc/cpuinfo` 读取造成的 FS CPU 时，先在宿主 FS worker 上采样确认热点，再比较相同 Pod 与读取次数下的 FS cgroup CPU、墙钟和 `memory.current`。临时调整 `GOGC` 会重启 FS；重启后的首段混入挂载恢复成本，应单独记录。218 的 `GOGC=200` 现场实验未证实稳定收益，不能直接改默认值；原始逐段数据见 [`fs-gc-cpuinfo-218-20261218.csv`](data/fs-gc-cpuinfo-218-20261218.csv)。实验结束必须移除临时 drop-in，核对原 FS Pod 身份、Ready、重启数、虚拟读取及 broker FD Store。

修改 CPUinfo 内容组装后，用 72 CPU 块的基准记录 `ns/op`、`B/op` 和 `allocs/op`，再用 218 同一具名 FS Pod 对比升级前后每段 1000 次读取的墙钟、FS 服务 cgroup CPU 和内存。检查 CPUinfo 字节数与 processor 条目，并核对真实挂载、镜像 digest、installer `imageID`/`Done.`、宿主 FS 哈希、原 Pod 身份和 broker FD Store。218 revision 91 的内容组装优化及逐段数据见 [`fs-cpuinfo-stream-218-20261218.csv`](data/fs-cpuinfo-stream-218-20261218.csv)；现场分批测量不能代替隔离因果验证。

还要测单核配额视图：宿主 CPUinfo 很大时，结果缓冲区不应按宿主完整长度分配。218 revision 92 的最终版在 72 CPU 合成输入下，单核基准为 1792 B/op、1 alloc/op；真实 1 CPU Pod 升级前后均输出 1550 字节和 1 个 processor，原有 FS Pod 与 broker listener 未变化。最终镜像及 SHA-256 见验收文档。

排查 reaper 空闲 CPU 时，先用 `perf record -g` 确认 `reapAdoptedContainerChildren` 占比和当前 FS 线程数，再运行 `go test ./internal/nsenter -run '^$' -bench '^BenchmarkReapAdoptedContainerChildrenIdle$' -count=3`。当前实现用不领取子进程的 `waitid(..., WNOWAIT)` 跳过无退出子进程时的全线程扫描；必须保留探测失败时的完整扫描，并验证 `TestHasExitedChildDoesNotClaimIt`、`TestReaperDoesNotClaimRecoveryChild` 与真实 FUSE 的 foreground cleanup。218 在私有 mount/PID namespace 跑预编译的 `TestOCIRealFuseIntegration` 时，测试会用 `runc spec` 生成 OCI spec；宿主仅有 `/usr/bin/sysrunc` 时，在具名测试目录建立 `runc -> /usr/bin/sysrunc` 链接并加入测试 `PATH`，结束后删除。rev119 的基准、52 个真实 FUSE 用例和 perf 结果见 `RUNTIME_AGNOSTIC_VALIDATION.md`；相对 perf 占比下降不等于共享服务总 CPU 必然下降。

短命容器高频回归使用同节 `compare-oci-overhead.py` 的三运行时、3 轮预热和每阶段 30 轮。218 上先在宿主 mount namespace 执行 `k3s ctr -n k8s.io images mount --rw`，确认具名 rootfs 的 `/bin/true` 存在，再创建私有 **mount** namespace 运行脚本；若在私有 namespace 内调用 `ctr images mount`，`ctr` 可能返回路径而测试进程仍看到空目录，随后报 `/bin/true: no such file or directory`。测试完成后回宿主执行 `ctr images unmount`，检查具名 OCI 进程、工作目录、原 FS Pod 和 broker FD Store。rev119 的 180 条通过记录见验收文档及 [`OCI CSV`](data/oci-reaper-waitid-218-20261218.csv)。

改动 reaper 的 `waitid` 探测时，还应在支持 `CLONE_NEWPID` 的特权宿主运行 `TestReaperClaimsExitedChildInNestedPIDNamespace`：预编译 `fs/nsenter` 测试二进制，经具名 offline-agent 进入宿主视图，设置 `SYSRUNC_REAPER_PIDNS_INTEGRATION=1` 并精确筛选该用例；测试验证退出的跨 PID namespace 子进程被发现和领取。218 连续 20 次通过见验收文档。普通本地环境缺少命名空间权限时由用例显式跳过，不能把跳过当作跨 namespace 验证。结束后删除具名测试二进制。

受控重启或 SIGKILL **共享宿主 FS** 前，在宿主视图运行 `scripts/check-recovery-preflight.py`，并确认输出 `problems=[]`、checkpoint 版本为 1、broker FD Store 有当前 listener、FS 进程设置了 `SYSRUNC_FD_BROKER_SOCKET`。脚本对账 checkpoint 容器设备号与 `/proc/self/mountinfo`，还拒绝未入 checkpoint 的挂载或非空路径；返回非零时先排查具名遗留测试资源，不执行故障注入，也不自动卸载未知挂载。218 曾有旧短命 OCI 测试遗留断开的 FUSE 挂载，导致共享 FS 崩溃后循环启动失败；确认无活进程、无 CRI 容器且不在 checkpoint 中后，只卸载该具名挂载，FS 才恢复。完整证据及恢复顺序修正见验收文档。此预检只保护受控测试；非预期崩溃仍需按启动日志处理。

排查 `/proc/sys/kernel/hostname` open 延迟时，用具名、无 PVC 的 FS Pod 确认 `/proc/sys` 是有效 `sysruncfs` 挂载及进程 seccomp 状态；将 [`fuse-open-read.c`](scripts/fuse-open-read.c) 编译为静态探针，对 hostname、只读 `ostype` 和普通文件分别测 open/close 与 open/read/close。218 revision 92 的 hostname open 均值仍约 19 ms，详见验收文档。若改用 UTS namespace 直接读取 hostname/domainname，必须验证目标 Pod 的 `hostUsers:false`、实时改名、不同 Pod 的隔离和 bind mount 覆盖；seccomp 虚拟 open 快路径须逐次检查目标进程的 mountinfo，覆盖存在时交回内核路径。rev95 曾因忽略 bind mount 返回错误名称，rev96 修复后复测通过；数据见验收文档。installer 升级会删除 `runtimeClassName: sysrunc` 的一次性 Pod；需要同一 Pod A/B/A 对照时，使用经确认能启用真实 FS 的默认 handler 测试 Pod，在每次升级后复核 UID、重启数、挂载和 hostname。218 revisions 96→97→98 已用同 UID 的 `hostUsers:false` Pod 测到修复版约 0.6–0.7 ms、旧版约 18.6 ms，详见验收文档。还要观察已有 systemd Pod 的 hostname 读取、PID 1 和 `systemd-resolved` CPU。测试后删除 Pod，核对原 FS Pod 与 broker FD Store。

## 无 rootfs 持久化的 overlayfs 分流

验证 snapshotter 分流时，分别创建无 rootfs 注解、`rootfs-rw-layer=false`、启用 FS 但无 rootfs，以及 PVC rootfs 工作负载。前三种的镜像根目录应为内核 overlay（无父层时可为 bind），不可存在对应容器根目录的 `fuse-overlayfs` 进程；FS 开启时仍允许虚拟 `/proc` 的 `sysruncfs`。PVC rootfs 保留 FUSE，嵌套 snapshotter 保留物化加 bind。按 container ID 核对进程，不以共享 FS daemon 是否存在判断结果。

源码挂载回归可将 `snapshotter` 测试编译为静态二进制，在私有 mount namespace 中设置 `SYSRUNC_OVERLAY_INTEGRATION=1`，执行 `TestKernelOverlayIntegration` 和 `TestPersistentOverlayIntegration`；标准快照套件使用 `-test.root -test.run '^TestOverlayFS$'`。内层测试须进入目标容器的 user、mount、PID namespace，并再次创建私有 mount namespace，临时目录放在实际数据盘文件系统上。这些测试不能替代已发布镜像的 Kubernetes 验收。新版本 Kubernetes 验收还须覆盖 `hostUsers:false`、镜像声明 `VOLUME` 的 CRI 路径，检查原生 ID 映射参数处理。
