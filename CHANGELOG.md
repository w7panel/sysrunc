# 更新记录

## 未发布：runtime-agnostic 实验分支

- OCI adapter 调用未修改的上游 runc/crun，默认和用户指定的兼容 RuntimeClass 保持原选择。
- FS 通过版本化 IPC、seccomp listener 和 broker 提供虚拟文件与会话恢复。
- rootfs snapshotter 为持久层提供 FUSE 挂载，无持久 rootfs 的工作负载使用内核 overlay/bind。
- 自有共享库及 IPC 整理到 `pkg`，第三方 FUSE fork 移至 `third_party/bazil`；内部 Go 导入路径同步更新。
- 删除历史测试产物和现场配置，保留脱敏验收方法与工具。
- 安装器限定现有 containerd/K3s，移除 CRI-O/kubelet 切换、旧版迁移和无关系统调优；保留恢复检查、有效路由标签及卸载还原。

### 第二轮清理

- 删除无调用的 nsenter payload 包装、mount inode 查询和旧 capability 方法；日志 ID 格式化改用标准库，移除 Moby client 依赖及空 go.sum。
- 内层安装器不再写入实验用 kubelet 驱逐阈值，也不再为已移除的内核头检测补写 OS 标识。已有安装留下的配置不会在升级时主动改写；卸载时仍清理受管的旧驱逐配置。
- 修正 admission 的内层 FS、sysinfo-only 和 shim 代理说明，移除过期卸载脚本引用；验收入口统一为当前 Chart 的 host/nested 模式。
- 本轮通过 `make test`、36 项部署 Bats、`make chart`、`make build` 和差异检查。未发布镜像或执行集群升级，现场运行时验收不计为本轮通过项。

历史实现变更可通过 Git 历史查询；实际支持范围以当前 README 和验收说明为准。
