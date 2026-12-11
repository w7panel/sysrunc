# Unmodified OCI runtime validation

Branch: `experiment/runtime-agnostic-fs`

## Goal and adapter

The target is to use Sysrunc FS with multiple upstream OCI runtimes without
changing runc source. `fs/cmd/sysrunc-oci-runtime` prepares a bundle and
delegates to the binary named by `SYSRUNC_OCI_RUNTIME` or the adjacent
`sysrunc-oci-runtime.runtime` file. The prep tool changes
the OCI spec before the runtime reads it: FUSE device permission, seccomp
notification, rootfs/PVC preparation, nested security settings, and hooks.
The hook registers the container with FS in `prestart`. For OCI `create`, the
wrapper requests FS mounts before returning, so a later `start` sees them.
For detached and foreground OCI `run`, the wrapper executes `create → mount → start`.
Foreground mode acts as a child subreaper, waits for the init process, returns
its exit status, and honors `--keep`. Both tools share
`fs/oci`; neither imports `runc/`.

FS accepts the standard OCI seccomp listener handoff, including crun's exec
listener with `pid:0`. A pidfd watcher unregisters containers on exit without
the private runc deletion callback.

`make build-oci-adapter` builds the three static FS-owned adapter binaries
without building the modified `runc/` runtime. The normal `make build` also
packages them. The Helm value `ociAdapter.upstreamRuntimePath` selects an
absolute upstream runtime path on each node. The host and nested installers
then stage the adapters, write the adjacent `.runtime` selection file, and
configure their CRI handler's `BinaryName` to use the wrapper. An empty value
keeps the bundled Sysrunc runtime. An isolated containerd 1.7 CRI handler
passes with both upstream runtimes; the host and nested installer paths have
script and Helm rendering tests, but have not run on Kubernetes nodes.

The real FUSE regression selects runc through `SYSRUNC_OCI_RUNTIME` and crun
through the wrapper's adjacent `.runtime` file. Both selection methods pass
the same full daemon scenarios.

## Real FUSE result, 2026-12-03 to 2026-12-04

Escalated execution on this host exposes a working `/dev/fuse`. The full
`sysrunc-fs` daemon ran in a private mount namespace. An OCI bundle with a
static probe ran through the wrapper with each unmodified runtime:
Debian runc 1.1.15+ds1 (`/usr/sbin/runc`) and an extracted Debian crun 1.21
package. The probe reads FUSE files immediately at startup and again through
`exec` inside the container.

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
the container. The wrapper now handles `create` itself:
it waits for the upstream runtime's paused init, asks FS to mount, and only
then returns. A separate `create → start → exec` proof with both runtimes
found a read-only FUSE `/proc/cpuinfo` mount in the paused init's mountinfo
**before** `start`, then read the four virtual files successfully after
`start`. This removes the mount race for the CRI style `create` path.

The automated real FUSE test now covers `create`, detached `run`, and foreground
`run` with both
upstream runtimes, for ordinary FS containers and containers with nested
system security settings. Detached `run` gates startup through `create →
mount → start`; the app reads virtual files immediately and succeeds.
The foreground test first exposed the poststart race on crun: its app exited
with status 10 before the FUSE mount appeared. The gated foreground path now
passes with runc and crun. The test checks immediate FUSE reads, status 42
propagation, `--keep` retention, and default deletion after exit. The wrapper
rejects `--no-subreaper` in foreground FS mode because it must reap init to
return its exit status. A subsequent real FUSE probe verified SIGTERM
forwarding with exit status 143 and cleanup, and `--preserve-fds=1` delivering
an inherited descriptor into init, under both runtimes and security modes.

On 2026-12-04, a real FUSE probe with OCI
`linux.sysctl["net.core.somaxconn"] = "2048"` failed under both upstream
runtimes: the value written by the OCI runtime was not reflected in FS's
virtual `/proc/sys` view. The adapter now sends the OCI sysctl map to FS during
its writable mount phase, before the readonly phase. The probe reads 2048
immediately at startup with both runtimes and both security modes. The
upstream runtime still validates and applies its OCI sysctls; FS then replays
the values into its virtual view. Other sysctl keys remain to be tested.

The foreground console socket probe also passes with both runtimes and both
security modes. It receives a real PTY descriptor over the socket, verifies
stdin, stdout and stderr are terminals inside the container, and reads the
probe's output from the PTY.

The same test also uses a real FS handoff for persistent special directories.
Both runtimes passed rootfs-only and combined FS+rootfs cases with a read-only
rootfs: FS mounted `/var/lib/docker` from a temporary PVC, the app read an
image file copied into it, then wrote a file that the host found in the PVC.
The test deleted each container, recreated it with a new ID and the same PVC,
and verified the new app read the persisted file before writing.
The first version failed because other built-in special mount targets did not
exist in the read-only image. The FS OCI prep now creates each target before
the runtime consumes the spec, rejecting image symlinks along the path.

The initial fixture shared the host network namespace while creating a new
user namespace. In that configuration, `/proc/sys/kernel/*` returned `ENOENT`
and the daemon logged a network `setns` permission error. Adding an OCI
network namespace to the fixture made `/proc/sys/kernel/threads-max` work on
both runtimes. A caller that shares the host network namespace with a new
user namespace still needs a supported policy or an explicit error.

The real probe also exposed a missing creation timestamp: without it, FS
could not produce a valid virtual `/proc/uptime`. The OCI hook now supplies
the registration time to FS. The probe immediately reads `/proc/uptime` and
requires a finite value under 60 seconds in both runtimes.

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
listener; it still requests special mounts through FS. The full daemon test
now proves temporary PVC handoff, special mount I/O, and retention across
container recreation with both runtimes. It does not prove Kubernetes volume
lifecycle or the production snapshotter handoff.

The host installer Bats suite covers opt-in selection, return to the bundled
runtime, invalid paths before stopping the existing service, and same-version
artifact replacement. The nested installer test covers release selection and
repair of a missing `.runtime` file. Both Helm installation modes render the
configured path. `go test -race ./...` in `fs/` and the real FUSE regression
with upstream runc and crun passed after these installer changes.

The real FUSE regression now also starts an isolated containerd 1.7 CRI
service, imports a locally built static image, and configures the `sysrunc`
handler's `BinaryName` to the FS-owned adapter. Through `crictl`, it creates
a Pod sandbox and application container with each upstream runtime, starts the
application, and requires its immediate `/proc/cpuinfo` read to report a real
FUSE mount and content. The same suite separately drives containerd's runc v2
shim through `ctr`. No image registry, modified runc, or fake mount RPC is
involved. The initial CRI attempt hung because the temporary smoke script
launched an older packaged `sysrunc-fs`; using the daemon built from current
source made both runtimes pass. This underscores that runtime and FS builds
must be validated together. The test does not run kubelet, CSI, or the
production snapshotter.

Run focused tests from `fs/`:

```sh
go test ./oci ./seccomp ./cmd/sysrunc-oci-prep ./cmd/sysrunc-oci-hook ./cmd/sysrunc-oci-runtime -count=1
```

Run the **full daemon and real FUSE** regression test from `fs/` as root in a
private mount namespace. It mounts a private tmpfs over `/run/sysrunc` for
its sockets and requires a working `/dev/fuse`:

```sh
SYSRUNC_OCI_FUSE_INTEGRATION=1 \
SYSRUNC_OCI_PRIVATE_MOUNT_NS=1 \
SYSRUNC_OCI_CRICTL=/path/to/crictl \
SYSRUNC_OCI_RUNTIMES='/usr/sbin/runc /path/to/crun' \
unshare -m -p -f --mount-proc --propagation private \
  go test -race -timeout 2m -v ./seccomp \
  -run '^TestOCIRealFuseIntegration$' -count=1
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

1. Verify further virtual sysctl keys and other mount, sysinfo, and read
   interception paths; define behavior for host network namespace sharing.
2. Validate Kubernetes PVC lifecycle, the production snapshotter handoff, and
   failure recovery. Temporary PVC handoff, special mount I/O, and recreation
   retention now pass with both runtimes.
3. Verify the opt-in wrapper through installed host and nested Kubernetes
   nodes with kubelet, CSI, and the production snapshotter. The isolated
   containerd/CRI handler and real FUSE pass with both runtimes, but the Helm
   installation, Pod lifecycle, runtime switching, and recovery have not been
   validated on a live Kubernetes node.
4. Foreground `--no-subreaper` currently returns a clear error for FS
   containers. Exercise interactive console input and terminal resizing.
5. Recheck full daemon recovery and pidfd cleanup during real FUSE workloads.
6. Validate the opt-in `sysrunc.io/seccomp-profile` webhook path on live
   Kubernetes nodes. The generated `sysrunc-fs.json` profile and adapter
   recognition have unit coverage, but kubelet profile loading and listener
   handoff from a mutated Pod have not been verified end to end. This profile
   uses an allow default and replaces runtime default seccomp restrictions.

The experiment proves that the common OCI adapter can register and mount
Sysrunc FS with two upstream runtimes. It is not yet a production replacement
for the current runtime integration.
