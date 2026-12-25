# 独立 K3s 验收

优先使用项目 `charts/sysrunc-k3s` 部署独立测试实例；需要最小 K3s 对照时使用 [PVC 模板](../fixtures/standalone-k3s-disk.yaml)。应用前指定 namespace、StorageClass、可用镜像及互不冲突的 Pod/Service CIDR；镜像 mirror、凭证和 token 只保存在现场配置中。

1. 先按[系统容器安全约束](system-container-security.md)使用统一 FS 注解和默认系统容器策略；RBAC 开关开启时还需授权；FS 不强制创建本层用户命名空间；显式选择 `hostUsers:false` 时仍需确认父级可用 UID/GID 范围。此 Chart 的外层保持 `hostUsers:false`，确认 rootfs PVC Bound、K3s API 可用。记录外层 Pod UID、实际 handler 和上游运行时。
2. 内层 Sysrunc 安装 Job 必须 Completed，Helm release deployed，agent/admission 和系统组件 Ready。外层 Ready 不能替代内层安装结论。
   内层配置生成使用 `sysrunc-runtime-config --inner --format config`，在对应 CRI runtime 插件设置 `restrict_oom_score_adj = true`。这会阻止内层容器将 OOM 分数调低到继承值以下，避免用户命名空间中 sandbox 报 `failed to update /proc/self/oom_score_adj: Permission denied`。agent 必须核对生效配置中的该项；宿主安装不传 `--inner`，保留宿主原配置。此设置不修改宿主全局 OOM 参数，也不增加容器权限。
3. 使用[投射卷和 Service 模板](../fixtures/standalone-inner-deployment.yaml)，确认内层应用省略 `hostUsers`、ServiceAccount 投射可读、CoreDNS 解析和 Service HTTP 成功。
4. 使用[普通 PVC 模板](../fixtures/standalone-inner-pvc.yaml)，写入 `/data/marker`；只重建应用 Pod，确认原标记存在。
5. 内层 FS 单独验收：使用[FS 模板](../fixtures/standalone-inner-fs.yaml)验证真实虚拟挂载、Seccomp 2、CPU/内存限额视图和 Service HTTP。外层已有 listener 时存在 `NEW_LISTENER EBUSY` 限制，失败须单独报告，不能与仅 rootfs 的通过结果混同。
6. 必验[仅 rootfs 模板](../fixtures/standalone-inner-rootfs.yaml)：外层开启 FS，内层无 FS 注解且默认省略 `hostUsers`。核对实际 Pod 没有隐式系统容器放权；在应用 `/root/marker` 写入唯一标记。保留 PVC，缩容到 0 并确认旧 Pod 完全退出后恢复到 1，核对 Pod UID 变化、PVC UID 不变、全部容器最终 Ready 且原标记可读，再观察至少 30 秒无异常重启。普通 `/data` volumeMount 不替代此项；继承外层虚拟挂载也不代表启用本层 FS。详见[验收标准与现场结果](inner-rootfs-validation.md)。
7. 分别覆盖默认、显式 runc/crun，以及 Docker 数据持久化。保留已存在的专用 snapshotter，检查无 rootfs 应用不使用根目录 fuse-overlayfs。

初次 sidecar 创建造成的应用启动错误只在后续自动恢复时可忽略；持续 StartError 算失败。sidecar 镜像可能没有 shell，以 Pod spec、应用真实读写及宿主挂载身份验证。重建外层后还应观察内层系统组件和已有应用是否恢复。

升级失败时保存 HelmChart、Job、release 和日志。`failurePolicy: abort` 防止失败后自动卸载重装；不要通过直接 `set image` 与 Helm 混合争夺字段归属。
