# 默认 runc 的双镜像 systemd 验收

使用 [Ubuntu/Rocky 模板](../fixtures/oowy-proc-systemd-userns.yaml)，确认镜像在目标环境可访问。默认 handler 测试省略 RuntimeClass；显式 runc/crun 测试分别设置已有 RuntimeClass。

每种镜像覆盖省略 `hostUsers` 和 `hostUsers:false`，保持同样的镜像启动准备：生成 SSH host key 后执行 `/sbin/init`。缺失 host key 导致 ssh.service 失败属于镜像准备问题，但修复后仍需新建 Pod 复测。

核对 systemd running、SSH/journald active、无失败单元、CPU/内存资源视图和真实 FS 挂载。使用 `scripts/check-systemd.sh` 检查；交互与 Docker 项见[工作负载](workloads.md)。稳定窗口内 UID、Ready、重启数不变。保留原始结果到仓库外，不在说明中固化现场 Pod 名称或版本结论。
