# FS 与系统容器统一开关

## 开启与隔离

只使用 `sysrunc.io/fs: "true"`，同时开启 FS 虚拟化与系统容器策略。Pod 注解放在 metadata；Deployment 等放在 Pod template；CronJob 放在 jobTemplate 的 Pod template。旧 `sysrunc.io/system-container`、`sysrunc.io/nested-system-container` 注解直接拒绝，不兼容。

`spec.hostUsers` 可省略或显式设为 true/false，admission 不改写此字段。禁止 hostPID、hostIPC、hostNetwork，以及应用/init/临时容器的 privileged。显式配置用户命名空间时仍校验 UID/GID 映射；应用容器要求私有 cgroup namespace。CRI pause sandbox 不获得系统容器权限。未创建本层用户命名空间时，系统容器权限不受该层 UID/GID 映射隔离；内层继承外层 userns 与宿主直接使用宿主 userns 的边界不同。

`sysrunc.io/rootfs-rw-layer` 独立控制 PVC 持久化。仅 rootfs 不放权、不强制 hostUsers:false；和 FS 同时使用时才执行系统容器规则。镜像名称、systemd 进程或 rootfs 持久目录不能隐式开启该模式。

## 参考 Sysbox 的默认策略

由 OCI adapter 在隔离校验通过后执行，Kubernetes API 中的原始 securityContext 不是最终 OCI 权限证明：

- root 进程获得运行时自身有效 capabilities，写入 bounding/effective/permitted/inheritable/ambient；非 root 仅保留 bounding。排除 SYS_RAWIO，避免 systemd 尝试用户命名空间不支持的 debugfs 等挂载。CRI `exec --process` 使用 init 已准备的 bounding 集。
- 清空 OCI AppArmor profile。不能再把 Pod 中的 RuntimeDefault AppArmor 当作仍在执行的限制。
- 按 Sysbox 系统调用允许列表调整 seccomp，移除对应拒绝和参数限制，保留 personality 参数约束及列表外规则；随后合并必须的 FS notification。不是删除整个 seccomp 过滤器。显式 Unconfined seccomp 仍与必须安装 FS 过滤器的要求冲突。
- 解除 `/proc`、`/proc/sys` 的 readonly/masked 限制，以及 `/proc/kcore`、`/proc/kallsyms`、`/proc/kmsg` 的 masked 限制；访问仍受实际用户命名空间和内核权限约束。
- 检测 systemd 后补充 `/run`、`/run/lock` tmpfs 与 容器环境标记（独立 userns 为 `container=private-users`，否则为 `container=oci`）；现有同路径挂载保留。将运行时默认 cgroup/cgroup2 挂载设为可写，修复 systemd 的 CRI 匿名可写 cgroup 卷、委派 cgroup，并提供 kmsg/journald 配置；用户自定义 cgroup bind（包括只读 bind）不改写。
- 保留 SELinux、noNewPrivileges 和 kubelet OOM score。未照搬 Sysbox 的所有节点策略；Docker/K3s 实际可用性必须现场验证。

因此无需为了启用系统容器再逐项添加 capabilities 或手写两个内存卷。此开关表示接受上述放权策略；Pod capabilities.drop 和 AppArmor 原配置不能覆盖运行时策略。若要普通容器权限，省略 FS 注解，仅按需使用 rootfs。

最小配置片段：

```yaml
metadata:
  annotations:
    sysrunc.io/fs: "true"
spec:
  hostUsers: false # 可选；省略或 true 也允许
```

## 授权开关

默认 `admission.systemContainer.requireRBAC: false`，允许直接添加系统容器注解，不查询 SubjectAccessReview，也不要求额外的 `systemcontainers/use` RoleBinding；正常创建/更新 Kubernetes 对象所需的权限仍由 API Server 检查。默认不会授予 webhook 创建 SAR 的权限。

需要额外控制使用者时，设置：

```yaml
admission:
  systemContainer:
    requireRBAC: true
```

对应二进制参数为 `--system-container-require-rbac=true`。以下授权规则只在开关开启时执行。两种模式都执行禁止 privileged/宿主 PID/IPC/network、内部注解校验和 OCI 配置检查；关闭授权不等于关闭安全检查。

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

- FS=true：缺少/true hostUsers、privileged、宿主命名空间必须拒绝；旧注解和伪造内部 handoff 必须拒绝。
- 普通 Pod、仅 rootfs：不注入系统容器权限，保留原 OCI 安全设置。
- FS=true：比对最终 OCI 与实际进程 capabilities、AppArmor、seccomp，检查 systemd tmpfs/cgroup、真实虚拟文件读取；同时验证 root 和非 root、pause、CRI exec。
- 保持 RBAC 默认关闭/开启两种准入测试；授权关闭不能绕过隔离校验。
- 保留 PVC 重建验证 rootfs；systemd running、Docker pull/run、网络/80 端口、内层 K3s 分项验收，不能以源码测试替代现场结果。

`sysrunc-k3s` 的 `systemContainer.enabled` 控制统一 FS 注解，默认 false；开启后必须遵守上述隔离。旧分离开关的现场记录仅作历史参考，不代表合并策略已通过现场验收。
