# Unmodified OCI runtime validation

Branch: `experiment/runtime-agnostic-fs`

## Goal and prototype

Keep Sysrunc FS usable with OCI runtimes whose source has not been changed.
The prototype adds three binaries outside `runc/`:

- `fs/cmd/sysrunc-oci-runtime` calls the prep tool on `create` or `run`, then
  replaces itself with the runtime selected by `SYSRUNC_OCI_RUNTIME`.
- `fs/cmd/sysrunc-oci-prep` reads the OCI bundle's `config.json` before the
  runtime starts, adds FS seccomp notifications and an OCI prestart hook.
- `fs/cmd/sysrunc-oci-hook` reads the OCI state from stdin, uses the state PID
  and bundle spec to pre-register and register with FS, then requests the FS
  mounts before the application starts.

The shared adapter code is in `fs/oci`. It imports the OCI spec and Sysrunc IPC
packages, with no import from `runc/`. FS accepts both its existing private
listener handoff and the standard OCI `ContainerProcessState` plus SCM_RIGHTS
FD handoff. A standard listener can arrive before the prestart hook; FS waits
up to 45 seconds for registration before retaining and polling it.

## Tests and observed result

Focused tests:

```sh
cd fs
go test ./oci ./seccomp ./cmd/sysrunc-oci-prep ./cmd/sysrunc-oci-hook ./cmd/sysrunc-oci-runtime -count=1
```

This passed. The socket protocol test covers both listener formats. The prep
test checks the generated hook and notification profile. The hook tests check
ordinary-container bypass and the FS registration call order. The wrapper test
checks OCI bundle argument parsing.

On this host, `/usr/sbin/runc` is Debian runc 1.1.15+ds1. A Debian crun 1.21
package and its missing `libyajl2` dependency were downloaded and extracted
under `/tmp/sysrunc-oci-proof`; neither was installed. The real OCI bundle
contained a static C program that writes `upstream-runc-hello`. It used the
output of `sysrunc-oci-prep` with `sysrunc.io/fs=true`.

| Runtime | Application | OCI prestart hook | OCI listener FD |
| --- | --- | --- | --- |
| Unmodified runc 1.1.15 | Exited successfully; printed `upstream-runc-hello` | Pre-register, register, mount RPC in order | One `anon_inode:seccomp notify` FD, `fds=["seccompFd"]`; `openat` and `getdents64` notifications observed |
| Unmodified crun 1.21 | Exited successfully; printed `upstream-runc-hello` | Same three RPCs in order | Same standard FD handoff; no notification before exit |

The wrapper was also run with `SYSRUNC_OCI_RUNTIME=/usr/sbin/runc` against an
unprepared FS bundle. It added the hook and seccomp profile automatically,
then the application exited successfully. The fake FS received pre-register,
register and mount in order, and the listener received the standard FD plus
`openat` and `getdents64` notifications. This test ran in a private mount
namespace (`unshare -m --propagation private`) so container mounts could not
propagate to the host.

Both unmodified runtimes also passed an isolated `run -d` followed by `exec`
of the static application. runc sent a standard listener with the exec PID;
crun sent a standard listener with `pid:0`, `state.status:"running"`, and an
otherwise valid seccomp FD. FS now accepts that crun handoff as an unknown
exec PID. Its retained FD identity uses the container init PID and start time,
with `(0,0)` as the exec process identity. Recovery validates the init process
and restores the listener without reading `/proc/0`. On kernels without
unused-filter notifications, a duplicate of the init pidfd keeps the unknown
exec listener alive until container exit. A unit test checks that closing this
duplicate does not close the init pidfd, and another checks that an unknown
exec session does not trigger cleanup of all init listeners. The real runtime
exec runs used the temporary listener described below; they verify the wire
messages and runtime execution. The FS handling of `pid:0` is also exercised
by the tracer integration test below.

The earlier temporary listener test was insufficient to prove FS processing.
`TestOCIRuntimeSeccompListenerIntegration` now generates its own OCI bundle and
static `/sleeper` and `/probe` executables. It builds the wrapper, prep and hook
binaries, starts the **actual FS `syscallTracer`** and `ProcessService`, and
serves the FS registration RPCs with a small callback server. The wrapper
prepares the bundle, each unmodified runtime invokes the OCI hook, and FS
records `pre-register → register → mount` before the application runs. The
mount callback returns success without mounting FUSE. The generated bundle
includes an allow rule for FUSE device `c 10:229`, which the original Sysrunc
runtime adds before creating an FS-enabled container. The integration fixture
uses a read-only rootfs; the hook sends `mount` followed by `mount-readonly`
requests in that order. Each runtime sends its
init and exec listener FDs into FS. `/probe` opens a file under the container
rootfs; the test checks that FS received a new seccomp notification during
exec, responded so the program could read the file and print
`fs-tracer-openat-ok`, and released both listener sessions after container
deletion. runc and crun both passed with Go race detection enabled. The test
is gated because it needs privileged OCI runtime execution in a private mount
namespace:

```sh
cd fs
SYSRUNC_OCI_INTEGRATION=1 \
SYSRUNC_OCI_RUNTIMES='/usr/sbin/runc /path/to/crun' \
unshare -m --propagation private go test -race -v ./seccomp \
  -run TestOCIRuntimeSeccompListenerIntegration -count=1
```

This test covers the wrapper, hook, registration RPC, seccomp handoff, and
notification path with a minimal container-state substitute. It does not run
the full Sysrunc FS daemon or
exercise its FUSE mounts. The host kernel lists FUSE, but opening a temporary
`10:229` FUSE device node is denied even with escalated execution; `/dev/fuse`
is absent here. The temporary device node was removed after the probe.

For this lifecycle test, a temporary fake FS gRPC server recorded the three
requests and returned success without attaching FUSE mounts. A temporary
listener answered every notification with `CONTINUE`. This proves that the
same OCI spec adapter and hook can drive two unmodified runtimes through the
container startup and FD handoff path. It does **not** prove virtual proc/sys
content, FS mount behavior, or seccomp emulation. The test sockets under
`/run/sysrunc` were removed after the runs. One earlier test outside a private
mount namespace left a tmpfs covering the host's `/sys/fs/cgroup`; that
test-created mount was unmounted, and `cgroup2fs` was confirmed restored before
the isolated wrapper test.

The first full-spec run used a listener that only held the FD. runc's later
`openat` blocked and the run failed when the listener closed. Replacing it with
the `CONTINUE` responder allowed the application to start. A real FS listener
must be active before the application is allowed to proceed.

FS now starts a pidfd watcher after registration and for each restored live
container. When init exits, FS unregisters the container, releases its worker
and proc snapshots, and saves the recovery checkpoint without relying on a
private runc delete callback. Explicit unregistration wakes and stops the
watcher. The state store rejects a stale watcher if an ID has been reused and
keeps the init pidfd and netns identity available when FUSE teardown fails so
the watcher can retry. Unit tests use real pidfds for automatic cleanup,
explicit cleanup, retry, checkpoint retry, and reused IDs; the FS module's
full test suite and targeted race tests pass. This lifecycle path has not yet
been exercised against a full FUSE daemon in this environment.

## Work remaining for the final goal

1. Configure containerd/CRI to call `sysrunc-oci-runtime` as the runtime
   binary, and set `SYSRUNC_OCI_RUNTIME` for each handler. The launcher is
   tested as a binary but is not yet wired into the production installer.
2. Test against the real Sysrunc FS daemon with `/dev/fuse` available. This
   workspace has no usable `/dev/fuse`, so the callback server did not perform
   mounts. Verify the FUSE device, read-only mount phase, virtual proc/sys
   values, and intercepted mount, sysinfo and read paths.
3. Move the other pre-runtime spec changes out of `runc/`: nested system
   capability/AppArmor/proc rules, remaining device and cgroup settings,
   sysctl handoff, and rootfs/PVC preparation. The FUSE device allowance and
   read-only FS mount request are now in the adapter. FS can perform
   operations after namespace creation, but these spec fields must be ready
   before the runtime consumes `config.json`.
4. Validate exec against the full FS daemon, including the crun `pid:0`
   listener, after `/dev/fuse` is available. The actual FS tracer now passes
   with both tested unmodified runtimes, but the test uses a minimal state
   substitute because FUSE is unavailable. OCI lifecycle hooks do not cover
   every exec process.
5. Verify FS pidfd lifetime cleanup during real FUSE mounts and daemon
   recovery, and replace the runtime-specific creation-time callback with
   runtime-independent state or task events. Preserve the current FS recovery
   identity checks.

The prototype validates the cross-runtime **integration seam**. It is not yet
a replacement for the current Sysrunc runtime in Kubernetes.
