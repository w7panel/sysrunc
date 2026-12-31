# sysrunc Helm Chart

This chart installs the Sysrunc Kubernetes resources, including the runtime
installer and admission backend.

## Publish

推送 `v<version>` Git tag 会触发 GHCR 镜像和 GitHub Release Chart 发布。
Chart 包输出到 `dist/charts/`，CI 按 tag 版本覆盖包内的 `version` 与
`appVersion`。

`make full` 仍用于单独的 ZPK 和 CCR 发布流程。它先构建并推送镜像，
再使用 ZPK v2 CLI 拉取 `w7panel-sysrunc` 应用、更新 Helm 内容并发布到
`zpk.idc.w7.com`。设置 `ZPK_DOCKER_PASSWORD`（或现有的
`ZPK_IDC_PASSWORD`）；需要其他账号、应用或仓库时分别设置
`ZPK_DOCKER_USERNAME`、`ZPK_NAME`、`ZPK_HOST`。默认使用
`/usr/local/bin/zpk`；该文件不存在时，按 `github-proxy-fetch` 规则从
带 `https://gh-proxy.org/` 前缀的地址下载。可通过 `ZPK_BIN` 指定其他路径。
`VERSION` 默认取 `Chart.yaml` 的版本；指定 `make full VERSION=0.1.14`
时，Helm 打包使用 `--version` 和 `--app-version` 覆盖两项版本，镜像标签为
`v0.1.14`。ZPK 包内的 Chart 会将 `installer.image.repository` 和
`installer.image.tag` 设置为本次构建使用的 `IMAGE_REPO` 和 `IMAGE_TAG`，
默认指向 CCR。单独执行 `make package-chart` 仍保留源 Chart 的 GHCR 默认值。
镜像和 ZPK 发布成功后，默认把当前分支推送到 `origin`，创建并推送注释 tag
`v0.1.14`；tag 会触发上面的 GitHub Release 流程。自动打 tag
要求工作区干净、版本为 `x.y.z`，且本地和远端均没有同名 tag。需要只发布
镜像与 ZPK 时传入 `PUBLISH_GIT_TAG=false`。发布失败不会打 tag；若发布成功
但 Git 推送失败，检查并单独补推，不要直接重跑整条发布命令。

Use the Helm release name `w7panel-sysrunc` in both the outer cluster and
each CKM inner cluster. The installer DaemonSet is named
`w7panel-sysrunc-installer` in both clusters, and both use `installer.image`.
Admission has a separate resource name and uses the same image.

## Values

### Installation mode

`installMode` defaults to `auto`; an empty value also selects automatic detection.
The chart queries DaemonSets in `default`, following CKM's `createAgent` identity:
an agent labeled `k3k-agent-pod=true` with `IS_CHILD=true` in its container environment
selects `nested`. Otherwise it selects `host`. Explicit `host` or `nested` skips
detection. The mode is resolved consistently for all chart resources.

Automatic detection requires API access to get the `kube-system` namespace and
list DaemonSets in `default`. Offline `helm template`/`helm lint` must use
`--set installMode=host` or `--set installMode=nested`; connected previews can use
`--dry-run=server`. A CKM without its panel agent yet must explicitly select
`nested`. Existing releases that saved `installMode=host` must change it to
`auto` to enable detection; `--reuse-values` retains the saved override.

### RuntimeClass

Chart 不创建 RuntimeClass。只修改默认 handler；第三方配置保留。用户可省略 RuntimeClass 或指定已有 runc/crun 等类。FS 或 rootfs 启用时，实际 Pod 将原类名及 handler 存入注解并清空 runtimeClassName；adapter 通过节点本地表选择上游。普通 Pod 不改写。宿主完整 FS 同时开启系统容器权限，hostUsers 可省略或显式选择；内层 FS 自动采用仅 FUSE 视图模式，不安装 seccomp listener、不启动 FD broker、不自动增加系统容器权限；rootfs-only 不放权。admission 限制到默认入口与目标上游均就绪的节点。内层安装器更新模板后会重启 K3s，保留已有 Pod。

启用 `snapshotter.enabled` 时，普通 `overlayfs/native` handler 接入 Sysrunc snapshotter，已有 Sysbox 等专用 snapshotter 保留。升级期间不会清空仍有效的 adapter 能力标签；仅配置工具更新不批量删除已有 Pod。

### Node Selector

By default, the chart does not restrict Sysrunc resources to labeled nodes. To
install Sysrunc only on nodes with a specific label, set the shared node selector:

```yaml
nodeSelector:
  sysrunc-runtime: running
```

When set, the same label selector is applied to the installer DaemonSet, the
admission Deployment, and the nested installer DaemonSet. Label the target nodes
before using this option:

```bash
kubectl label node <node-name> sysrunc-runtime=running
```

To use a custom label, set `nodeSelector` to the desired key/value map.

| Value | Default | Description |
| --- | --- | --- |
| `nodeSelector` | `{}` | 安装器 DaemonSet 和 admission Deployment 共用的节点选择器。 |

### Images

The installer and admission backend use the same image. When the
installer tag is empty, the chart defaults it to `v{{ .Chart.AppVersion }}`.

| Value | Default | Description |
| --- | --- | --- |
| `installer.image.repository` | `ghcr.io/w7panel/sysrunc` | Installer image repository. |
| `installer.image.tag` | `""` | Installer image tag; defaults to `v{{ .Chart.AppVersion }}`. |

Images are pulled directly from the public GHCR repository by default. On a
cluster that cannot reach GHCR, set `installer.image.repository` and
`installer.image.tag` to an accessible mirror containing the same build.

### Installer

For an explicit L0 node rollback, first run a Helm upgrade with
`--reuse-values --set installer.action=cleanup --wait`. The installer cleans
each selected host and becomes Ready only after node cleanup completes. Then
uninstall the Helm release or set `installer.action=install` to reinstall.
The cleanup action is valid only in host mode. A node selector using the
`sysrunc-runtime` label is rejected because cleanup removes that label.

内层模式通过 `installer.image` 运行安装器。外层运行时向 CKM Server 提供 `/dev/fuse`，Server Pod 不需要声明 FUSE volume；`/var/lib/rancher/k3s` 需要持久化。agent 将发布二进制保存在该目录，并在 K3s 或 agent 重启后协调。卸载前检查仍在运行的 Sysrunc 注解 Pod，随后停止 agent、恢复原 containerd 模板。Helm 卸载完成后重启 CKM Server，使 containerd 加载恢复的模板。卸载与恢复检查见[运行时验收 skill](../../skills/sysrunc-runtime-validation/SKILL.md)。

| Value | Default | Description |
| --- | --- | --- |
| `installer.action` | `install` | Host mode action: `install` or explicit node-level `cleanup`. |
| `installer.shimProxy` | `true` | host 模式部署独立的 sysrunc-shim-proxy 服务，代理启动内层使用 runc v2 shim 的全部 Pod（含普通 Pod、FS Pod 和 sandbox），避免继承外层 seccomp；nested 模式不启动此代理。 |
| `installer.podLabels` | `{}` | Extra labels for installer pods. |
| `installer.podAnnotations` | `{}` | Extra annotations for installer pods. |

宿主代理运行于独立的 `sysrunc-shim-proxy.service`，FS 不再监听代理 socket 或创建 shim。`installer.shimProxy` 控制该服务，内层仍只运行视图 FS。socket 目录保持 `/run/sysrunc/shim-proxy`，适配器按原条件挂入外层 K3s 容器。

OCI hook 在未挂入容器的 `/run/sysrunc/shim-identities` 写入宿主专用身份记录。代理验证启动时间、boot ID、调用者 namespace/cgroup 和 bundle FD；过期记录不能授权。升级时仅迁移同一启动周期、仍存活且已挂载代理目录的旧 FS 容器身份，后续请求不依赖 FS 在线。已有 shim 已移出代理服务 cgroup，代理服务重启不应终止它们；现场升级需按运行时验收 skill 检查恢复和生命周期。

### Admission

Chart 默认部署 admission backend，使用 `installer.image`。设置 `admission.enabled=false` 可关闭对应 Deployment、Service 和 RBAC；带 Sysrunc 注解的 Pod 将失去路由检查与节点约束。

| Value | Default | Description |
| --- | --- | --- |
| `admission.enabled` | `true` | 部署 admission backend、Service 和所需 RBAC。 |
| `admission.replicas` | `1` | Admission backend replica count. |
| `admission.containerdConfigPath` | `""` | 可选的宿主 containerd 配置目录绝对路径；留空时探测 K3s/containerd 常用路径。 |
| `admission.podLabels` | `{}` | Extra labels for admission pods. |
| `admission.podAnnotations` | `{}` | Extra annotations for admission pods. |

非 K3s 集群可将 `admission.containerdConfigPath` 设为包含 `config.toml` 的宿主目录：

```bash
helm upgrade --install w7panel-sysrunc ./charts/sysrunc \
  --set admission.containerdConfigPath=/etc/containerd
```

### Snapshotter

安装器默认启用 `snapshotter.enabled`，安装 `sysrunc-snapshotter` 服务并配置 containerd proxy snapshotter。rootfs 持久化依赖该服务；仅创建 PVC 和注入 sidecar 不代表容器根目录已经落到 PVC。显式设置为 `false` 可关闭，但不能用于需要 rootfs 持久化的安装。

直接安装 `make full` 生成的 Chart，无需额外 `--set` 即启用 snapshotter 和 host 模式的 shim 代理。使用 `--reuse-values` 升级时，旧 release 中显式保存的 `false` 仍会覆盖新默认值，需显式设置 `snapshotter.enabled=true` 和 `installer.shimProxy=true`。升级后仍须验证实际 rootfs 挂载与内层 Pod 创建。

| Value | Default | Description |
| --- | --- | --- |
| `snapshotter.enabled` | `true` | 安装并配置 sysrunc-snapshotter，支持 rootfs 持久化。 |
