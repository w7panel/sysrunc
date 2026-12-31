# 统一 FS 系统容器验收（2026-12-24）

> 历史验收记录：以下结果产生于 FS 强制 hostUsers:false 的版本。当前源码已改为 hostUsers 可选；这些结果不代表新版非 userns 场景已实测通过。

验收分支 `experiment/runtime-agnostic-fs`，源码 `5d46bc8`，镜像 `it-unified-fs-v2-20261224`，digest `sha256:a528710bd6d791524c1e9f65489d57d126457c26a8721865c77d1727db28a3b2`。共享 FS 恢复预检 `problems=[]`；安装器 `Done.` 且 Ready，宿主 prep/runtime 哈希与镜像一致，宿主服务 active。升级主动重建相关 Pod。

## rootfs 与 FS 独立性

| 配置 | 实际结果 |
| --- | --- |
| 两者都不开 | 保留默认 capabilities/AppArmor，无 sysruncfs |
| 仅 rootfs | hostUsers 省略及 false 均 Ready；文件在保留 PVC 重建后存在，不自动放权 |
| 仅 FS | 必须 hostUsers:false；真实虚拟挂载正常；Ubuntu/Rocky systemd 正常；缺少用户命名空间被 admission 拒绝 |
| FS + rootfs | Ubuntu/Rocky × 默认/runc/crun 六组通过；两项能力同时生效 |

六组系统容器均检查 systemd running、Docker 由 systemd 启动、镜像 pull/run、bridge DNS、HTTP/HTTPS 和宿主访问 Pod 80 端口。新版升级后六组 Pod UID 改变，应用 rootfs 与 Docker nginx 内的原标记均保留，原镜像 `--pull=never` 启动成功，80 端口返回原标记；30 秒窗口 UID/重启数稳定。测试 Deployment/PVC 保留。

## 内层 K3s

第一版暴露默认 cgroup 挂载只读，kubelet 无法创建 kubepods。`5d46bc8` 将 FS 系统容器的默认 cgroup 挂载准备为可写并委派；显式自定义只读 bind mount 保持不变。新版实际 cgroup2 为 rw，内层 API `/readyz` 返回 ok、Node Ready、系统组件和已有应用恢复 Ready，Service HTTP 与完整域名 DNS 通过。本次未重跑内层 Sysrunc 全套安装及嵌套 rootfs 矩阵，不能据此声明该完整矩阵通过。

## 资源视图


新版统一 `sysrunc.io/fs=true`、`hostUsers:false` 下，7 个 Deployment、每个 2 个容器均通过。所有场景直接核对 API 保存的 Pod/容器 resources、宿主逐级 cgroup 的 `cpu.max`/`memory.max`、容器实际 sysruncfs 挂载及 `/proc/meminfo`、`/proc/cpuinfo`、`/proc/stat`、sysfs CPU `online`/`present`。V2 两次最终快照间隔 42 秒，7 个 Pod UID 不变、14 个容器 Ready 且重启数均为 0。

| 场景 | 配置上限 | 容器 A 视图 | 容器 B 视图 |
| --- | --- | --- | --- |
| 仅 Pod | CPU 1500m，内存 768Mi | 2 CPU，768Mi | 2 CPU，768Mi |
| 仅容器 | A 500m/192Mi；B 1500m/384Mi | 1 CPU，192Mi | 2 CPU，384Mi |
| Pod 与容器都有 | Pod 2500m/768Mi；容器同上 | 1 CPU，192Mi | 2 CPU，384Mi |
| 两级 CPU，仅容器内存 | Pod CPU 2500m；容器同上，Pod 未指定内存 | 1 CPU，192Mi | 2 CPU，384Mi |
| 部分容器未指定限额 | Pod 1500m/768Mi；A 500m/192Mi，B 未指定 | 1 CPU，192Mi | 2 CPU，768Mi |
| 仅 requests | Pod 与容器均只设置 requests | 宿主资源视图 | 宿主资源视图 |
| 完全无限额 | 未设置 resources | 宿主资源视图 | 宿主资源视图 |

CPU 可见数量按 quota 向上取整：500m 显示 1，1500m 显示 2；`/proc/cpuinfo` processor 数、`/proc/stat` 的逐 CPU 行数和 sysfs `online`/`present` 一致，分别为 `0` 或 `0-1`。quota 的 500m/1500m 仍由 cgroup 强制执行，显示 2 CPU 不表示可用 2 整核算力。

Pod 级上限是多个容器共享的整体预算，不是每个容器独占一份。仅 Pod 限额时，本次目标 kubelet 同时给各容器写入与 Pod 相同的上限，Pod 父 cgroup 再限制总量；两个容器都看到 768Mi 不表示 Pod 可以使用 1536Mi。设置了更小容器限额时，各容器视图对应自己的上限。第三种需求中 Pod API 的内存字段确实未设置，但 kubelet 自动生成 Pod 内存 cgroup 上限为两个容器 limit 之和（576Mi）；容器视图仍分别为 192Mi/384Mi。

本次需求三种场景与补充边界均未发现错误，无源码修改。现场 Deployment 保留供人工核对。测试未进行资源耗尽或压力负载试验。

最终复验镜像：`it-unified-fs-v2-20261224`。安装器实际 `Done.` 且 Ready 后采集；安装器主动重建了 7 个测试 Pod，稳定观察从新版 Pod 就绪后计算。V2 14 个容器的全部资源视图与 V1 结果相同，断言通过。
