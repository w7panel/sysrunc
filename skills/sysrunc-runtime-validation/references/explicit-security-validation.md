# 显式安全配置验收记录

> 历史验收记录：以下结果产生于 FS 强制 hostUsers:false 的版本。当前源码已改为 hostUsers 可选；这些结果不代表新版非 userns 场景已实测通过。

> 历史记录：以下结果基于合并前的分离开关，不代表当前统一 FS 放权策略已通过现场验证。

## 2026-12-24：宿主层验证

代码基线 `3b108a8`，验收镜像 `w7panel-sysrunc:it-explicit-security-v3-20261224`，digest `sha256:55d0a9fa67d5a98dd6b86980127d0c1716c5f250b1ba960e898eb9d642db3548`。核对节点 FS、OCI prep/runtime 二进制哈希与构建产物一致；sysrunc、FS、FD broker、snapshotter、宿主 K3s 服务均 active。最终 RBAC 开关为 false。

| 验证项 | 结果及边界 |
| --- | --- |
| RBAC 开关 | 关闭和开启各 13 个准入用例通过；关闭时不要求额外 use 授权，开启时未授权拒绝、授权后通过。两种模式都保留隔离检查。 |
| 仅 FS | 省略 hostUsers 与 hostUsers:false 两种均 Ready；读取虚拟 `/proc`，确认 sysruncfs 挂载。 |
| 仅 rootfs | 两种 hostUsers 配置均 Ready；保留原 PVC 重建 Pod，新 UID 能读回唯一标记。 |
| Ubuntu、Rocky 无 rootfs systemd | hostUsers:false、显式系统容器/FS 注解、两个内存卷、无额外 capabilities、RuntimeDefault seccomp/AppArmor；PID 1 为 systemd，状态 running，失败单元为零。 |
| Ubuntu、Rocky 持久 rootfs，default/runc/crun | 两个内存卷使 systemd 启动；原有 Docker 服务缺少网络管理权限而失败，systemd 为 degraded，不能计为整体验收通过。 |
| Ubuntu 默认运行时显式增加 NET_ADMIN | Docker 由 systemd 启动，systemd running、docker.service active；CCR nginx pull 成功。无网络 docker run 在 overlay 挂载时报 operation not permitted，未通过子容器运行与端口 80 验收。 |
| 再增加 SYS_ADMIN 的探索 | 仍在 Docker 恢复网络命名空间时出现 bind mount permission denied，daemon 未完成启动；已恢复仅 NET_ADMIN 的测试配置，确认 systemd running、docker.service active。不能据此认定唯一原因或推荐该权限组合。 |

三个 securityContext 字段的语义、内存卷片段见[安全约束](system-container-security.md)。未清空 AppArmor、切换 Unconfined、取消 `/proc` 限制或自动补 capabilities。后续 Docker 完整支持需继续定位挂载和安全策略的交互，不能以 daemon 启动或镜像已存在替代 run/HTTP 验证。

本轮未完成内层 K3s 验收，也未执行真实 FUSE/CRI opt-in 集成测试套件。旧 hostuser 系统容器测试 Deployment 为共享 FS 升级预检正常缩容，PVC 保留；不能当作当前配置通过记录。测试资源与原始证据留在现场/仓库外供人工核对。
