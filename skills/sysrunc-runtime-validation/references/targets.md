# L0 and L1 targets

Use explicit target names and kubeconfigs. These checks are examples to adapt to the installed containerd version and deployment mode; inspect the actual configuration rather than assuming a path or handler name.

| Target | Where to run Kubernetes and CRI commands | Required identity checks |
| --- | --- | --- |
| L0 CKM Server Pod on host cluster | `kubectl --kubeconfig "$L0_KUBECONFIG"` for the named CKM Pod; node or installer logs for host CRI | CKM Pod UID and matching sandbox handler, `hostUsers:false`, loaded containerd `BinaryName`, installed wrapper and `.runtime` file (or environment selection), upstream binary and hash, FS and snapshotter behavior in the CKM |
| L1 CKM K3s | From the explicitly named L0 CKM Server Pod, run `/bin/kubectl --kubeconfig /etc/rancher/k3s/k3s.yaml` and `/bin/crictl --runtime-endpoint unix:///run/k3s/containerd/containerd.sock` | Outer Server Pod `hostUsers:false`, outer runtime class and `/dev/fuse`; inner handler `BinaryName`, selected upstream binary, FS and snapshotter sockets, current application sandbox handler |

`ociAdapter.upstreamRuntimePath` in the Chart selects the upstream binary. The default host image bundles an unmodified `opencontainers/runc` build at `/usr/bin/sysrunc`; nested mode selects K3s' `/bin/runc`. Confirm the loaded CRI `BinaryName` points to `sysrunc-oci-runtime`, then read its adjacent `.runtime` file or configured `SYSRUNC_OCI_RUNTIME`. Record the upstream binary's version and SHA256. For an L1 Pod, compare its current CRI sandbox UID and handler with the Pod UID; check the loaded `BinaryName` directly because the adapter path ends in `/sysrunc-oci-runtime`.

Identify the L0 CKM Server Pod by an explicit name, namespace, and intended test CKM before either L0 or L1 checks. Its outer `hostUsers:false` is required for the nested system test; ordinary inner agent, admission, and application Pods do not inherit that requirement. Check the current L1 workload UID and matching CRI sandbox, since an old sandbox may remain in `crictl pods` output. Do not count a separate L0 Pod as a CKM systemd or Docker workload.

When creating a fresh CKM through the `w7panel-ckm` `Ckm` CR, inspect the
generated Server Deployment before assessing K3s. The current controller
adds `sysrunc.io/rootfs-rw-layer` only for the literal `sysrunc` runtime
class. A `sysrunc-crun` class without controller support leaves the K3s
rootfs unwritable, so the CKM cannot establish an outer crun result. Keep
the fresh CKM's system PVC and record both the CKM Server Pod UID and inner
K3s node status before and after a Server Pod recreation.

After installation or runtime switching, verify the loaded containerd config and current Pod sandbox. A rendered Helm value or staged binary alone does not show that containerd loaded it. Inspect the FS daemon's registration and mount activity, then read a real FUSE file inside a fresh workload. For rootfs or PVC cases, record the claim, storage class, Pod UID before and after recreation, and persistent marker. Do not delete a claim to make a retry pass.

On 218, `k3s crictl pods` can list a `SANDBOX_READY` Pod while `crictl
inspectp` returns NotFound for the same ID. This occurred on both default
runc and `sysrunc-crun` sandboxes, so it is not evidence of a Sysrunc-only
failure. When that occurs, verify the unchanged sandbox ID and matching Pod
UID, then inspect that ID through
`k3s ctr -n k8s.io containers info`. Its `Runtime.Options` contains the
actual adapter `BinaryName`; compare it with the loaded handler config and
the adapter's adjacent `.runtime` file. Record the CRI inspection failure
separately rather than treating the RuntimeClass label as runtime proof.
`crictl inspect` expects a container ID; passing it a sandbox ID and getting
NotFound does not show that the sandbox exited.

For an **outer Kubernetes crun** comparison, use a dedicated CRI handler and
RuntimeClass so the default runc handler and existing Pods keep their selected
runtime. A direct `crun` handler checks Kubernetes support for that binary;
a `sysrunc-crun` handler with `BinaryName` set to a separate copy of the
Sysrunc OCI adapter and its adjacent `.runtime` file set to crun checks the
FS adapter. Verify both handlers in the loaded CRI configuration and inspect
each new Pod's current sandbox: require its Pod UID, `runtimeHandler`,
`binary_name`, and snapshotter. For an FS Pod, also require a real `sysruncfs`
mount, seccomp mode 2, and a successful virtual file read. Repeat systemd
and Docker workload checks separately; a crun child inside Docker does not
establish that the outer Kubernetes sandbox used crun. If the test handler
is configured through a node-local containerd drop-in, record it and the
required K3s reload as test setup, not as a chart-managed installation.

For a direct youki comparison on 218, run `youki features` before creating a
`hostUsers:false` Pod. Official youki v0.8.0 GNU and musl builds report
`linux.mountExtensions.idmap.enabled=false`; the v0.8.0 source and upstream
main at `e3559c7` reject ID-mapped mounts. The 218 K3s/containerd handler
therefore refuses `hostUsers:false` before sandbox creation. Test omitted
`hostUsers` separately, and report the user namespace case as unsupported.
Do not change the reported OCI features to bypass this gate: the runtime's
mount validation would still reject the required mounts.

For the Oowy Ubuntu 22.04 image, a fresh crun Pod that starts `/sbin/init`
without first generating SSH host keys can become Ready but report
`systemctl is-system-running=degraded`: `ssh.service` fails its `sshd -t`
precheck because `/etc/ssh/ssh_host_*` is absent. This is image startup
setup, not evidence that crun or Sysrunc FS failed. Recreate the named test
Pod with `command: ["/bin/sh", "-ec", "ssh-keygen -A; exec /sbin/init"]`;
require `running` systemd, active `ssh.service`, and zero failed units on
the new Pod UID. Apply the same bootstrap for both omitted `hostUsers` and
`hostUsers: false`. See the [default runc Oowy check](oowy-default-runc.md)
for the equivalent image behavior.

For L1, test the FS state channel itself (`sysrunc-oci-prep --check-fs` when the installed release supports it). A listening `sysfs.sock` does not establish that the pathname reaches FS: compare its Unix `SO_PEERCRED` PID with `sysfs.pid` if RPC reports `unknown service`. Also check that the snapshotter's socket pathname exists and its RPC responds. Preserve running FS and snapshotter processes when rootfs workloads depend on them; collect socket path, listener inode, peer PID, and daemon logs before recovery.

The repo's `RUNTIME_AGNOSTIC_VALIDATION.md` records source level FUSE/CRI proof with upstream runc and crun. It does not substitute for L0 or L1 installed node checks.
