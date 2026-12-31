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
