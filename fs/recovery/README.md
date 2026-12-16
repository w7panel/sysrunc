# Graceful FUSE session recovery

`--session-recovery` requires kernel BTF, the `fuse_get_req` kprobe,
read syscall tracepoints, BPF ring buffers, pidfds, openat2 and the new mount API.
The service must run under systemd with `FileDescriptorStoreMax` enabled,
`FileDescriptorStorePreserve=yes`, and `Service.DumpFileDescriptorStore` support.
Unsupported hosts fail startup explicitly.

On graceful stop, FS drains registration and seccomp requests, quiesces FUSE
reads/writes, checkpoints registered containers and their original mount policy,
and detaches host FUSE mounts. Systemd retains seccomp listeners. Live-session
restoration requires the same boot and a clean stop. After a host reboot, FS
starts with fresh kernel state; persistent rootfs data remains under the PVC
managed by the snapshotter.

On startup, FS recreates registered views and listeners. BPF reports ENOTCONN/EIO
on checkpointed FUSE devices, deduplicated per namespace/device for one second.
The helper pins the target namespace and root, clones only the matching sysruncfs
mounts, retains their access flags and overlays the old mounts. It also pins the
host procfs FD directory before entering a container mount namespace: the
container's `/proc/self` may not resolve the helper's host PID. Nested FUSE
mounts are repaired from leaves toward parents, with a fresh mount scan between
passes. A shared parent under `/proc` or `/sys` is changed to a slave in the
target namespace before replacement so the new mount cannot propagate outward.
If that parent has no master, Linux makes it private; later mount propagation
from its former peer group is no longer received in that namespace. One
startup scan checks registered containers and mount namespaces in their cgroup subtrees;
subsequent recovery uses BPF fault events. The scan does not inspect unrelated
host processes. New opens recover; already-open descriptors remain attached to
the disconnected session.
No host `/proc` passthrough is used.

Without `SYSRUNC_FD_BROKER_SOCKET`, this is same-boot graceful replacement,
not crash recovery. The nested K3s startup script can run a separate FD
broker and enable periodic crash checkpoints; that path can inspect a dirty
checkpoint only when retained listeners and live container identities are
present. An isolated systemd FD Store test verifies listener handoff after
its manager exits, but does not by itself prove full FS daemon crash recovery.
When a systemd-managed FS is explicitly switched to a broker, startup
validates the activation listeners against systemd's FD Store, copies all of
them to the broker, then removes the systemd copies one by one. A missing
broker leaves the systemd copies intact for retry. Once removed, listener
survival depends on the broker process; keep it supervised separately from
FS. The experimental host unit starts the broker before FS and keeps it
running across ordinary Sysrunc restarts. A broker crash with retained
listeners is not recoverable by restarting the broker alone.
A dirty checkpoint without that broker,
PID reuse, unknown prior mounts, incomplete registration, a shared parent
outside `/proc` or `/sys`, unsupported child-mount propagation that remains
after leaf repair, or a replacement
hiding child mounts is rejected. The first installation over a
legacy daemon requires recreating its affected containers: that daemon has neither
a checkpoint nor retained listeners. Subsequent restart validation must preserve
Pod UIDs and process identities, not recreate Pods to mask a recovery failure.

Regenerate the checked-in CO-RE objects with clang and libbpf headers using
`go generate ./recovery` on the target architecture. Both architectures use
`recovery/bpf/faults.c`; no host-specific vmlinux header is embedded.

Local kernel tests (in addition to ordinary `go test -race ./...`):

```sh
SYSBOX_RECOVERY_PRIVILEGED=1 go test -race ./recovery -v
```

They use isolated FUSE servers and namespaces, verify first-fault and expired-cooldown
deduplication under concurrent reads, batch recovery of two independent devices,
new-open recovery, stale-descriptor failure, mount flags and retry idempotency.
