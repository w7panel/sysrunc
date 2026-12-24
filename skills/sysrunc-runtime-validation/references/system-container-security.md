# 系统容器显式安全约束

## 开启方式

在 Pod 的 `metadata.annotations` 或 Deployment 等工作负载的 `spec.template.metadata.annotations` 设置 `sysrunc.io/system-container: "true"`；CronJob 使用 `spec.jobTemplate.spec.template`。仅配置 FS、rootfs 持久化或使用 systemd 镜像不会开启系统容器支持。旧内部注解 `sysrunc.io/nested-system-container` 已禁止，不提供兼容。

必须显式设置 `spec.hostUsers: false`，不能启用 hostPID、hostIPC、hostNetwork 或 privileged。OCI 阶段还检查用户命名空间、非宿主 root 的 UID/GID 映射和私有 cgroup 命名空间；不满足则拒绝。继承外层用户命名空间不能替代本层隔离。CRI pause sandbox 也会继承 Pod 注解，仍校验独立用户命名空间与映射，但不启用系统容器扩展、不要求应用容器的私有 cgroup 命名空间；不能把 pause 的结构误判为应用隔离不足。

adapter 保留用户的 capabilities（包含所有 capability 集）、AppArmor、SELinux、noNewPrivileges、OOM、maskedPaths、readonlyPaths。FS 的 seccomp notification 合并仍按既有规则保留用户拒绝项。不会因为 Docker/K3s 启动失败而补权限。需要的 capabilities、LSM 策略和资源配置由使用者逐项声明并审核；本项目不提供默认全权限集。

显式启用后，可为 systemd 镜像的 CRI 匿名可写 cgroup 卷恢复 cgroup 挂载、执行委派，并提供 kmsg shim/journald 配置。显式只读 cgroup 或自定义 bind mount 不会被转成可写。rootfs 的持久化特殊目录不能覆盖显式只读挂载。

## systemd 的显式配置

下列字段不是 Sysrunc 准入的强制项，集群自身的准入政策可能另有要求：

| 字段 | 含义与省略行为 |
| --- | --- |
| `capabilities.drop: [SYS_RAWIO]` | 删除原始硬件 I/O 能力；普通容器默认通常已不包含它。此项不会增加权限，可避免部分 systemd 镜像尝试挂载 debugfs 等文件系统。 |
| `seccompProfile.type: RuntimeDefault` | 使用容器运行时的默认系统调用过滤策略。省略时取决于 Pod 级配置及 kubelet `seccompDefault`；不能假定已启用默认过滤。FS 的 seccomp notification 不等于完整的 RuntimeDefault 安全策略。 |
| `appArmorProfile.type: RuntimeDefault` | 使用运行时默认 AppArmor 策略。省略时取决于节点支持和默认行为；显式指定时节点必须支持 AppArmor。 |

在不额外添加 capabilities 的 Ubuntu/Rocky systemd 测试中，需要显式提供 `/run`、`/run/lock` 内存卷，避免 systemd 自己挂载 tmpfs 被拒绝。将以下片段合入 Pod spec 或 Deployment 的 `spec.template.spec`；容器名替换为实际名称：

```yaml
hostUsers: false
containers:
  - name: systemd
    securityContext:
      capabilities:
        drop: [SYS_RAWIO]
      seccompProfile:
        type: RuntimeDefault
      appArmorProfile:
        type: RuntimeDefault
    volumeMounts:
      - name: systemd-run
        mountPath: /run
      - name: systemd-lock
        mountPath: /run/lock
volumes:
  - name: systemd-run
    emptyDir:
      medium: Memory
      sizeLimit: 128Mi
  - name: systemd-lock
    emptyDir:
      medium: Memory
      sizeLimit: 16Mi
```

此片段还需配合系统容器注解、所需 FS 注解和实际镜像/启动命令。内存卷占用计入内存使用；应配置合适的容器内存限制。此配置只提供 systemd 基础环境，不能据此承诺 Docker 或 K3s 可用。

## 授权开关

默认 `admission.systemContainer.requireRBAC: false`，允许直接添加系统容器注解，不查询 SubjectAccessReview，也不要求额外的 `systemcontainers/use` RoleBinding；正常创建/更新 Kubernetes 对象所需的权限仍由 API Server 检查。默认不会授予 webhook 创建 SAR 的权限。

需要额外控制使用者时，设置：

```yaml
admission:
  systemContainer:
    requireRBAC: true
```

对应二进制参数为 `--system-container-require-rbac=true`。以下授权规则只在开关开启时执行。两种模式都执行 `hostUsers:false`、禁止 privileged/宿主命名空间、内部注解校验和 OCI 隔离检查；关闭授权不等于关闭安全检查。

准入使用 SubjectAccessReview 检查**本次 API 请求者**在目标 namespace 对 `sysrunc.io/systemcontainers` 的 `use` 权限。该资源用于 RBAC 授权，无须创建 CRD。开关开启时 Chart 只授予 webhook 发起授权查询的权限，不自动授权任何使用者。查询失败、拒绝或返回 evaluationError 均拒绝；`/validate` 最终校验会再次检查，防止后续 mutating webhook 改写对象。

管理员可在目标 namespace 创建以下 Role，并用 RoleBinding 精确绑定已审核的用户或 ServiceAccount：

```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: sysrunc-system-container-user
rules:
  - apiGroups: [sysrunc.io]
    resources: [systemcontainers]
    verbs: [use]
```

Deployment → ReplicaSet → Pod、CronJob → Job → Pod 的每次创建/更新都检查实际调用者。控制器没有自动豁免，OwnerReference 和 Pod serviceAccountName 不能充当授权凭据。管理员还需精确授权实际执行这些请求的受信控制器；未经授权时对象可能创建但子资源会被拒绝，应查 Events。不要对全部 ServiceAccount、全部已认证用户或可被不可信 CR 驱动的通用控制器授予此权限；给控制器授权意味着信任它所接受的输入来源。ReplicaSet、ReplicationController 等中间对象同样纳入准入。

普通 Pod 不因省略本注解被阻止。此策略控制 Sysrunc 的系统容器扩展，不替代集群 Pod Security/宿主卷/设备访问政策。直接在节点以 root 调用 OCI runtime 属于节点管理员信任边界，不能依赖 Kubernetes RBAC 限制节点 root。

## 验收矩阵

- 普通 systemd、仅 FS、仅 rootfs：不新增 capabilities，不清空 AppArmor，不降低 OOM，不解除 `/proc` 掩码。
- 授权开关默认关闭：没有额外 use 权限、没有 SAR 客户端仍可使用合法的系统容器注解；安全限制仍然生效。
- 授权开关开启：未授权、授权 API 不可用时准入拒绝；授权后允许。
- 显式开启但 hostUsers 省略/true、privileged、宿主命名空间：准入拒绝。
- 伪造内部注解、缺少 UID/GID 映射、复用宿主用户命名空间：拒绝，不走降级路径。
- 显式开启且授权：检查 OCI 与 Pod 中的安全配置保持一致；若镜像需要额外权限，记录具体失败，人工审核后显式修改清单再测。
- 安全设置满足后，按 workloads.md 验证 systemd、Docker pull/run、端口 80 与 PVC 重建持久化。源码测试通过不能替代这些现场结果。

`sysrunc-k3s` Chart 提供 `systemContainer.enabled`（默认 false）和 `securityContext`（默认空）；开启前需声明权限；授权开关开启时还需完成上述 RBAC 授权。此前依赖隐式放权的工作负载不会自动迁移。
