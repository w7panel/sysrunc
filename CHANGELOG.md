# 更新记录

## 未发布：runtime-agnostic 实验分支

- OCI adapter 调用未修改的上游 runc/crun，默认和用户指定的兼容 RuntimeClass 保持原选择。
- FS 通过版本化 IPC、seccomp listener 和 broker 提供虚拟文件与会话恢复。
- rootfs snapshotter 为持久层提供 FUSE 挂载，无持久 rootfs 的工作负载使用内核 overlay/bind。
- 自有共享库及 IPC 整理到 `pkg`，第三方 FUSE fork 移至 `third_party/bazil`；内部 Go 导入路径同步更新。
- 删除历史测试产物和现场配置，保留脱敏验收方法与工具。
- 安装器限定现有 containerd/K3s，移除 CRI-O/kubelet 切换、旧版迁移和无关系统调优；保留恢复检查、有效路由标签及卸载还原。

历史实现变更可通过 Git 历史查询；实际支持范围以当前 README 和验收说明为准。
