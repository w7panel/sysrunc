# 同条件空闲运行时对照

比较 direct、adapter 无 FS、adapter 有 FS 时，镜像、snapshotter、资源限额和采样窗口必须一致。直接 handler 需在隔离测试环境预先配置，避免安装器再次将其纳入代理；以已加载配置和 sandbox 身份证明 direct 路径。

使用 `scripts/generate-idle-runtime-manifest.py --node NODE` 生成清单，显式传入各 `--direct-RUNTIME-class` 与 `--adapter-RUNTIME-class`。脚本不创建 RuntimeClass，所有 handler 和 RuntimeClass 须事先存在。用同样参数运行 `scripts/compare-idle-runtime-load.py`，并提供 kubeconfig、agent Pod 与仓库外 output 路径。

每组记录 UID、重启数、上游路径、shim/cgroup 和 FS daemon CPU/RSS；前后身份不变才可比较。共享 daemon 的整体 CPU 不能全部归因于某一组。计时和稳态 CPU 分别使用 compare-oci-overhead.py、compare-k8s-overhead.py、compare-steady-load.py。

原始 CSV/JSON 保存在仓库外。记录样本量、测量窗口、基线和候选制品，不能把共享节点的相对 perf 占比当成服务总 CPU 的因果结论。
