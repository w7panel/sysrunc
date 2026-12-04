# L0 and L1 targets

Use explicit target names and kubeconfigs. These checks are examples to adapt to the installed containerd version and deployment mode; inspect the actual configuration rather than assuming a path or handler name.

| Target | Where to run Kubernetes and CRI commands | Required identity checks |
| --- | --- | --- |
| L0 host cluster | `kubectl --kubeconfig "$L0_KUBECONFIG"`; node or installer logs for host CRI | RuntimeClass handler, loaded containerd `BinaryName`, installed wrapper and `.runtime` file (or environment selection), upstream binary and hash, FS and snapshotter services |
| L1 CKM K3s | From the explicitly named L0 CKM Server Pod, run `/bin/kubectl --kubeconfig /etc/rancher/k3s/k3s.yaml` and `/bin/crictl --runtime-endpoint unix:///run/k3s/containerd/containerd.sock` | Outer Server Pod `hostUsers:false`, outer runtime class and `/dev/fuse`; inner handler `BinaryName`, selected upstream binary, FS and snapshotter sockets, current application sandbox handler |

`ociAdapter.upstreamRuntimePath` in the Chart selects the upstream binary. For an opt-in adapter installation, confirm the loaded CRI `BinaryName` points to `sysrunc-oci-runtime`, then read its adjacent `.runtime` file or configured `SYSRUNC_OCI_RUNTIME`. Record the upstream binary's version and SHA256. If the selected binary was built from `runc/` in this repository, it does not prove the unchanged runtime goal. The old `check-status.sh` in `sysrunc-in-sysrunc-test` is useful for L1 Pod and sandbox checks, but its `/sysrunc` suffix assertion must change for the wrapper.

For L1, identify the CKM Server Pod by an explicit name, namespace, and intended test CKM. Its outer `hostUsers:false` is required for the nested system test; ordinary inner agent, admission, and application Pods do not inherit that requirement. Check the current L1 workload UID and matching CRI sandbox, since an old sandbox may remain in `crictl pods` output.

After installation or runtime switching, verify the loaded containerd config and current Pod sandbox. A rendered Helm value or staged binary alone does not show that containerd loaded it. Inspect the FS daemon's registration and mount activity, then read a real FUSE file inside a fresh workload. For rootfs or PVC cases, record the claim, storage class, Pod UID before and after recreation, and persistent marker. Do not delete a claim to make a retry pass.

The repo's `RUNTIME_AGNOSTIC_VALIDATION.md` records source level FUSE/CRI proof with upstream runc and crun. It does not substitute for L0 or L1 installed node checks.
