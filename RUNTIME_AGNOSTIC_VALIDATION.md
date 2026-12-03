# Unmodified OCI runtime validation

Branch: `experiment/runtime-agnostic-fs`

## Goal

Run Sysrunc FS with an unmodified OCI runtime. Keep runtime-specific work in a
small OCI spec adapter and lifecycle integration, so the same FS daemon can
serve runc, crun, or another compatible runtime.

## Verified in this branch

- FS now accepts the OCI `ContainerProcessState` plus SCM_RIGHTS listener FD
  handoff used by runc's `linux.seccomp.listenerPath`. The existing Sysrunc
  handoff still works. The OCI handoff does not require the custom ACK.
- The protocol tests exercise both formats over a real Unix stream socket.
- No source under `runc/` was changed.
- The installed `/usr/sbin/runc` is Debian runc 1.1.15. This workspace has no
  effective capabilities, including `CAP_SYS_ADMIN` and `CAP_SYS_CHROOT`, so a
  container lifecycle test with that binary cannot run here.

## Remaining work before the runtime can be replaced

1. Add a pre-runtime OCI spec adapter. It must select features from OCI
   annotations, set capabilities, AppArmor, masked and readonly proc paths,
   device cgroup permissions, cgroup and device mounts, and seccomp rules and
   listener path before the runtime reads `config.json`. An asynchronous
   Kubernetes annotation lookup cannot do this reliably after `create` begins.
2. Register each container with FS using an OCI hook or the CRI shim. The
   standard seccomp listener can arrive before a prestart hook runs. FS must
   retain the FD while waiting for registration, with a bounded timeout and
   cleanup on failure. The current receiver only proves the wire protocol;
   with listener retention enabled it still requires prior registration.
3. Move PVC image seeding out of `runc` into snapshotter or an earlier storage
   preparation stage. The writable rootfs layer already belongs to snapshotter.
   FS can keep installing persistent special directory mounts after the rootfs
   exists, provided the hook runs before the container process starts.
4. Verify OCI hook timing with each runtime. In particular, OCI sysctl writes,
   proc masks, sysfs mounts in a user namespace, and cgroup delegation can
   fail before a prestart hook. Those need a spec change or earlier setup.
5. Validate `exec` separately. OCI lifecycle hooks are for container creation;
   they do not provide a portable hook for every `exec`. The runtime must send
   each exec process's seccomp listener FD through the OCI listener interface,
   or an integration outside the runtime must supply an equivalent event.
6. Replace runtime-specific unregister and creation-time callbacks with
   PID/cgroup lifetime tracking or shim task events. Keep the FS recovery
   identity checks when doing so.

The current result is **protocol compatibility**, not yet a successful
end-to-end run with an unmodified runtime. The next useful integration target
is one ordinary FS Pod using upstream runc, followed by a rootfs-backed Pod
and an `exec` test. After that, repeat with a second OCI runtime.
