# Systemd and Docker workloads

Apply these checks on the requested L0 or L1 target. Run systemd and Docker separately when only one is requested; if Docker runs as a service under systemd in one container, record both sets of assertions. Choose an image known to contain the requested binaries. Do not treat the presence of the `docker` CLI as a running daemon.

## Systemd

The older skill includes an [outer-cluster Ubuntu fixture](../../sysrunc-in-sysrunc-test/fixtures/systemd-ubuntu-26.yaml) and [checker](../../sysrunc-in-sysrunc-test/scripts/check-systemd.sh). It creates a sibling Pod, so it is an auxiliary comparison rather than L0 CKM proof. The fixture uses `registry.cdn.w7.cc/oowy/systemd:ubuntu-26.04`, `runtimeClassName: sysrunc`, `hostUsers:false`, Sysrunc FS, and a dedicated rootfs PVC. Its bootstrap generates SSH host keys, masks `netplan-configure.service` because Pod networking comes from CNI, then execs `/sbin/init`. The OCI adapter must supply `ReadKMsg=no` when it shims `/dev/kmsg` to `/dev/null` and remove `CAP_SYS_RAWIO` in a user namespace so systemd skips debugfs, tracefs, and configfs mounts. Adapt namespace, image, storage class, and rootfs path to the target rather than reusing an occupied PVC. For L1, omit the fixture's `hostUsers:false`: the inner application does not need a second user namespace, and it can prevent creation of a fresh network namespace. Run equivalent assertions through the inner Kubernetes API. To test systemd in the L0 CKM itself, use an explicitly prepared CKM Server image that runs systemd and verify the named CKM Pod UID and CRI sandbox.

Require Pod Ready, PID 1 `systemd`, `systemctl is-system-running=running`, zero failed units, active journald and SSH, cgroup2 at `/sys/fs/cgroup`, writable delegated `init.scope/cgroup.procs`, and active `basic.target` and `multi-user.target`. Record the app container restart count and `startedAt`; require them to remain unchanged over a stability window. If a rootfs layer is requested, write a marker in the dedicated PVC backed path, recreate the named Pod with the same PVC, and verify the marker from the new Pod UID.

## Docker inside a Sysrunc workload

Use a disposable system container with its **own** `dockerd` and writable data root. For L0 CKM proof, the daemon must run inside the named CKM Server Pod; a sibling Pod is only a comparison. For L1, do not copy the outer CKM's `hostUsers:false` into the inner Docker Pod. Do not mount the L0/L1 host `/var/run/docker.sock`: that would test the host daemon instead. Confirm the daemon process belongs to the workload, `docker version` returns both client and server, and `docker info` reports the expected root directory and storage driver. If using systemd, also confirm `docker.service` is active; otherwise start `dockerd` by the workload's intended process manager.

Run a known local or pullable image with `docker run --rm` and verify its output and exit status. Exercise a second container with a bind or named volume only when storage is in scope. For persistence, write a unique marker under the workload's Docker data volume, recreate the outer Pod with the same PVC, and confirm the daemon and marker survive; use a new Pod UID as evidence. Report image pull failure separately from nested runtime failure.

From a shell **inside the workload**, a minimal check is:

```sh
pidof dockerd
docker version --format '{{.Server.Version}}'
docker info --format '{{.DockerRootDir}} {{.Driver}}'
docker image inspect "$DOCKER_TEST_IMAGE"
docker run --rm "$DOCKER_TEST_IMAGE" sh -ec 'printf "nested-docker-ok\n"'
```

Use a staged image with `/bin/sh` for this example. `docker image inspect` distinguishes a missing image from a daemon or child-runtime failure. Capture the daemon log and the `docker run` exit code when it fails.

If FS is enabled, require a real `sysruncfs` mount and a successful virtual file read inside the **outer** workload before testing Docker's child container. A successful child `docker run` does not by itself prove FS registration, seccomp notification, or persistent rootfs behavior.

For Docker inside a CKM system container, also inspect the running child:
require a procfs mount at `/proc`, readable `/proc/cpuinfo`, and the expected
`sysruncfs` submounts in `/proc/self/mountinfo`. Record `/proc` ownership;
an inherited user namespace can display `65534:65534` when the optional
post-mount chown is denied, so judge the actual proc reads and child workload
behavior. Compare a `hostUsers:false` default-runc Pod before treating that
owner as a Sysrunc regression. If child runc reports
`error mounting "proc" ... operation not permitted`, inspect the inner FS
seccomp mount result before attributing the failure to Docker networking or
image pull.
