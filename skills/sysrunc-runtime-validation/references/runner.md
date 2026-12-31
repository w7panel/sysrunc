# 限定范围的验收 runner

重复检查具名工作负载时使用 `scripts/validate.py`。它不会安装 Sysrunc、更改 CRI handler、拉取镜像、创建 PVC 或发布制品。先准备这些资源，再跨多次测试复用镜像和 PVC。runner 只依赖 `kubectl`、`crictl` 和标准 Python 3。

在仓库外创建目标 JSON 配置。以下是宿主节点示例，须替换主机、路径、名称及预期值：

```json
{
  "kubeconfig": "/path/to/host-kubeconfig",
  "namespace": "default",
  "cri_command": ["ssh", "test-node", "k3s", "crictl"],
  "node_command": ["ssh", "test-node"],
  "stability_seconds": 30,
  "cases": [
    {
      "name": "ubuntu-runc-rootfs",
      "pod": "sysrunc-accept-ubuntu-runc-001",
      "container": "ubuntu",
      "manifest": "/path/to/named-pod-and-pvc.yaml",
      "expected_handler": "runc",
      "expected_binary": "/usr/bin/sysrunc-oci-runtime-ROUTE_HASH",
      "expected_snapshotter": "sysrunc",
      "expected_upstream": "/path/to/actual-runc",
      "expected_host_users": false,
      "expected_image": "registry.cdn.w7.cc/oowy/systemd:ubuntu-26.04",
      "marker_path": "/root/sysrunc-accept-marker",
      "fs": true,
      "systemd": true
    }
  ]
}
```

manifest 必须恰好包含一个与配置名称和 namespace 一致的 Pod，也可含 PVC 文档，但 PVC 必须预先存在。runner 只创建 Pod。下次用新 Pod 名称测试时保留 PVC；并发用例使用不同 Pod/PVC 名称。`cri_command` 前缀必须在**承载该 Pod 的节点**运行 `crictl`；`node_command` 前缀必须在同一节点运行 `cat`、`sha256sum`。固定 SSH 主机只适用于绑定该节点的 Pod。L1 CKM 可在命令数组中改用 `kubectl exec <具名 CKM server> -- /bin/crictl` 和 `kubectl exec <具名 CKM server> --`，并指定正确的 L0 kubeconfig、namespace；工作负载的 `kubeconfig` 必须指向 L1。按 [目标检查](targets.md)单独核对 CKM Server Pod 与节点身份。

必须省略 `hostUsers` 时，将 `expected_host_users` 设为 `null`；测试用户命名空间时设为 `false`。请求要求的每种镜像、handler、`hostUsers` 组合分别建立用例。

只运行与本次变更有关的范围：

```sh
python3 skills/sysrunc-runtime-validation/scripts/validate.py smoke --config /tmp/accept.json --case ubuntu-runc-rootfs
python3 skills/sysrunc-runtime-validation/scripts/validate.py fresh --config /tmp/accept.json --case ubuntu-runc-rootfs
python3 skills/sysrunc-runtime-validation/scripts/validate.py persistence --config /tmp/accept.json --case ubuntu-runc-rootfs --allow-recreate
python3 skills/sysrunc-runtime-validation/scripts/validate.py full --config /tmp/accept.json --allow-recreate
python3 skills/sysrunc-runtime-validation/scripts/validate.py full --config /tmp/accept.json --allow-recreate --jobs 2
```

| 模式 | 行为 | 用途 |
| --- | --- | --- |
| `smoke` | 复用现有 Pod；检查 Ready、当前 UID/CRI sandbox、adapter/上游哈希、真实 FS 挂载、seccomp、虚拟读取和指定工作负载断言。 | 常规检查或重启后恢复。 |
| `fresh` | 要求具名 Pod 原本不存在；创建 Pod，稳定至少 30 秒且身份不变后重复检查。 | 运行时、FS、安装器或镜像变更。 |
| `persistence` | 要求具名 Pod/PVC；写入唯一标记，只删除并重建该 Pod，确认新 UID 与标记后重做稳定性检查。 | rootfs、PVC、恢复或挂载传播变更。 |
| `full` | 对全部配置用例运行 `fresh`；有 `marker_path` 的用例再运行 `persistence`。 | 发布验收矩阵。 |

runner 每个用例输出一条 JSON 结果，任一用例失败就返回非零，并打印 `kubectl describe pod`。通过结果可含当前 CRI handler、`binary_name`、snapshotter、上游路径及哈希；哈希需要配置 `node_command`。可设置 `expected_adapter_sha256`、`expected_upstream_sha256` 固定制品。未配置 `node_command` 时结果没有哈希，宣称已安装运行时身份前须手工收集。runner 读取 `<binary_name>.runtime` 相邻文件；若上游运行时由环境变量选择，手工核对选择结果和哈希。

`--jobs` 并发运行独立用例；会修改资源的模式拒绝并行复用同一 PVC。测试节点没有足够 CPU/内存同时启动 systemd、Docker 时，保持默认单任务。

已有 Docker 子容器可配置 `docker_child`、`docker_port`。runner 检查 `dockerd`、数据目录、存储驱动、运行中的子容器和本地发布的 HTTP 端口；创建或重建 Pod 后会显式启动具名子容器。镜像拉取、新装 Docker、bridge DNS、外部 HTTP、PVC 卸载传播、FS 恢复计数及 daemon 日志，仍需按 [工作负载检查](workloads.md)与主 skill 另行验证，不能只凭 runner JSON 宣称通过。`smoke` 不证明全新启动，本地导入镜像不证明已发布版本。

示例中的 wrapper 后缀和上游路径必须取自目标节点路由，不可直接使用占位值。所有结果保存在仓库外。
