# 宿主与内层运行时身份

目标配置保存在仓库外。宿主 Kubernetes 命令使用明确的 kubeconfig；CRI 与节点命令必须在承载目标 Pod 的同一节点执行。内层命令通过具名外层 K3s Pod 执行，禁止用另一个节点的状态替代。

安装器只代理默认 handler，发现兼容 OCI 上游。核对默认名称、原样保留的第三方 `options.BinaryName`、默认 wrapper 相邻 `.runtime`/`.routes`、上游版本与哈希、snapshotter 及 dispatch 能力标签；已有 Pod 的旧 adapter 标签保留。Pod 可以省略 RuntimeClass，或指定映射到现有 handler 的 runc/crun RuntimeClass。未知 RuntimeClass 或不兼容 handler 的 FS 请求应被 admission 拒绝。

运行时身份需要当前 Pod UID 与 CRI sandbox UID 匹配。`crictl inspectp` 失败时记录错误；可使用同一 sandbox 的 containerd 元数据辅助核查，但不能只看 Pod RuntimeClass 或旧 sandbox。`crictl inspect` 接受容器 ID，而非 sandbox ID。

外层用户命名空间测试设置 `hostUsers:false`，内层普通应用省略 `hostUsers`。内层应用看到非恒等 UID map 可能来自外层，不能由此推断应用创建了第二层用户命名空间。

FS socket 存在不足以证明服务有效。检查 `sysrunc-oci-prep --check-fs`（以工具实际选项为准）、`sysfs.pid`、Unix socket peer PID、snapshotter RPC 和应用真实读写。异常时先保存日志与进程身份，再恢复服务。

其他 OCI 运行时需先核对其 features，特别是 ID 映射挂载支持。不支持 `hostUsers:false` 时单独报告，不能修改 features 输出绕过 kubelet 检查。
