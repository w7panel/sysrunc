# Sysrunc workspace notes

## Branches

- `main` is the release branch. Its default CRI handler uses the bundled
  Sysrunc runtime, which is based on runc. Keep release and production changes
  here.
- `experiment/runtime-agnostic-fs` explores removing Sysrunc FS's dependency
  on the modified, bundled runc runtime. Its optional OCI adapter prepares the
  bundle and coordinates FS mounts, then runs an unmodified upstream OCI
  runtime such as runc or crun. This still requires an OCI runtime; the goal is
  to avoid depending on a particular runc fork. An empty
  `ociAdapter.upstreamRuntimePath` uses the upstream runc built into the image
  on the host, or K3s' runc when nested. The `runc/` source directory has
  been removed from this branch. See
  `RUNTIME_AGNOSTIC_VALIDATION.md` on that branch for tested behavior and
  remaining validation gaps.

## Validation skills by branch

- On `experiment/runtime-agnostic-fs`, use
  `skills/sysrunc-runtime-validation/SKILL.md` for runtime, FS, systemd, and
  Docker validation.

## 文档语言

- 后续新增或修改的验证记录、排障结论、验收说明及项目 skill 正文使用中文；命令、文件名、配置字段、日志原文和产品专有名词保留原样。
- 修改已有英文记录时，将本次实际修改的段落改写为中文；无需为了单次变更翻译整份历史文档。

## L2 rootfs startup

For a Pod using `sysrunc.io/rootfs-rw-layer`, the first app container start can
report `sysrunc sidecar oci spec unavailable` while the injected
`sysrunc-rootfs` sidecar is being created. This first error can be ignored **if
the app container retries and the Pod becomes Ready**. Check the final Pod
status and exercise the rootfs layer; do not mark a Pod that remains in
`StartError` as passed. A disposable test Pod with `restartPolicy: Never` can
remain stuck after the first error, so use the normal `Always` policy when
testing this behavior.

On 218, the dedicated CKM `ckm-sysrunc-fresh-1125` passed this check with the
published `w7panel-sysrunc:v0.1.0` image: nginx recovered after one restart,
and a file written to `/root` survived Pod recreation with the same rootfs
PVC. Keep the PVC when recreating the named test Pod.
