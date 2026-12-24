# gVisor 验证边界

分别验证直接 runsc handler 与尝试使用 OCI adapter 的 handler；不得将直接 runsc 成功等同于 adapter FS 成功。安装器只代理兼容 `io.containerd.runc.v2` handler，保留其他 handler 原配置。

在隔离测试环境记录 runsc 版本、features、handler 类型和 sandbox 结果。只有成功创建 sandbox 的组合才继续 systemd、FS 和 Docker 断言。FS 注解被准入拒绝或运行时不支持某项 OCI 能力时，如实报告，不伪造 features 或将 handler 改名作为兼容证明。

每组核对 Pod UID、实际上游二进制、用户命名空间和文件系统行为。原始配置及诊断保存在仓库外。
