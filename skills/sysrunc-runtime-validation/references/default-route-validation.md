# 默认入口路由验收

> 历史验收记录：以下结果产生于 FS 强制 hostUsers:false 的版本。当前源码已改为 hostUsers 可选；这些结果不代表新版非 userns 场景已实测通过。

本次验证针对 `experiment/runtime-agnostic-fs`，验收镜像为 `it-default-route-v2-20261225`，镜像 digest 为 `sha256:4d46d85cbf0c8bd04793844c8ed34930520d931e1198029746912f8e282306a2`。原始现场配置、运行身份与日志保存在仓库外。

## 实现范围

- 仅默认兼容 handler 配置 dispatcher，保留 `default_runtime_name`；第三方 handler 使用原配置，不创建 RuntimeClass。
- FS 或 rootfs 的实际 Pod 经默认入口，保存原 RuntimeClass 名称和 handler；控制器模板与普通 Pod 保留用户选择。
- 默认入口以 `sysrunc.io/*` 转发 Pod 和容器注解，保留其他转发规则。
- adapter 从节点允许表选择上游，按 OCI state root 与容器 ID 固定路由，生命周期命令不随路由表更新切换运行时。
- 宿主 helper 去掉 iptables，保留实际用于文件同步的 rsync。两份部署 Bats 移至 `deploy/tests`，保留安装、内层启动与协调脚本。

## 宿主验收

| 项目 | 结果 |
| --- | --- |
| 默认、runc、crun 的 Ubuntu / Rocky 系统容器 | 六组路由、systemd、真实 FS 通过 |
| Docker | 六组 systemd 管理的 Docker、CCR nginx pull/run、bridge DNS、HTTP/HTTPS、宿主访问 Pod 80 通过 |
| FS/rootfs 独立性 | FS-only 有虚拟挂载；rootfs-only 无 FS、无系统容器放权，hostUsers 省略或 false 均通过 |
| Pod / 容器资源视图 | 七种组合通过，1500m 显示两个逻辑 CPU，内存按有效限额展示 |
| 普通 Pod | 默认/runc/crun 通过；crun 保留 RuntimeClass，未经过 dispatcher |
| 准入 CREATE | 11 项允许/拒绝行为符合预期 |
| 准入 UPDATE | 旧 Pod 保持原 RuntimeClass，新 Pod 路由注解不可变 |
| 升级存活工作负载 | 原有 18 组 UID、Ready 与重启次数不变 |
| 节点配置 | 仅默认 handler 包装；第三方 handler 与保存的原配置一致 |
| 服务与制品 | 四个宿主服务 active，installer Done/Ready，实际 imageID 与上述 digest 一致 |

准入拒绝覆盖 FS 未显式关闭 hostUsers、privileged、hostNetwork、旧注解、内部注解、无 FS/rootfs 的路由注解、伪造 handler 和不兼容的专用 snapshotter。

Rocky Docker 仓库下载遇到外部 TLS/HTTP2 错误，测试容器内改用镜像源完成安装，保留 RPM 签名校验。

## 持久化注意事项

直接删除 Deployment 的 Pod 会使替代 Pod 在旧 Pod 退出前启动。Rocky Docker 实测因此出现 `metadata.db: timeout`，属于同一持久目录被两个 daemon 同时打开。验收改为缩容到 0、确认旧 Pod 完全退出、再恢复到 1；保留同一 PVC 和初次写入的唯一标记，不删除数据库，也不重新拉取镜像来替代持久化验证。

按上述顺序重建后，六组 Ubuntu/Rocky 系统容器与两组 rootfs-only 全部通过：新 Pod UID、原 `/root` 标记、Docker 子容器标记、`--pull=never` 运行原镜像及宿主访问 80 端口符合预期；再观察 35 秒均保持 Ready。20 组路由与资源视图复查通过。

## 性能

每个运行时预热 5 次、测量 100 次，并独立采集 100 次 RSS；FS 测试使用真实用户命名空间。旧版与候选对比均通过性能门槛；宿主安装的 adapter SHA256 与性能候选一致。

| 指标 | 旧版 | 候选 |
| --- | ---: | ---: |
| crun wall p99（ms） | 206.36 | 206.51 |
| crun CPU median（ms） | 114.91 | 116.04 |
| crun RSS p95（KiB） | 13484 | 13068 |
| runc wall p99（ms） | 394.75 | 374.19 |
| runc CPU median（ms） | 157.51 | 160.59 |
| runc RSS p95（KiB） | 13484 | 13092 |

## 内层 K3s

使用独立 Deployment 和全新 PVC，外层开启 FS、`hostUsers:false`、持久 rootfs；内层 K3s 使用 native snapshotter，安装同一验收镜像的 Sysrunc。Helm 安装 Job Completed，installer、admission、CoreDNS、metrics-server 和 local-path-provisioner Ready。安装器为载入配置主动重启一次 K3s，内层组件随后恢复。

- 普通 Deployment 的 ServiceAccount 投射可读，CoreDNS 解析与 Service HTTP 通过。
- 普通 PVC 和 rootfs-only 分别写入唯一标记，保留 PVC、先停止旧 Pod 再重建，新 UID 读回原标记。
- 外层 K3s Deployment 同样按先停止、后启动的顺序重建，保留原 PVC；新外层 Pod 恢复后，内层普通 PVC、rootfs 标记、admission、installer、DNS 和 Service 均恢复，再观察 35 秒通过。外层 API 初始就绪窗口的一次查询失败在 API 恢复后重新检查，不计为功能通过或功能失败。
- rootfs-only 未指定 `hostUsers:false`，capabilities 保持普通容器值。其 `/proc/meminfo` FUSE 设备号与外层 K3s 相同，属于继承外层虚拟挂载；内层 FS 挂载目录为空，不能把继承挂载误判为 rootfs 隐式开启本层 FS。
- **内层 FS 未通过**：强制 `hostUsers:false` 的 Pod 在 sandbox 阶段报 `failed to start noop process for unshare: operation not permitted`。外层仅映射 UID 0–65535，内层 kubelet 分配的 65536 个 UID 位于父用户命名空间可用范围之外。未改用 `hostUsers:true`、privileged 或修改宿主全局配置来绕过约束。本结果不代表支持多层用户命名空间下的 FS/systemd/Docker。

## 源码检查与范围限制

相关 admission、OCI adapter、runtimeconfig Go 测试及 36 项部署 Bats 通过；两套 Chart 已 lint/render/package，`git diff --check` 通过。

K3s 当前仍从有效配置生成静态模板，尚未实现动态 base 模板保留。dispatcher 的 `list` 明确拒绝，需直接查询上游；checkpoint/restore 未纳入本次验收，不能据此宣称全部 OCI 命令支持。
