# gVisor (`runsc`) acceptance

Use dedicated disposable outer Kubernetes Pods on the requested node. First
record `runsc --version`, its absolute path and SHA256, the loaded containerd
runtime configuration, and the chosen snapshotter. If `runsc` is absent,
record the case as not run; install it only in the authorized test cluster.

First check for `containerd-shim-runsc-v1` and configure a dedicated direct
handler with `runtime_type = "io.containerd.runsc.v1"`. Do not assume the
generic runc v2 shim can launch runsc: the 218 trial below failed at network
namespace setup. Verify a direct runsc Pod before creating an adapter handler.
The current FS-owned OCI adapter is invoked through the runc v2 shim; a
`sysrunc-runsc` handler is an experimental compatibility check until there is
a proven shim integration. If the direct handler succeeds, create a separate
adapter handler whose `BinaryName` is a copy of `sysrunc-oci-runtime` and
whose adjacent `.runtime` file points to `runsc`. Check each fresh Pod's UID
and current CRI sandbox handler. The adapter case must use the Sysrunc
snapshotter and FS annotations if testing writable rootfs. Inspect
`sysrunc-oci-prep` logs and the OCI runtime error separately.

For each handler, run the Oowy Ubuntu 22.04 and Rocky Linux 10 images with
`hostUsers` omitted and with `hostUsers: false`, using distinct Pod names and
PVCs. Follow [the Oowy acceptance](oowy-default-runc.md) for systemd, Docker,
network, `/proc` CPU and memory, and rootfs persistence. Require a real
`sysruncfs` mount and virtual-file read for the adapter cases. gVisor may
virtualize or reject host FUSE, seccomp notification, cgroups, or user
namespaces; record the precise Pod event and runtime log for each failure
instead of treating a direct runsc Pod as proof of FS support.

Do not replace the cluster's default runc handler. Remove only the dedicated
gVisor test handlers after collecting evidence; preserve test PVCs for review.

## 218 initial trial (2026-12-16)

The host had no `runsc` or runsc shim. A static Debian runsc
0.0~20240729.0 binary (SHA-256
`ce52e04038baa76d6069afae5fc1bee60c153bbf0276f2c3c25506553526f38f`)
was placed on the test node. Dedicated direct and adapter handlers were
configured under `io.containerd.runc.v2`; this was a compatibility probe,
not a proper gVisor shim installation. The direct `hostUsers:false` Pod
failed before sandbox creation because CRI reported that the handler does
not support user namespaces. With `hostUsers` omitted, both direct and
adapter Pods failed during runsc start: `cannot run with network enabled in
root network namespace`. Admission rejected `sysrunc.io/fs: "true"` on the
adapter RuntimeClass, so no FS-enabled runsc Pod was tested. Systemd,
Docker, networking, and `/proc` acceptance remain unpassed for gVisor.
The probe Pods, RuntimeClasses, drop-in, binaries, and failed sandboxes were
removed, and K3s was restarted. The node and existing acceptance Pods
returned Ready.

### 218 current runsc and shim trial (2026-12-16)

The verified gVisor `release-20261207.4` x86_64 bundle (SHA-256
`bbec3ad65c71044ef77c5af01a6e963c8800ef9f3898c7310e59353f39c02959`)
included `runsc`, `containerd-shim-runsc-v1`, and the required `gvisor-bin/`
sidecars. Install the full bundle for a trial; installing only runsc and shim
made sandbox startup fail because `gvisor_sentry` was missing. The dedicated
`io.containerd.runsc.v1` handler on K3s 1.37.1/containerd 2.3.4 reported
`user_namespaces: true` in `crictl info`. Thus the 2024 runsc and generic shim
were responsible for the earlier *feature advertisement* rejection.

The new `hostUsers:false` BusyBox Pod passed kubelet's handler check but
failed runsc sandbox creation: `gofer: error setting namespace of type user
and path .../pinned-namespaces/user: invalid argument`. gVisor upstream issue
[#13303](https://github.com/gvisor/gvisor/issues/13303) and unmerged fix
[#14996](https://github.com/gvisor/gvisor/pull/14996) describe this exact
CRI pod user namespace path. The proposed fix keeps gofer in the host user
namespace while setting up bind mounts: joining the pinned Pod user namespace
from gofer fails, and a newly mapped namespace cannot access host-owned mount
sources. The PR also covers sandbox user namespace preparation and rejects
the unsupported combination of a Pod user namespace with runsc's host
network mode. As of 2026-12-16 the PR is open and unmerged. Do not count
`user_namespaces: true` as a pass: require the Pod to start and inspect its
UID map. Re-test with a gVisor build that contains the fix before treating
`hostUsers:false` as supported.

With `hostUsers` omitted, a direct BusyBox Pod started under the runsc
handler. Its default sandbox network could not reach cluster DNS, while a
same-node default-runc BusyBox Pod resolved the same name. A second runsc
handler with `[runsc_config] network = "host"` still gave the Pod its own CNI
IP and resolved `kubernetes.default.svc.cluster.local`; an external CCR HTTPS
request reached the registry and returned HTTP 401. The flag selects gVisor's
host network stack within the Pod's network namespace; it does not set
Kubernetes `hostNetwork: true`.

The direct Oowy Ubuntu 22.04 and Rocky 10 images were also tried with the
host-network-stack handler and `hostUsers` omitted. Ubuntu's PID 1 was
`systemd`, but `systemctl is-system-running` returned `offline`, and
`/run/systemd/system` was absent. It resolved cluster DNS and reported the
configured two CPUs and 3 GiB in `/proc`. Rocky's container exited 255 and
entered `CrashLoopBackOff` without application logs. Neither image passed
systemd, Docker, or FS acceptance. Record exact failure events and keep
direct runsc results separate from the untested FS adapter path.
