# main 合并后 218 验收（2026-12-31）

后续对三项失败的定位与修复见 [三个问题复查](main-218-followup.md)，本页保留首轮验收结论。

## 版本与结论

- 代码：`main` 的 `cd96185`，合入 OCI adapter 分支；本轮没有修改运行时二进制源码。
- 镜像：`ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc-experiment:v0.1.13-main-218-20261231-1`。
- Digest：`sha256:93211cb917a94658e70f793ed22b4f9e7a572051fc6e11aab73905b66d1de554`。
- 按项目 Makefile/Dockerfile 构建、推送，宿主及隔离内层安装同一版本；核对安装器完成和宿主二进制哈希。
- **结论：主体运行路径通过，但不能判定全部功能验收通过。** 首次在线扩容后标记丢失尚未定位；直接 Pod 的 disk 注解与控制器行为不一致；真实 OCI 集成套件有失败。
- 原始日志、配置、对象 UID、运行身份、指标和快照保存在仓库外；下述原始文件名用于对应证据，不包含现场资源清单。

## 已通过的范围

| 范围 | 实测结果 | 原始证据 |
| --- | --- | --- |
| 源码与构建 | `make test`、36 项 Bats、`make chart` 的宿主/内层渲染通过；镜像构建推送成功 | `go-test.log`、`bats.log`、`chart.log`、`build-push.log` |
| 升级 | 宿主 containerd 配置前后相同，K3s 未重启；FS、broker、snapshotter、Sysrunc 服务 active | `containerd-before.toml`、`containerd-after.toml`、`services-final.txt` |
| 运行时路由 | 默认、显式 runc、显式 crun：普通 Pod 与 FS/systemd Pod 可用；实际 OCI 及固定上游路由核对 | `host-oci.json`、`pinned-routes.json` |
| systemd | 三种路由下 running，无失败 unit，journald/ssh 正常，cgroup2 可写；runc/crun 30 秒稳定窗口通过 | `systemd-*-checks.txt`、`systemd-stability.log`、`systemd-crun-stability.log` |
| TTY | runc/crun 的 24×80 → 40×100 resize 通过 | `tty-runc.log`、`tty-crun.log` |
| Docker | runc/crun 下拉镜像、无网络运行、bridge DNS、外部 HTTP/HTTPS、发布端口均通过；保留 PVC 重建父 Pod 后，原 Docker 镜像及父子数据标记保留 | `docker-tests.log`、`systemd-*-docker-persistence.json` |
| FS 与用户命名空间 | 宿主 FS OCI 仅通知 sysinfo，进程 Seccomp 2、14 个 FUSE 子挂载；hostUsers 为 false/true/省略均实测 | `host-oci.json`、`host-users-*-checks.txt` |
| admission 负例 | 旧 mount-sysinfo、privileged、hostNetwork、Unconfined 被拒绝 | `deny-*.txt` |
| 内层 FS | 512Mi/1CPU 与 1Gi/2CPU 各自视图正确，Seccomp 0、14 个 FUSE 挂载 | `inner-small-before-cleanup.json`、`inner-large-before-cleanup.json`、`inner-followup.log` |
| 内层 rootfs | rootfs-only 和 FS+rootfs 均在重建后读回标记；rootfs-only 未误判为独立 FS 视图 | `inner-*-persistence.json` |
| 内层 CSI/网络 | cert-manager CSI 证书与私钥可读；ServiceAccount、CoreDNS、Service HTTP；普通数据 PVC 重建保留内容 | `inner-csi-final.json`、`inner-network.txt`、`inner-data-persistence.json` |
| 内层身份隔离 | 特权只读探针不映射物理宿主 UID/GID 0，PID namespace 与物理宿主不同 | `inner-followup.json` |
| FS 崩溃恢复 | 完整 mount namespace 预检后 SIGKILL FS，自动重启；原 systemd/Docker/FUSE/rootfs 可读，代理创建的内层进程继续存活 | `preflight-crash.json`、`recovery-test.log` |
| 隔离外层冷重建 | 保留 PVC，外层新 UID；内层数据、rootfs 标记读回；新建内层 FS Pod 为 Seccomp 0，资源视图正确 | `cold-test.log`、`cold-followup.log`、`inner-after-cold-check.txt` |

## rootfs-disk 注解：实际创建、挂载和持久化

本节的“通过”包含真实创建 PVC、启动容器、写文件、保留 PVC 重建后读回，不只代表 admission 校验成功。

| 输入 | 结果 |
| --- | --- |
| Deployment：size + storage，不填 volume | 自动分配 PVC 名称并创建；local-path 与 CSI StorageClass 均验证，应用 Ready |
| Deployment：size + storage + 新 volume | 按指定名字创建 PVC，rootfs 可写，重建后标记保留 |
| Deployment：size + 已有 volume，不填 storage | 复用原 PVC；重复 apply 不重建 PVC，UID 保持不变 |
| 直接 Pod：size + 已有 volume，不填 storage | 正常运行；重复 apply、删除后重建，PVC UID 不变，标记保留 |
| Deployment：有 size，storage/volume 都缺少 | 拒绝，要求至少一个 |
| Deployment：仅 volume 但 PVC 不存在 | 拒绝，并说明创建 PVC 需要 storage |
| Deployment：storage 与已有 PVC 不匹配、缩容 | 拒绝 |
| 直接 Pod：size + storage，不填 volume | **未通过：Pod webhook 仍要求 volume，不能自动创建 PVC** |
| 直接 Pod：仅 volume 但 PVC 不存在 | server dry-run 被接受；Pod 路径未执行控制器的 PVC 存在性校验，不能据此认定卷可用 |

实际挂载证明：

1. 自动生成的 rootfs 注解指向相应 PVC 的 `rootfs/app`。
2. 应用 `/` 的真实 mountinfo 显示 `fuse.fuse-overlayfs`。
3. 应用写入 `/root/marker` 后，在 PVC 的 `rootfs/app/upper/root/marker` 读到相同内容。
4. CSI 自动建卷用例先停应用，再用独立普通 Pod 直接挂载同一个 PVC，读取上述 upperdir 文件；随后恢复应用，原 `/root/marker` 可读，PVC UID 不变。
5. CSI 的 1Gi 卷，容器根目录 `df -k /` 显示 996780 个 1KiB 块。local-path 的目录卷显示底层文件系统容量，PVC 请求值不是目录配额，不能将其宣称为 1Gi 硬限制。

证据：`disk-acceptance.json`、`disk-rootfs-mount-proof.json`、`disk-rootfs-proof.log`、`disk-csi-auto-final.json`、`disk-direct-storage-negative.txt`。

### 扩容未通过项

首次将已有 CSI PVC 的 Deployment 从 1Gi 在线更新为 2Gi，rollout 后 `/root/marker` 不存在。PVC UID 未变化，不能归因于重建 PVC；原因未定位。

随后重新写标记并 `sync`，显式缩容至零等待旧 Pod 完全退出，再恢复，通过持久化检查；同样停机后从 2Gi 扩到 3Gi，原标记仍在，根目录显示约 2.9Gi。**成功复测不覆盖首次失败，在线扩容持久化仍未验收通过。** 证据：`disk-tests.log`、`disk-persistence-repeat.json`、`disk-expand-stopped.txt`。

## sysinfo 与负载

固定 10000 次调用的现场探针：

- 原生路径耗时 1.676309 秒，worker 增量 0。
- `free` 路径耗时 1.951130 秒，返回外层 8GiB 内存视图；worker 10 次、缓存命中 9990 次，即 99.9%。
- 通知拒绝增量 0。缓存减少 worker 工作量，不消除 seccomp 通知。

证据：`sysinfo-probe-results.json`。

带验收工作负载的约 35.9 秒窗口：FS 主进程约占单核 6.35%，服务 cgroup 约占单核 13.90%，通知约 26.6 次/秒；没有通知排队或拒绝增量，没有 Pod 重启数增长。三组 systemd PID 1 CPU ticks 增量为零。该窗口含并行验收活动，不能作为纯空闲负载结论。证据：`stability-window.json`。

清理本轮工作负载后的约 30.6 秒窗口：FS 主进程占单核约 2.13%，服务 cgroup 约 6.45%，主进程 RSS 约 127.7MiB；通知约 29.3 次/秒，worker、通知拒绝及恢复失败计数增量均为零。该值是保留隔离实例及其原有内层负载的当前基线，不是与旧版本的同条件性能对照。证据：`idle-final.json`。

## 其他未通过项与边界

- 完整真实 OCI/FUSE 集成套件失败：nonblock 子用例仍要求 hostname FD 为 memfd；nested sysfs 子用例仍含卸载拦截断言；containerd-shim 的 runc/crun create 失败；containerd-CRI 夹具触发 `ValueError: PosixPath('.') has an empty name`。没有用旧镜像现场对照，因此不能断言全部是既有问题或全部只是夹具问题。证据：`oci-real-fuse.log`。
- 外层冷重建后 kubelet serving certificate 短暂未包含新 Pod IP，首次内层 exec TLS 失败。未修改证书或跳过 TLS 校验，后续自动恢复，重新完成数据检查。首次失败日志保留。
- 内层安装引起外层 K3s 容器受控重启；后续外层 Pod 冷重建及 FS SIGKILL 均为主动验收动作，不能计作自然稳定性结果。
- 未执行宿主共享 release 的整体卸载、第三方全部 RuntimeClass 组合、所有注解参数组合及 100 轮性能门槛；本记录不代表所有配置的完整认证。

本次同步修正 main 的架构文档及 systemd 检查脚本：FS 实际 Pod 应经默认 adapter，检查 admission 路由注解，不再要求旧 RuntimeClass 名称。

## 收尾状态

- 宿主 release revision 181 为 deployed，隔离外层及内层安装保留本轮镜像。
- 本轮验收 namespace 的临时 Deployment、Pod、Service 已删除；宿主与内层 PVC 均保留且 UID 集合前后一致，未删除 namespace。
- 清理后完整恢复预检：`checkpoint_containers=4`、`known_mount_paths=4`、`problems=[]`；broker 的 `NFileDescriptorStore=4`，回到原基线。
- 对比验收前后，宿主若干原先已处于 CrashLoopBackOff 的非验收工作负载继续增加重启数；本轮未修改它们，不能报告整个集群零重启。内层原有工作负载因安装和外层冷重建共增加三次重启，后续稳定窗口无新增重启。
- 收尾证据：`helm-history-final.txt`、`cleanup.log`、`preflight-final.json`、`pods-final.json`、`inner-pods-final.json`、`*-pvc-post-cleanup.json`。
