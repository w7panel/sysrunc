# Unmodified OCI runtime validation

Branch: `experiment/runtime-agnostic-fs`

## Goal and adapter

The target is to use Sysrunc FS with multiple upstream OCI runtimes without
changing runc source. `fs/cmd/sysrunc-oci-runtime` prepares a bundle and
delegates to the binary named by `SYSRUNC_OCI_RUNTIME`. The prep tool changes
the OCI spec before the runtime reads it: FUSE device permission, seccomp
notification, rootfs/PVC preparation, nested security settings, and hooks.
The hook registers the container with FS in `prestart` and requests its mounts
in `poststart`. Both tools share `fs/oci`; neither imports `runc/`.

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
| Upstream runc | 14 `sysruncfs` mounts in `/proc/self/mountinfo`; `statfs` type `0x65735546` | `/proc/cpuinfo`, `/proc/meminfo`, `/sys/devices/system/cpu/online` returned data | All 14 container mount options changed to `ro` |
| Upstream crun | Same 14 mounts and FUSE type | Same three files returned data | Same `ro` result |

Each runtime command used `unshare -m --propagation private`. The daemon log
showed real FUSE requests, registration, init and exec seccomp listeners, and
unregistration after deletion. The previous conclusion that FUSE was
unavailable came from an artificial device node and was wrong.

The first real probe exposed a timing bug: mounting from `prestart` attached
FUSE before the runtime finished rootfs setup, so no FUSE mount appeared in
the container. Moving the mount RPC to `poststart` made the mounts and three
file reads work on both runtimes. **A startup race remains:** OCI `poststart`
does not guarantee that the application waits for the mount. The tested
application slept before the probe ran. A production adapter must gate
`start` until mounting completes, or use another runtime independent
synchronization point.

`/proc/sys` appears as a FUSE mount, but direct reads of
`/proc/sys/kernel/hostname` and `/proc/sys/kernel/threads-max` returned
`ENOENT` in this fixture. This is a failed virtual proc check. The daemon
also logged an `nsenter` net namespace permission error during one lookup;
its relationship to the missing files is not established.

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

1. Remove the `poststart` race with a runtime independent start gate, then
   repeat the real FUSE test with an application that reads virtual files
   immediately at startup.
2. Diagnose and fix the missing `/proc/sys/kernel/*` reads; verify virtual
   sysctl writes and other mount, sysinfo, and read interception paths.
3. Validate real rootfs/PVC handoff and persistent special mounts with both
   runtimes, including nested containers and failure recovery.
4. Wire the wrapper into containerd/CRI and the production installer; verify
   Kubernetes lifecycle and creation time behavior without private runc
   callbacks.
5. Recheck full daemon recovery and pidfd cleanup during real FUSE workloads.

The experiment proves that the common OCI adapter can register and mount
Sysrunc FS with two upstream runtimes. It is not yet a production replacement
for the current runtime integration.
