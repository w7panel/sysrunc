# Systemd and Docker workloads

Apply these checks on the requested L0 or L1 target. Run systemd and Docker separately when only one is requested; if Docker runs as a service under systemd in one container, record both sets of assertions. Choose an image known to contain the requested binaries. Do not treat the presence of the `docker` CLI as a running daemon.

## Systemd

This skill includes an [outer-cluster Ubuntu fixture](../fixtures/systemd-ubuntu-26.yaml) and [checker](../scripts/check-systemd.sh). It creates a sibling Pod, so it is an auxiliary comparison rather than L0 CKM proof. The fixture uses `registry.cdn.w7.cc/oowy/systemd:ubuntu-26.04`, `runtimeClassName: sysrunc`, `hostUsers:false`, Sysrunc FS, and a dedicated rootfs PVC. Its bootstrap generates SSH host keys, masks `netplan-configure.service` because Pod networking comes from CNI, then execs `/sbin/init`. The OCI adapter must supply `ReadKMsg=no` when it shims `/dev/kmsg` to `/dev/null` and remove `CAP_SYS_RAWIO` in a user namespace so systemd skips debugfs, tracefs, and configfs mounts. Adapt namespace, image, storage class, and rootfs path to the target rather than reusing an occupied PVC. For L1, omit the fixture's `hostUsers:false`: the inner application does not need a second user namespace, and it can prevent creation of a fresh network namespace. Run equivalent assertions through the inner Kubernetes API. To test systemd in the L0 CKM itself, use an explicitly prepared CKM Server image that runs systemd and verify the named CKM Pod UID and CRI sandbox.

Require Pod Ready, PID 1 `systemd`, `systemctl is-system-running=running`, zero failed units, active journald and SSH, cgroup2 at `/sys/fs/cgroup`, writable delegated `init.scope/cgroup.procs`, and active `basic.target` and `multi-user.target`. Record the app container restart count and `startedAt`; require them to remain unchanged over a stability window. If a rootfs layer is requested, write a marker in the dedicated PVC backed path, recreate the named Pod with the same PVC, and verify the marker from the new Pod UID.

For host `hostUsers:false` interactive access, run `kubectl exec -it` into
each requested image and runtime combination. Send a command through the
session, require `test -t 0` and `test -t 1` to pass inside the container,
and read `stty size`. Check that the Pod remains Ready with the same UID and
restart count afterward. A noninteractive `kubectl exec -- command` does not
cover the TTY input path. For a live kubectl resize event, run
`python3 skills/sysrunc-runtime-validation/scripts/check-tty-resize.py
--kubeconfig "$L0_KUBECONFIG" --pod POD --container CONTAINER` on one
`hostUsers:false` Pod per requested runtime. The script requires the same
session to report `24 80` before the client resize and `40 100` afterward.
Recheck Pod readiness and restart count after it exits.

When checking the reported 100% systemd CPU symptom after an FS service
restart, sample PID 1 and `systemd-resolved` CPU ticks over at least 10
seconds, together with the app cgroup's `cpu.stat usage_usec`. Keep the Pod
UID and process PID in the result. An old open descriptor can remain attached
to the disconnected FUSE connection even after the file path recovers;
`systemd-resolved` can then spin on epoll while PID 1 is idle. Wait for the
FS recovery scan to finish, then re-read the virtual file in the same Pod.
For a named disposable test Pod, restart only `systemd-resolved` if its old
process remains busy, and repeat the CPU sample without recreating the Pod.
Leave business workloads untouched; report any remaining busy process as an
open rollout issue. Do not infer that a Ready Pod or a recovered path proves
already-open descriptors are healthy.

For the 218 host CPU check, enter the host through the offline-agent Pod
and sample process CPU ticks from procfs over at least 10 seconds. Report
host PID 1 separately from container PID 1. For fuse-overlayfs, aggregate
only live processes, then map each busy process's rootfs task ID from its
command line to the current containerd task and Kubernetes container ID
before attributing its CPU to a workload. A process count alone does not
establish an orphan or a Sysrunc CPU regression. If the busy process belongs
to PostgreSQL, record its identity and leave that workload out of the
requested first-pass investigation.

## Docker inside a Sysrunc workload

Use a disposable system container with its **own** `dockerd` and writable data root. For L0 CKM proof, the daemon must run inside the named CKM Server Pod; a sibling Pod is only a comparison. For L1, do not copy the outer CKM's `hostUsers:false` into the inner Docker Pod. Do not mount the L0/L1 host `/var/run/docker.sock`: that would test the host daemon instead. Confirm the daemon process belongs to the workload, `docker version` returns both client and server, and `docker info` reports the expected root directory and storage driver. If using systemd, also confirm `docker.service` is active; otherwise start `dockerd` by the workload's intended process manager.

Run a known local or pullable image with `docker run --rm` and verify its output and exit status. Exercise a second container with a bind or named volume only when storage is in scope. For persistence, write a unique marker under the workload's Docker data volume, recreate the outer Pod with the same PVC, and confirm the daemon and marker survive; use a new Pod UID as evidence. Report image pull failure separately from nested runtime failure.

After a Pod recreation, Kubernetes Ready can precede `docker.service` startup.
Check `systemctl is-enabled docker` and `systemctl is-active docker` separately
before testing a pull. If the service is disabled in a dedicated test rootfs,
start it explicitly; enable it only when testing automatic startup across a
second recreation. A child restored from Docker's persistent data root can
be stopped after its outer Pod is replaced: restart the named test child and
wait for its HTTP endpoint before checking the published port.
After an interrupted `kubectl exec` or test shell, inspect `docker ps -a`
inside the named outer Pod for the disposable child. A detached `docker run`
can succeed before the client exits, leaving the child running even when the
test command is aborted. Complete any remaining checks, then remove only the
named test child and confirm its absence.
For a PVC-backed `/var/lib/docker`, also test Pod deletion **while a Docker
child is running**. Before deletion, check the outer container's
`/var/lib/docker` mount propagation and the host's PVC mount tree. After
deletion, require kubelet to unmount the PVC without `Resource busy` or a
manual child-mount cleanup, then recreate the named Pod with the same PVC.
Require a new Pod UID, active Docker service, retained image and marker, and
a working child after an explicit restart. A host-visible overlay mount under
the PVC's `special/var/lib/docker` path is a failed propagation boundary even
if the child serves HTTP before deletion.

From a shell **inside the workload**, a minimal check is:

```sh
pidof dockerd
docker version --format '{{.Server.Version}}'
docker info --format '{{.DockerRootDir}} {{.Driver}}'
docker image inspect "$DOCKER_TEST_IMAGE"
docker run --rm "$DOCKER_TEST_IMAGE" sh -ec 'printf "nested-docker-ok\n"'
```

Use a staged image with `/bin/sh` for this example. `docker image inspect` distinguishes a missing image from a daemon or child-runtime failure. Capture the daemon log and the `docker run` exit code when it fails.
For the CCR nginx child used in the outer crun checks, `getent hosts` and
`curl` are available, but `wget` is not. A `wget: not found` exit 127 is a
test command error, not a network failure. Confirm the available client
inside the child, then run `docker exec <child> curl -fsS --max-time 10 -o
/dev/null -w '%{http_code}' http://example.com/` and require HTTP 200.
Check the outer Pod's published localhost port separately.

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
