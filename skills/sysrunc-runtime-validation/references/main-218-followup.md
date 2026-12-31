# 218 main 验收三个问题复查（2026-12-31）

本记录承接 [main 首轮验收](main-218-validation.md)，保留首轮失败结论和原始证据，不用后续成功覆盖首次异常。

## 1. 直接 Pod 只填 storage：已修复

原因：Pod admission 只调用 rootfs 注入函数，没有调用 workload admission 使用的 PVC 准备函数。因此控制器支持自动创建 PVC，直接 Pod 却必须先有 volume。

修复：

- 直接 Pod CREATE 先完成 Pod/rootfs/路由验证，再按 size 和 storage/volume 创建或复用 PVC，回填卷名及 rootfs 注解。
- storage/volume 至少一个；volume-only 必须存在；已有卷同容量不重复创建或更新；存储类冲突拒绝。
- Pod mutating webhook 的 sideEffects 改为 NoneOnDryRun，创建及扩容向 Kubernetes API 传递 DryRunAll。
- 控制器生成且已指定 volume 的子 Pod、ReplicaSet 和 Job 继续使用上层准备好的卷，不重复扩缩容，避免 PVC 经外部扩容后旧模板 size 导致子 Pod 启动被拒绝。
- 存活 Pod UPDATE 保留原有行为，不支持以修改 Pod 注解替换根盘。自动生成的 volume 名称应保存，删除后复用该 PVC 时显式填写 volume。

218 现场验证（真实 CSI 存储）：

1. 直接 Pod 只填 size=1Gi 和 storage，自动创建 PVC，Bound，应用 Ready。
2. 根目录为持久化 FUSE overlay，`df` 约 1Gi；写 `/root/marker`。
3. 重复 apply 不增加 PVC 数量，PVC UID 不变。
4. 删除应用后，独立普通 Pod 挂载同一 PVC，在 `rootfs/app/upper/root/marker` 读到标记。
5. 不填 storage、仅指定原 volume 重建应用，读回同一标记。
6. server dry-run 返回注入结果，但 PVC UID 集合不变；缺少两个选项、不存在的 volume、存储类冲突均正确拒绝。

新增单元测试覆盖自动创建、复用不写 PVC、dry-run、不合法 Pod 不创建 PVC、控制器子 Pod 及子控制器不重复扩缩容；原有 admission 测试通过。

原始证据：`direct-pod-test.log`、`direct-pod-final3.log`、`direct-dryrun.json`、`direct-final3-before.json`、`direct-final3-after.json`、`controller-recreate-result.json`、`admission-final-tests.log`。

## 2. 在线扩容丢标记：复现并定位到存储扩容链路，未修复

对照结果：

| 用例 | 结果 |
| --- | --- |
| Sysrunc rootfs 写标记后立即从 1Gi 在线扩到 2Gi | 再次复现标记丢失，PVC UID 不变 |
| Sysrunc rootfs 已写文件并 sync，直接 patch PVC，未修改 Deployment | 扩容过程中原 Pod 被替换；新 Pod 仍读到文件 |
| 普通 Pod，无 Sysrunc 注解，Seccomp 0，PVC 直接挂 `/data`，写文件后立即扩容 | 同样发生 Pod 替换，`/data/marker` 丢失 |

第三个用例的 `/data` 是 `/dev/longhorn/...` 上的原生 ext4，不是 Sysrunc rootfs/FUSE 视图。它没有调用 Sysrunc disk 注解处理。因此已排除“只有 Sysrunc rootfs 注入或 admission 扩容逻辑才导致该现象”的假设。

现场同时观察到 Longhorn NodeExpandVolume/resize2fs 失败，日志要求先执行 `e2fsck -f`；CSI 随后报告 staging mount 无效并重新发布挂载。具体导致未同步数据丢失的底层机制仍需沿 Longhorn、块设备及 ext4 日志继续定位，不能仅凭对照断言某一条代码有缺陷。

本轮未修改共享 Longhorn 配置、未对在用卷运行 fsck、未将 sync 对照通过当作在线扩容验收通过。当前已验证的操作流程仍是停止工作负载、确认退出、扩容、再启动并核对数据；关键数据应有独立备份。

另发现并修复控制器缩放问题：外部扩大 PVC 后，旧 ReplicaSet 模板的 size 会触发 workload webhook 的缩容拒绝，导致 Deployment 缩容停滞。K3s 控制器日志明确报告 `PVC ... cannot be shrunk`；本次增加子控制器复用逻辑，避免重复扩缩卷。该修复不等于修复底层存储丢数据。

原始证据：`k3s-followup.log`、`expand.log`、`expand-result.json`、`disk-check-inspect.log`、`expand-isolate.log`、`plain-expand.log`、`plain-expand-result.json`、`plain-expand-pod.json`、`events.txt`、`longhorn-manager.log`、`longhorn-csi.log`。测试失败日志完整保留，卷全部保留。

## 3. 真实 OCI/FUSE 集成测试：夹具已修复，全套通过

| 原失败 | 确认原因与修复 |
| --- | --- |
| nonblock | 旧测试要求 hostname FD 为 memfd；openat 通知路径已移除。现在校验原 proc FD 路径、O_NONBLOCK、读取和 journald epoll 行为 |
| nested sysfs | 旧测试要求 umount2 被拒绝且新 sysfs 自动带 FUSE 子挂载；当前 mount/umount2 为原生行为。现在在独立子 mount namespace 验证卸载成功，新 sysfs 保留只读标志和正确网络视图，原有 14 个 FUSE 子挂载仍检查 |
| containerd-shim | 夹具生成的 OCI 缺少私有 cgroup namespace，被现行系统容器策略拒绝；添加 `--with-ns cgroup:`，并记录 adapter stderr，保留严格校验 |
| containerd-CRI | 夹具假设每个 handler 都有 wrapper；当前只有默认入口是 dispatcher。修正为默认入口装配 routes，第三方配置保持原值，FS 的 crun 选择经默认入口的路由注解完成；规范化 containerd 重载时 null/空列表的等价表示 |

在 218 独立 mount/PID namespace 实跑 `TestOCIRealFuseIntegration`，包括 runc/crun、rootfs-only、FS+rootfs、containerd-shim 和 containerd-CRI，最终 **PASS**。中途一次执行随旧 installer Pod 升级终止，退出 137，该次不算通过；升级完成后重新运行的完整日志通过。没有绕过策略或跳过失败子用例。

原始证据：`oci-first.log`、`oci-second.log`、`oci-interrupted.log`、最终 `oci-real-fuse.log` 与 `run-oci.log`。

## 镜像与交付

- 最终镜像：`ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc-experiment:v0.1.13-main-218-diskfix-20261231-3`。
- Digest：`sha256:2d00ff03c50da2ba6550274d88d19fa273a28b9599af69c8e28d5ffc18d7841d`。
- 基于 `main/e63065d` 加本次修复构建；镜像内版本字段仍为该构建基线，具体代码以本次提交为准。
- 本轮运行时代码仅修改 admission；OCI 修改均为测试夹具。宿主测试 release 更新到最终镜像，内层安装未更新，不能将宿主 Pod 新增的创建能力宣称为内层现场已验收。
- `make test` 通过，最终 admission 回归通过，shell 语法及 `git diff --check` 通过。
- 原始数据保存在仓库外；只提交脱敏说明、代码和可复用测试。

## 收尾

最终镜像的直接 Pod 自动创建、独立读卷、重建持久化检查全部通过；旧 1Gi 模板配合已扩容 2Gi PVC，Deployment 缩到零再恢复也通过。宿主测试 release revision 184 为 deployed，安装器完成，宿主 K3s 未重启。验收工作负载已清理，PVC UID 集合不变；隔离外层保持 Ready。完整恢复预检 `checkpoint_containers=4`、`known_mount_paths=4`、`problems=[]`，broker FD Store 回到 4。收尾证据为 `controller-final.log`、`cleanup.log`、`preflight-final.json`、`helm-final.txt`、`services-final.txt`。

当前结论是两项修复通过，在线存储扩容丢数据仍未解决；不宣称三个问题全部关闭。

## 4. 在线扩容后续定位与修复验证（2026-12-31）

本节补充第 2 节的定位结果，保留此前丢数据的失败记录。

### 已确认的危险路径

此前 PVC 的 `managedFields` 显示，面板以 `w7panel` 身份写入了 `storage.w7.cc/resize-*` 注解。`resize-pods` 保存的原 Pod 与失败用例一致。现场 PVC webhook 指向面板 agent；对应面板源码在收到 Longhorn PVC 增容时回退真实请求容量，创建自定义扩容任务。

该任务依次执行：记录挂载信息 → 对仍在使用的卷执行 `forceDetach=true` → 扩容 → 恢复绑定 → 删除原 Pod。强制分离前没有等待应用退出及文件系统正常卸载。先前将问题笼统归于 Longhorn 扩容链路不够准确：已发现面板在原生 CSI 之前插入的危险拔盘流程。普通卷同样丢数据的现象不能据此认定为 Longhorn 原生在线扩容缺陷。

### 修复及范围

面板 `common/service/k8s/webhook/pvc.go` 已修改：新请求保留目标容量，交给 external-resizer、Longhorn CSI 与 kubelet 扩容，不再生成强制拔盘任务；清理已结束的旧任务注解，保留其他注解。已有活跃任务仍保留原恢复处理，不能宣称修复会自动中止此前已开始的危险任务。

本轮不修改 Sysrunc 运行时代码。面板 webhook 和 Longhorn 控制器相关测试通过，包括新请求、不干扰历史活跃任务、拒绝冲突目标、清理已结束任务状态。

### 218 隔离验证

仅对本次隔离 namespace 的 PVC 更新排除面板 webhook，验证原生 CSI 路径；其他 namespace 保持原行为。该现场配置验证了修复所选择的扩容路径，不能等同于新面板镜像已在集群运行。

| 场景 | 结果 |
| --- | --- |
| 原失败普通 PVC，2Gi → 3Gi，写入后不手动 sync | 同一 Pod UID、同一 PVC UID；标记及 8MiB 随机文件 SHA-256 保留，实际容量约 3Gi |
| 原失败 rootfs PVC，2Gi → 3Gi，写入后不手动 sync | 同一 Pod UID、同一 PVC UID；FUSE 根目录约 3Gi，标记及 8MiB 随机文件 SHA-256 保留 |
| 修改 `rootfs-disk-size`，3Gi → 4Gi | 注解触发的正常工作负载更新完成；同一 PVC，原标记和新写文件全部保留，根目录约 4Gi |
| 缩容至零、等待退出、恢复副本 | 新 Pod 读回两个标记和两个随机文件的相同校验和，随后观察至少 30 秒 |

CSI 日志确认 `ControllerExpandVolume` 与 `NodeExpandVolume` 成功。未执行 fsck、未删除或重建 PVC、未改 Longhorn 共享配置、未重启共享 FS。测试结束删除本轮应用 Deployment，保留全部 PVC 并比对 UID 集合。

原始证据在仓库外：`native-test.log`、`native-plain-result.json`、`native-rootfs-result.json`、`annotation-test.log`、`annotation-result.json`、`csi-final.log`、`panel-tests-final.log`、`cleanup.log`。

共享面板发布会超出原先“仅隔离实例、不要改其他生产工作负载”的范围，须在镜像准备完毕后确认发布范围；此处不宣称整个集群已消除旧扩容路径。

待发布的面板修复镜像：`ccr.ccs.tencentyun.com/afan-public/w7panel-dev:v1.1.97.72-pvc-native-20261231-2`，推送 digest 为 `sha256:1fc54de3c90046f117e1f64486fb0ac7790bf0fe185d26f9dc3e2bddd6c7573b`。已按面板仓库要求先构建前端，再通过 Makefile 构建推送；这不是 Sysrunc 镜像。

## 5. 按 Sysrunc 请求来源生效（2026-12-31）

用户进一步要求“Sysrunc 来的都绕过”。本节取代上一节待全局发布方案：不升级共享面板镜像，仅对 Sysrunc 发起的 PVC 更新启用原生 CSI。

- 用 API Server 已认证的 `request.userInfo.username` 精确匹配 Sysrunc admission 的 ServiceAccount，不按目标 namespace、Pod 名称或可自行填写的 PVC 标签识别。
- 在面板主 webhook 和 jobs webhook 添加 `native-sysrunc-pvc-resize` 条件：可信账号发起 core/v1 PVC UPDATE 时跳过面板接管。目标可以是任意 namespace；其他账号、其他资源和 CREATE 请求继续走原规则。
- 删除上一轮仅针对隔离 namespace 的 `sysrunc-resize-native-validation` 条件，避免普通账号在该 namespace 也绕过。
- Helm 源码增加 `webhook.nativePVCResizeUsers`，默认包含标准 Sysrunc admission 安装身份；自定义安装 namespace/ServiceAccount 时填写实际完整身份，空列表关闭排除。已知身份只代表该安装；不会自动信任其他 namespace 的同名账号。
- 收回上一轮面板源码中未发布的全局原生扩容修改，普通 PVC 控制器逻辑保持原样。上一节的全局修复镜像不用于本方案。

验证：CEL 测试覆盖三个目标 namespace、可信身份、其他账号、其他 namespace 的同名账号和非 PVC 请求；webhook/Longhorn 相关测试通过。Helm 渲染确认两个入口具有相同条件。现场 server dry-run 对同一 PVC 增容：普通管理员仍返回旧容量及 pending 任务，Sysrunc 身份通过 UPDATE 保留新容量且不创建任务；dry-run 后真实 PVC 容量不变。最初用 PATCH 模拟 Sysrunc 被现有 RBAC 拒绝，改用 admission 实际使用的 UPDATE 验证通过，未扩大权限。

规则已直接应用到 218，不需要重启面板、agent 或 Sysrunc。原始配置备份、dry-run 结果和真实扩容日志继续保存在仓库外。后续升级须使用包含本节规则的 Helm chart；旧 chart 可能覆盖现场条件。

真实 Sysrunc 注解路径复验通过：复用同一 rootfs PVC，将 `rootfs-disk-size` 从 4Gi 改为 5Gi，Sysrunc admission 发出的 PVC UPDATE 立即保留 5Gi 目标，未生成 pending/detaching 等任务；CSI 完成后容器根目录约 5Gi。历史两个标记、新标记和 8MiB 新随机文件 SHA-256 全部保留；Pod 最终 2/2 Ready、restart 0，稳定观察 30 秒后清理测试 Deployment，原 PVC UID 不变。原始证据为 `source-real-test.log`、`source-real-result.json`、`source-update-dryrun.log`、`sysrunc-source-tests.log`；空名单 Helm 渲染也验证通过。

## 6. 手动安装 Sysrunc chart 1.0.3 后复验（2026-12-31）

结论：安装完成、基础 FS 正常，但不能判为全功能通过。当前手动安装配置与此前验收配置有两项关键差异：`snapshotter.enabled` 和 `installer.shimProxy` 均从 true 变为 false。

安装身份：release revision 185，chart/appVersion 1.0.3，镜像 `ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:v1.0.3`，实际 imageID digest 为 `sha256:4174482331b18f1284e3a096f80293b24cbb2aa6f5a6632a183db63d65411926`。installer 输出 Done，installer/admission Ready，宿主 FS、OCI adapter、admission 二进制 SHA-256 与镜像内文件一致。`sysrunc`、`sysrunc-fs`、`sysrunc-fd-broker` active；snapshotter 未启用。安装日志显示本次手动升级主动重启了宿主 K3s；本轮验证没有主动重启服务。

| 验证项 | 结果 |
| --- | --- |
| 普通 Pod 新建及读写 | 通过，无 SCMP_ACT_NOTIFY |
| 默认运行时和 crun 的 FS Pod | 通过，256Mi 内存视图、proc/sys FUSE 挂载及读写正常；真实 OCI 只通知 sysinfo |
| storage 自动创建 PVC、重复使用原 PVC | 通过，真实 Longhorn PVC Bound，无重复创建 |
| Sysrunc 发起的扩容与普通请求区分 | 通过，普通请求仅 dry-run，仍进入原任务流程；真实 Sysrunc 请求保留新容量，不创建扩容任务，CSI 容量从 1Gi 变为 2Gi |
| rootfs 数据持久化 | **失败**：snapshotter 被关闭，根目录是宿主 overlay，容量约 877Gi，而非 PVC。Pod 更新后标记及随机文件消失，说明写入从未落在 PVC rootfs 上；不能当作此前在线扩容的同一种故障 |
| 内层新建 FS Pod | **失败**：sandbox 创建报 `fork/exec /usr/local/bin/containerd-shim-runc-v2: no such file or directory`，内层路径实际缺失。当前 shimProxy 已关闭，旧内层启动链路仍引用该路径 |
| 缺少 storage/volume、volume 不存在 | server dry-run 均正确拒绝 |

未改变用户手动安装的配置。继续使用持久 rootfs 需启用 snapshotter；既有内层 shim 代理部署需要恢复对应代理配置并验证内层启动链路。仅恢复开关不能代替复验，本次没有宣称这两项已修复。

本轮应用与内层测试 Pod 已清理，全部 PVC 保留且 UID 集合一致。外层仍为原 UID、3/3 Ready、restart 0；本轮 installer/admission 无新增重启。清理后的恢复预检 `checkpoint_containers=4`、`known_mount_paths=4`、`problems=[]`。

原始证据保存在仓库外：`installer.log`、`host-details.txt`、各测试 Pod 的 OCI JSON、`validate.log`、`rootfs-pods-live.json`、`rootfs-app-oci.json`、`inner-events.json`、`inner-shim.txt`、`finish.log`、`preflight-final.json`。Helm values 含现场配置，只保存于仓库外，不提交。

## 7. shim 代理的外层停止生命周期验收（2026-12-31）

现场已安装 chart/appVersion 1.0.8，宿主 FS 启用 `--shim-proxy`，snapshotter active。本次未发布镜像、升级 release 或重启共享 FS，仅将已有隔离 K3s Deployment 从 1 缩容到 0，确认退出后恢复为 1；所有 PVC 保留。

- 停止前新建内层 FS 探针，128Mi 限额对应 `MemTotal: 131072 kB`，应用进程和其代理 shim 均为 `Seccomp: 0`。宿主检查确认应用 cgroup 位于外层容器 cgroup 之下，shim 进入外层 PID namespace。
- 记录外层容器 cgroup 及其子树的 84 个进程，保存 PID 与启动时间，避免 PID 重用造成误判。缩容后首次零残留采样约为 6.77 秒：84 个原进程全部退出，整个 cgroup 子树无剩余进程；随后持续停止 30 秒，再次检查仍为零。外层 Pod 对象已删除。
- 恢复副本后，外层新 UID 最终 3/3 Ready、全部容器 restart 0，原 rootfs 标记可读，目标 PVC UID 不变。内层探针自动重启，仍为 `Seccomp: 0`，128Mi 视图正确。清理探针后再观察 30 秒，内层全部非 Completed Pod Ready。
- 恢复初期，内层 Node 地址短暂保留旧外层 IP，导致 `kubectl exec` 出现 kubelet 证书地址不匹配；Node 地址随后自动更新，exec 恢复。metrics-server 与 local-path-provisioner 启动阶段出现额外重试，最终均恢复 Ready；未修改证书校验或手工改 Node 地址。
- 前后恢复预检均为 `problems=[]`，最终 `checkpoint_containers=4`、`known_mount_paths=4`；宿主 FS、FD broker、snapshotter 均 active。

结论：本次正常缩容停止路径通过。代理避开外层 seccomp 继承后，内层进程仍随外层容器停止，不会因宿主代理启动而继续存活。本次未覆盖宿主断电、强制删除或仅重启 containerd 的行为。

原始进程基线、停止采样、前后 Pod/PVC 对象与恢复预检保存在仓库外，文件包括 `processes-before.json`、`stop-samples.json`、`outer-final.json`、`inner-probe-after.json`、`inner-pods-final.json`、`pvc-before.json`、`pvc-after.json`、`preflight-final.json`。

## 8. 独立 shim 代理与 notify 来源分流移除（2026-12-31）

代码提交 `e0e7616` 将代理拆为独立宿主服务；`8bc9a8b` 将代理覆盖范围扩展到内层使用 runc v2 shim 的所有 Pod 与 sandbox，并移除 notify 内外层分类和来源指标。非 start 的 shim 生命周期调用保持原生路径；sysinfo 虚拟化、快照缓存及 FUSE 视图缓存保留。显式设置的内层 seccomp 策略继续生效。

使用项目 Makefile/Dockerfile 构建并推送镜像 `ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:v1.0.9-shim-proxy-20261231-1`，digest 为 `sha256:d0da773e4ee43c736a7d81d84d01317cd865043ba225e568f3251b6864b8ec23`。218 宿主 release revision 187 为 deployed，chart/appVersion 为 `1.0.9-shim-proxy-20261231-1`；installer 实际 imageID 匹配。隔离 K3s 的内层 Chart 和外层引导配置同步更新为同一候选镜像。

### 实际验证

| 项目 | 结果 |
| --- | --- |
| 独立服务及旧实例迁移 | 宿主 FS、shim 代理为不同进程，FS 无 `--shim-proxy` 参数；升级前的活外层身份迁移成功，随后新外层由 OCI hook 注册 |
| 内层普通/FS Pod | 新建、exec、删除通过；无显式策略时应用 `Seccomp: 0`，FS 视图为配置的 96Mi |
| 显式 seccomp 策略 | `RuntimeDefault` 应用为 `Seccomp: 2`、单个过滤器，未丢弃用户策略 |
| 网络 | FS 与普通 Pod 双向 Pod IP HTTP 成功，集群 DNS 正常；各自保留独立 netns |
| cgroup 和资源限制 | 均位于外层容器子树，`memory.max=100663296`、`cpu.max=10000 100000`；5 秒忙循环仅使用约 0.51 秒 CPU 并发生节流 |
| 内存超限 | 两类 Pod 申请并触碰 256Mi 时均触发 `OOMKilled`，随后恢复 Ready；这是主动故障注入导致的重启 |
| 代理单独重启 | FS PID 不变，既有探针 PID/启动时间及 HTTP 服务保持，新普通 Pod 创建通过 |
| FS 单独重启 | 恢复预检通过后执行；代理 PID 不变，既有探针进程保持，新 FS Pod 创建通过 |
| 外层停止 | 停止前 24 个内层 shim 均为 `Seccomp: 0`；缩容后首次零残留采样约 3.54 秒，90 个相关进程全部退出，再观察 30 秒仍无残留 |
| 外层恢复和持久化 | 新外层 3/3 Ready，rootfs 标记保留、PVC UID 不变，内层系统组件全部 Ready；地址同步后 exec 正常 |
| 真实 OCI 和 FUSE | 外层只有 sysinfo 的 SCMP_ACT_NOTIFY；恢复后的既有内层 FS 应用 `Seccomp: 0`、14 个 FUSE 子挂载及 512Mi 视图正确 |
| sysinfo 缓存 | 外层 1000 次调用全部成功、始终返回 8Gi 限额；999 次命中、1 次缺失，耗时约 0.144 秒；拒绝数为 0，采样期间所有通知排队落在 1ms 桶内 |

内存测试最初按“仅 exec 子进程退出”读取旧容器 cgroup，实际 kubelet 的组 OOM 行为销毁了该 cgroup，导致测试脚本报错。改为核对 Pod 的 OOMKilled 状态及保留的 Pod 父 cgroup 事件后确认限制生效；服务重启测试使用 OOM 恢复后的新进程基线重新执行，通过结果不混用旧 PID。

### 性能与收尾

同节点、同 rootfs 和上游运行时，各版本对 runc/crun 预热 5 轮、计时 100 轮、RSS 100 轮。全部通过重构性能门槛：

| 运行时 | 启动墙钟 P99，旧→新 | CPU 中位数，旧→新 | RSS P95，旧→新 |
| --- | --- | --- | --- |
| runc | 375.02→385.99 ms | 200.10→195.44 ms | 12672→13548 KiB |
| crun | 207.90→194.28 ms | 110.07→108.70 ms | 12484→13548 KiB |

收尾期间 10 秒采样：FS 服务使用约单核 8.49%，主进程 RSS 143996 KiB；独立代理 CPU 增量为 0，RSS 8980 KiB。该窗口含测试收尾操作，不作为长期空闲负载结论。

测试 Pod 均已清理，全部测试流程未删除 PVC。最终恢复预检 `checkpoint_containers=8`、`known_mount_paths=8`、`problems=[]`，容器及挂载计数与升级前预检相同；FS、独立代理、FD broker、snapshotter 均 active。内层安装触发一次外层 K3s 容器重启，生命周期测试另主动重建一次外层 Pod，均为本次操作导致；没有把这些记为零重启升级。

源码 Go 测试、39 项部署 Bats、Helm host/nested/显式关闭渲染及构建通过。原始 Helm 配置、OCI JSON、镜像发布日志、进程/cgroup 基线、OOM 证据、服务重启日志、性能 CSV 与恢复预检均保存在仓库外。此次未验证第三方非 runc v2 shim 的代理，也未进行宿主断电或强制删除测试。
