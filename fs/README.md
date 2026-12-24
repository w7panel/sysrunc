# Sysrunc FS

FS 负责虚拟 `/proc`、`/sys` 以及相关 seccomp 通知。OCI adapter 通过版本化 IPC 注册容器、准备 FUSE 挂载并调用上游 OCI 运行时；snapshotter 负责持久 rootfs。普通运行时不启用 FS 时不添加 listener。

## 目录

- `cmd`：FS、broker、OCI wrapper/prep/hook 和运行时配置工具。
- `internal`：容器生命周期、虚拟文件、挂载、恢复和 seccomp 实现。
- `../pkg`：共享库和 IPC。
- `../third_party/bazil`：保留上游模块名的 FUSE fork。

## 构建与验证

根目录 `make build` 构建全部安装产物。在本目录运行 `go test ./...`；需要内核权限的集成测试通过 opt-in 环境变量启用，跳过不算通过。

实际运行时、FS、systemd、Docker、恢复与持久化检查见[验收 skill](../skills/sysrunc-runtime-validation/SKILL.md)。原始测试结果保存在仓库外。
