# 独立 K3s 与 w7panel-offline

复用 218 的 `sysrunc-overlay-k3s-1223` 配置：K3s `v1.35.6-k3s1`、overlayfs、外层 `hostUsers:false`、20Gi 持久 rootfs 及 `/run/k3s` 特殊目录。默认通过内层 K3s Helm controller 安装 `w7panel-offline`（chart `1.1.115`，version `v1.1.115`），HelmChart 位于 `kube-system`，应用安装到 `default`。默认设置 `register.needInitUser: "true"`，不设置面板 `servicelb.loadBalancerClass`。同时内置 `/root/workspace/w7panel/manifests` 的 cert-manager（1.20.1）和 Higress（2.2.3）完整清单，包含 ClusterIssuer 和 EnvoyFilter；不安装 Cilium。Higress 原清单的 `io.cilium/node` 配置保留，未部署对应控制器时其 LoadBalancer 无法分配外部地址。内层 Sysrunc 默认关闭，外层仍使用 Sysrunc 运行 K3s。

## 前置条件

外层集群已安装支持 OCI adapter、rootfs、admission 和 snapshotter 的 Sysrunc，默认 OCI handler 已代理，节点支持用户命名空间。配置可用的块存储 StorageClass，默认 `disk-default`；外层和内层 Pod/Service CIDR 不可冲突。该包不安装外层运行时。节点须能拉取 K3s 和 K3s Helm controller Job 镜像；内层还须能访问 `https://w7panel.com/installer/charts/w7panel-offline/w7panel-offline-1.1.115.tgz` 及其应用镜像。

## 打包与安装

```sh
bash charts/sysrunc-k3s/package.sh
helm upgrade --install sysrunc-k3s-test dist/sysrunc-k3s-0.1.4.tgz \
  --kubeconfig ~/.kube/218.config -n default \
  -f charts/sysrunc-k3s/values-218.yaml --wait --timeout 15m
```

这是一个新环境，不会接管现有测试 Deployment 或复用其 PVC。默认名称为 `<release>-k3s`；`fullnameOverride` 可指定名称。每个 release 使用独立 PVC、token Secret 和内层数据库。

```sh
kubectl --kubeconfig ~/.kube/218.config -n default \
  exec deployment/sysrunc-k3s-test-k3s -c k3s-server -- kubectl get nodes
kubectl --kubeconfig ~/.kube/218.config -n default \
  exec deployment/sysrunc-k3s-test-k3s -c k3s-server -- \
  kubectl -n kube-system get helmchart,jobs,pods
```

外层 Helm `--wait` 只等待 K3s API 就绪，不能代表内层面板安装完成。还需检查 `kube-system` 中的 `w7panel-offline` HelmChart、安装 Job 及 `default` 中的面板工作负载。内层应用省略 `hostUsers`，默认使用 K3s 的上游运行时与 overlayfs。

## 配置、升级与保留数据

- `certManager.enabled`、`higress.enabled` 默认 `true`，清单副本位于 `files/manifests/`；K3s 在 CRD 可用后重试应用同文件内的自定义资源。
- `w7panelOffline.enabled` 默认 `true`；其 `chart`、`version`、`targetNamespace`、`createNamespace` 和 `set` 对应 HelmChart 字段。
- `innerSysrunc.enabled` 默认 `false`。需要内层 FS/rootfs 功能时显式设为 `true`，`innerSysrunc.values` 覆盖其 values；启用时 `installMode` 必须为 `nested`。
- 内层 Sysrunc HelmChart 使用 `failurePolicy: abort`。升级失败后中止自动重装，保留现有运行时；修正错误后再升级，避免自动卸载重装影响存活工作负载。
- 关闭 addon 开关会用 K3s `.skip` 文件停止其持久清单的后续引导，不会自动卸载已安装的 release。
- `registries` 是非敏感镜像源配置，不要放仓库密码；`imagePullSecrets` 只作用于外层 K3s 镜像。
- 内层 values 或镜像源改变会触发外层 Deployment 重建。K3s 使用 `Recreate`，避免两只 server 同时写同一持久盘。
- 默认卸载保留 PVC 和自动生成的 token Secret。复用持久数据时必须同时复用原 token，并保持 `persistence.subPath` 和 `k3s.nodeName` 不变。使用 `persistence.existingClaim` 与 `token.existingSecret` 可指定原资源；不要将同一盘同时用于两个运行中的 release。
- token 由 Secret 提供，首次安装生成，升级通过 `lookup` 复用。离线 `helm template` 无法查询旧 Secret；GitOps 渲染应设置 `token.existingSecret` 使用预建 Secret（默认 key 为 `token`）。
- `service` 默认只创建 ClusterIP。远程访问可用 `kubectl port-forward service/<name> 6443:6443`，kubeconfig 应在本地安全保存，不作为 chart 文件分发。

`files/sysrunc.tgz` 是当前仓库 Sysrunc chart 的打包副本；修改子 chart 后重新运行 `package.sh`，再打包父 chart。

## 0.1.1 校验记录

Helm lint 与启动脚本语法检查通过。已解析渲染结果，确认默认仅生成 `w7panel-offline` HelmChart，其全部字段与指定配置一致，两个 `set` 值均保留为字符串；默认不生成 Sysrunc HelmChart。显式启用内层 Sysrunc、关闭面板的配置分支也已通过渲染校验。后续已部署至 218 的 `default/sysrunc-k3s-chart-1223`，面板和 agent 曾通过运行与 HTTP 200 检查；agent 需要现场取消 privileged 并增加 SYS_ADMIN、SYS_PTRACE，此修改尚未由上游面板 chart 提供配置。CSI/sysfs 与 Higress 就绪问题尚未通过验收。

## 0.1.0 历史校验记录（2026-12-23）

`helm lint --strict`、启动/打包脚本语法、内嵌子 chart 解包及 values 校验通过；外层对象经 218 admission 服务端 dry-run 通过，内层 HelmChart 对象经现有独立 K3s 的 CRD 服务端 dry-run 通过。离线渲染须指定 `--kube-version 1.35.6`，本机 Helm 默认模拟 Kubernetes 1.31，低于该 chart 的 1.33 最低要求。

随后尝试创建新 release `default/sysrunc-k3s-chart-1223`，218 API 在创建 Helm release Secret 阶段返回 `unexpected EOF`，再次访问 `218.23.2.48:6443` 返回连接拒绝。API 恢复后重试已创建 Deployment、PVC 等资源，但 Longhorn provisioner 报访问 `longhorn-backend:9500` 超时，以及经 `10.43.0.10:53` 解析 `longhorn-backend` 超时。PVC 仍 Pending，K3s Pod 尚未调度；已取消 Helm 等待并保留全部新资源。

此前的 0.1.0 尚未完成全新安装的端到端验收；既有独立 K3s 的通过记录不能代替本包自动安装流程的验证。存储和集群 DNS 恢复后，可用相同 release 继续安装：

```sh
helm upgrade --install sysrunc-k3s-chart-1223 dist/sysrunc-k3s-0.1.4.tgz \
  --kubeconfig ~/.kube/218.config -n default \
  -f charts/sysrunc-k3s/values-218.yaml --wait --timeout 15m
```

## 0.1.2 变更

内置 cert-manager、Higress 和面板三个源清单，删除面板 loadBalancerClass，内层 Sysrunc 默认关闭。启动时补齐 `/var/run/k3s -> /run/k3s`。Helm lint、清单内容一致性与启动脚本语法检查通过。218 更新复用原 PVC 与 token；旧临时 `webhook-ca-issuer.yaml` 已设置 `.skip`，避免覆盖面板管理的正式 CA。外层 Ready 不代表所有内层插件可用。

## 0.1.3 端口声明

外层 K3s 容器默认声明 TCP 6443、9090、80、443、8000；声明端口本身不创建监听或转发。0.1.4 起，同名 Service 同时暴露 TCP 6443、9090、80、443、8000，使用对应的具名容器端口；默认类型为 ClusterIP。目标端口仍需内层应用实际监听。

### 218 现场兼容问题

面板 1.1.115 的 webhook 在 `SVC_LB_CLASS` 存在但为空时，仍注入空的 `spec.loadBalancerClass`，导致 Service 校验失败。218 已临时移除面板 Deployment 中该环境变量，并重建面板 LB Service（保留原 ClusterIP 和 NodePort）。该修改尚未固化到上游面板包，后续面板升级可能覆盖。原 agent 的现场 privileged 修改曾导致 Helm SSA 字段冲突；不能把外层 Helm 部署成功当作面板升级和所有插件验收通过。
