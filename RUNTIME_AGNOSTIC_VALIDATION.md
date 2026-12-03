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

## Work remaining for the final goal

1. Configure containerd/CRI to call `sysrunc-oci-runtime` as the runtime
   binary, and set `SYSRUNC_OCI_RUNTIME` for each handler. The launcher is
   tested as a binary but is not yet wired into the production installer.
2. Test against the real Sysrunc FS daemon with `/dev/fuse` available. This
   workspace has no `/dev/fuse`, so the fake server did not perform mounts.
   Verify virtual proc/sys values and intercepted mount, sysinfo and read paths.
3. Move the other pre-runtime spec changes out of `runc/`: nested system
   capability/AppArmor/proc rules, devices, cgroup settings, sysctl handoff,
   readonly rootfs handling, and rootfs/PVC preparation. FS can perform
   operations after namespace creation, but these spec fields must be ready
   before the runtime consumes `config.json`.
4. Validate `exec` separately. OCI lifecycle hooks do not cover every exec
   process. Check whether each target runtime sends an exec process's seccomp
   listener FD through the standard listener interface.
5. Replace the runtime-specific unregister and creation-time callbacks with
   shim task events or PID/cgroup lifetime tracking. Preserve the current FS
   recovery identity checks.

The prototype validates the cross-runtime **integration seam**. It is not yet
a replacement for the current Sysrunc runtime in Kubernetes.
