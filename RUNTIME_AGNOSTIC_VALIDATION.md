# Unmodified OCI runtime validation

Branch: `experiment/runtime-agnostic-fs`

## Goal and adapter

The target is to use Sysrunc FS with multiple upstream OCI runtimes without
changing runc source. `fs/cmd/sysrunc-oci-runtime` prepares a bundle and
delegates to the binary named by `SYSRUNC_OCI_RUNTIME`. The prep tool changes
the OCI spec before the runtime reads it: FUSE device permission, seccomp
notification, rootfs/PVC preparation, nested security settings, and hooks.
The hook registers the container with FS in `prestart`. For OCI `create`, the
wrapper requests FS mounts before returning, so a later `start` sees them.
For OCI `run`, a `poststart` hook requests the mounts. Both tools share
`fs/oci`; neither imports `runc/`.

FS accepts the standard OCI seccomp listener handoff, including crun's exec
listener with `pid:0`. A pidfd watcher unregisters containers on exit without
the private runc deletion callback.

## Real FUSE result, 2026-12-03

Escalated execution on this host exposes a working `/dev/fuse`. The full
`sysrunc-fs` daemon ran in a private mount namespace. An OCI bundle with a
static sleeper and probe ran through the wrapper with each unmodified runtime:
Debian runc 1.1.15+ds1 (`/usr/sbin/runc`) and an extracted Debian crun 1.21
package. Each probe ran with `exec` inside the container.

| Runtime | FUSE in container | Virtual file reads | Readonly rootfs |
| --- | --- | --- | --- |
| Upstream runc | 14 `sysruncfs` mounts in `/proc/self/mountinfo`; `statfs` type `0x65735546` | `/proc/cpuinfo`, `/proc/meminfo`, `/proc/sys/kernel/threads-max`, `/sys/devices/system/cpu/online` returned data | All 14 container mount options changed to `ro` |
| Upstream crun | Same 14 mounts and FUSE type | Same four files returned data | Same `ro` result |

Each runtime command used `unshare -m --propagation private`. The daemon log
showed real FUSE requests, registration, init and exec seccomp listeners, and
unregistration after deletion. The previous conclusion that FUSE was
unavailable came from an artificial device node and was wrong.

The first real probe exposed a timing bug: mounting from `prestart` attached
FUSE before the runtime finished rootfs setup, so no FUSE mount appeared in
the container. Moving the mount RPC to `poststart` made the mounts and three
file reads work on both runtimes. The wrapper now handles `create` itself:
it waits for the upstream runtime's paused init, asks FS to mount, and only
then returns. A separate `create → start → exec` proof with both runtimes
found a read-only FUSE `/proc/cpuinfo` mount in the paused init's mountinfo
**before** `start`, then read the four virtual files successfully after
`start`. This removes the mount race for the CRI style `create` path.

**A startup race remains for `run`:** OCI `poststart` does not guarantee that
the application waits for the mount. The tested `run` application slept
before the probe ran. `run` needs a gated path before production use.

The initial fixture shared the host network namespace while creating a new
user namespace. In that configuration, `/proc/sys/kernel/*` returned `ENOENT`
and the daemon logged a network `setns` permission error. Adding an OCI
network namespace to the fixture made `/proc/sys/kernel/threads-max` work on
both runtimes. A caller that shares the host network namespace with a new
user namespace still needs a supported policy or an explicit error.

## Other validation

The opt in `TestOCIRuntimeSeccompListenerIntegration` builds an OCI fixture,
uses the actual FS syscall tracer and standard kernel seccomp FDs, and uses a
minimal RPC server to record mount requests. It runs runc and crun in FS,
nested FS, and rootfs only modes. The fixture verifies registration, mount
request order, init and exec listeners, notification processing, and cleanup.
The mount RPC callback is fake and does not prove FUSE.

The `fs/oci` tests exercise PVC seeding in a temporary CSI shaped directory,
repeated preparation, special directory configuration, nested security
settings, cgroup preparation, and kmsg. Relative OCI `root.path` is resolved
from the bundle. Rootfs only mode does not register FS or install a seccomp
listener; it still requests special mounts through FS. These tests do not yet
prove a real Kubernetes PVC handoff with nested containers.

Run focused tests from `fs/`:

```sh
go test ./oci ./seccomp ./cmd/sysrunc-oci-prep ./cmd/sysrunc-oci-hook ./cmd/sysrunc-oci-runtime -count=1
```

Run the opt in listener test in a private mount namespace after stopping the
full daemon, since both use `/run/sysrunc` sockets:

```sh
SYSRUNC_OCI_INTEGRATION=1 \
SYSRUNC_OCI_RUNTIMES='/usr/sbin/runc /path/to/crun' \
unshare -m --propagation private go test -race -v ./seccomp \
  -run TestOCIRuntimeSeccompListenerIntegration -count=1
```

## Work remaining for the final goal

1. Remove the `poststart` race for OCI `run`, then test an application that
   reads virtual files immediately at startup. The `create` path already
   gates `start` on FS mounting.
2. Verify virtual sysctl writes and other mount, sysinfo, and read
   interception paths; define behavior for host network namespace sharing.
3. Validate real rootfs/PVC handoff and persistent special mounts with both
   runtimes, including nested containers and failure recovery.
4. Wire the wrapper into containerd/CRI and the production installer; verify
   Kubernetes lifecycle and creation time behavior without private runc
   callbacks.
5. Recheck full daemon recovery and pidfd cleanup during real FUSE workloads.

The experiment proves that the common OCI adapter can register and mount
Sysrunc FS with two upstream runtimes. It is not yet a production replacement
for the current runtime integration.
