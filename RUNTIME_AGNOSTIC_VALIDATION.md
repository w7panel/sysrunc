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
3. Recheck the opt-in wrapper on the host with crun and investigate the
   systemd FD store barrier delays under heavy Pod recreation. The isolated
   containerd/CRI handler and real FUSE pass with both runtimes; the dedicated
   218 CKM L1 and outer host Kubernetes cases with upstream runc passed.
4. Foreground `--no-subreaper` currently returns a clear error for FS
   containers. Exercise interactive console input and terminal resizing.
5. Recheck full daemon recovery and pidfd cleanup during real FUSE workloads.
6. Validate the opt-in `sysrunc.io/seccomp-profile` webhook path on other
   Kubernetes nodes and runtimes. The dedicated 218 CKM L1 runc case passed
   below. This profile uses an allow default and replaces runtime default
   seccomp restrictions.

The experiment proves that the common OCI adapter can register and mount
Sysrunc FS with two upstream runtimes. It is not yet a production replacement
for the current runtime integration.

## 218 dedicated CKM: seccompProfile integration (2026-12-11)

Source commit `65a1ab9` was built locally as
`docker.io/library/sysrunc-seccomp:it-218-65a1ab9` (image ID
`sha256:dbccdc1984cb1467eca550d19e878ce4388d613c138b3c285aaddf5b628e9fe2`)
and imported into the dedicated CKM's inner containerd. This was not a
published image. The host cluster context was `default` at
`https://218.23.2.48:6443`. The dedicated outer Server Pod was
`k3k-console-164315/k3k-ckm-sysrunc-fresh-1125-server-7b6d8cdf4f-pjlgs`,
UID `71ed8a66-f391-459c-9fab-4b1c8b527e91`, with
`runtimeClassName: sysrunc` and `hostUsers: false`. The inner Helm release
was `default/w7panel-sysrunc` revision 83, with installer and admission on
`ghcr.io/w7panel/sysrunc:v0.1.12` before the test. The outer Helm release
was not changed. Existing test PVCs were retained.

The inner installer was temporarily switched to the local image with
`SYSRUNC_OCI_UPSTREAM_RUNTIME=/bin/runc`; admission used the same local
image. The loaded `sysrunc` CRI handler selected
`.../releases/d60eca700a9da1ada7610911df4d86dd160a8202a2806b5367069ec3fd2dd6e9/bin/generic/sysrunc-oci-runtime`,
whose adjacent `.runtime` file contained `/bin/runc`. The upstream K3s
`/bin/runc` was version 1.4.2, SHA256
`a31400938497ed9697be9fec1323acdac4f5fc5340d98ee893fc99c27148c0e3`.
FS generated `/var/lib/kubelet/seccomp/sysrunc-fs.json` with listener path
`/run/sysrunc/sysfs-seccomp.sock` and notify rules for `mount`, `umount2`,
`sysinfo`, `openat`, `openat2`, `statx`, and `getdents64`. The FS state check
`sysrunc-oci-prep --check-fs` passed.

Disposable inner Pod `default/sysrunc-seccomp-218-1211` had both
`sysrunc.io/fs: "true"` and `sysrunc.io/seccomp-profile: "true"`,
`runtimeClassName: sysrunc`, and `restartPolicy: Always`. Admission set its
application container `securityContext.seccompProfile` to
`Localhost/sysrunc-fs.json`; the Pod UID was
`b1cdab6d-e5c6-4b6a-ac99-dc3b62a476e9`. It became Ready with zero
restarts. Its CRI sandbox `46964093bb40e98a04fe4f482ca21d64d5cfa2c947f1744da388c6f9ad309777`
reported `runtimeHandler: sysrunc`. Inside the container, `/proc/self/status`
reported `Seccomp: 2`, `/proc/self/mountinfo` listed `fuse sysruncfs` mounts,
virtual `/proc/cpuinfo`, `/proc/meminfo`, and `/proc/sys/kernel/hostname` were
readable, and local nginx HTTP returned 200. FS logged `getdents64 fast path
served /proc/sys/kernel through seccomp notify` after the container listed
that virtual directory. The new Pod had no PVC and was deleted after testing.

The installer switch restarted inner K3s and briefly interrupted the outer
Server Pod's readiness. The installer logged one snapshotter exit while
restarting; the snapshotter process and socket recovered. Restoring the
original installer triggered another inner K3s restart and existing inner
Pods restarted. The outer Server Pod returned to 2/2 Ready and the existing
Running test Pods returned to Ready. In the existing `sysrunc-l2-rootfs-1125`
Pod, `/root` remained writable and the PVC-backed markers
`rootfs-1125-persist` and `ckm-218-pod-recreate-20261201-unique-6f8c` were
still readable. The original installer and admission
images and bundled `sysrunc` handler path were restored after the test. The
outer Helm release and all existing PVCs remained intact.

## 218 outer node: seccompProfile integration (2026-12-11)

**Fail.** The same locally built image was imported into the outer
`server1` containerd and temporarily used by the host installer and
admission. The host Helm release was `default/w7panel-sysrunc` revision 35,
originally `ghcr.io/w7panel/sysrunc:v0.1.12`. The installer selected the
unchanged K3s runc 1.4.2 at
`/var/lib/rancher/k3s/data/18fd43a317b2366d41914bc17e9effe1cf7af9d12a97fcf5ec8909cb9cc4fdeb/bin/runc`,
SHA256 `d8f59265a83f7c411df82d81e2d073568d6c50c0478a12af9038d3e759b723e3`.
After the host K3s restart, its loaded `sysrunc` handler had
`BinaryName = "/usr/bin/sysrunc-oci-runtime"`; that wrapper had SHA256
`9283adb8f9041df3eeb82e1f962a067bdcbb9ade0ef3878bf3fd46345556738c`
and its adjacent `.runtime` selected the above runc. Host FS generated
`/var/lib/kubelet/seccomp/sysrunc-fs.json` with the expected listener path
and seven notify syscalls.

New outer Pod `default/sysrunc-seccomp-l0-218-1211`, UID
`5f50220e-aea8-48d1-8d1f-6946db368bf4`, used `runtimeClassName:
sysrunc`, `hostUsers: false`, and both FS and seccomp annotations. Admission
injected container level `Localhost/sysrunc-fs.json`. It never became Ready:
the kubelet event was `FailedCreatePodSandBox`, ending with `OCI runtime
create failed: /usr/bin/sysrunc-oci-runtime did not terminate successfully:
exit status 1`. Other newly recreated outer `sysrunc` Pods hit the same
sandbox error. The available kubelet error does not contain the wrapper's
stderr, so the exact internal failure remains undetermined. The host FS
journal also reported `Remove retained seccomp listener: systemd fd store
barrier timed out` while old containers were being removed; its relationship
to the sandbox failure is unproven.

The host installer restarts K3s and deletes existing outer `sysrunc` Pods
during an upgrade, including the dedicated CKM Server Pod. The failed test
Pod was deleted, then installer and admission were returned to
`ghcr.io/w7panel/sysrunc:v0.1.12`, with loaded `BinaryName` restored to
`/usr/bin/sysrunc` and its original SHA256
`81144b253d4958ba483d0b6f42a548c56b503f3b5e6c34e3b020c849779f26`.
The temporary `.runtime` selection and kubelet seccomp profile were removed.
The outer node returned to Ready. The replacement dedicated CKM Server Pod,
`k3k-ckm-sysrunc-fresh-1125-server-7b6d8cdf4f-7bscv`, UID
`e726cfba-7473-47ec-90cc-13c880ea96b9`, became 2/2 Ready; its current
CRI sandbox reported `runtimeHandler: sysrunc`. Its inner Running test Pods
recovered, and the existing rootfs PVC still contained both historical
markers with `/root` writable. Four standalone outer FS/systemd fixture Pods
deleted by the installer were recreated from their checked-in fixture YAMLs
using their existing PVCs, and all became Ready. The paired `/dev/fuse`
checker passed for both `hostUsers: false` and unset modes, with one device
mount and one FUSE `/proc/cpuinfo` mount each. No PVC was deleted.

### Outer host retest with the OCI adapter

The later local image `docker.io/library/sysrunc-seccomp:it-218-host-timeout`
(image ID `sha256:5c4d66a90055f36184a359837a7ba4aa4d99df60fda1363342ffc854009b383c`)
was imported into the outer `server1` containerd, not published. It includes
the nested runtime fixes and a 30-second timeout for systemd FD store calls
and barriers. The installer initially failed when `sysrunc-fs` startup exceeded
its former 5-second D-Bus timeout. A manual `sysrunc-fs` restart restored the
service, and the installer later completed with the new image, logging
`Sysrunc update completed`; the node returned to `sysrunc-runtime=running`.
The installed `sysrunc-fs`, hook, and prep SHA256 hashes matched the local
build: `ed3ac935c3521377ae3c9fd90f5d2e4bd9ca27ddef72801a12ebed76dd2c48d6`,
`9444c0fde8d8cfd6a2faa0690a1f21eee376f5ebe88692c9783225d61e4b9563`,
and `24004ead51bb1ea0eed9facbed57d30cc49c9e19bc08c38fca5dda20bed72daa`.
The loaded `sysrunc` handler selected `/usr/bin/sysrunc-oci-runtime`, whose
`.runtime` file selected the unchanged K3s runc above. The generated kubelet
seccomp profile had listener path `/run/sysrunc/sysfs-seccomp.sock`.

Fresh outer Pod `default/sysrunc-seccomp-l0-host-timeout-218`, UID
`7579751b-ae7d-46b9-819b-206c299450da`, used `runtimeClassName: sysrunc`,
`hostUsers: false`, and both FS and seccomp annotations. Admission injected
`Localhost/sysrunc-fs.json`. Its CRI sandbox
`8bff0dd45fd3c283c4871fa19b2cb99391e0bb1df2fd5a9e711a442b42bac353`
reported `runtimeHandler: sysrunc`. The Pod reached Ready with zero restarts.
Two successive exec checks found `Seccomp: 2`, real `fuse sysruncfs` mounts,
readable virtual `/proc/cpuinfo` and `/proc/sys/kernel/cap_last_cap`, an
independent `/dev/fuse` mount, and working local nginx HTTP. The paired
`check-fuse-device.sh` fixture passed for both `hostUsers: false` and unset,
with exactly one independent `/dev/fuse` and one FUSE `/proc/cpuinfo` mount
per Pod. Initial fixture starts hit `openat2: resource temporarily unavailable`
under host load, then retried and became Ready.

During concurrent Pod recreation, the host FS still logged a 30-second
`systemd fd store barrier timed out` for another container. This is an
unresolved load-sensitive reliability issue; the successful new Pod and
paired FUSE fixtures do not establish that every concurrent start succeeds.

After the host upgrade, the dedicated CKM Server Pod was replaced by
`k3k-ckm-sysrunc-fresh-1125-server-7b6d8cdf4f-m67k8`, UID
`a0cad1ad-070c-4e26-9d52-34c9021e607b`. It reached 2/2 Ready with
`hostUsers: false`, and its outer CRI sandbox reported `runtimeHandler:
sysrunc`. Its inner installer and admission were Ready. The inner
`sysrunc-seccomp-inner-final-1211` Pod was Ready; its sandbox reported
`runtimeHandler: sysrunc`, both loaded `runc` and `sysrunc` handlers used the
OCI adapter with unchanged `/bin/runc`, and an exec found `Seccomp: 2`, a
real `sysruncfs` mount, readable virtual sysctl, and working HTTP. The
existing `sysrunc-l2-rootfs-1125` Pod returned to 2/2 Ready, `/root` remained
writable, both PVC markers (`rootfs-1125-persist` and
`ckm-218-pod-recreate-20261201-unique-6f8c`) were readable, and HTTP
returned 200. The inner workload used the previous local
`it-218-nested-sysfs` build; the host timeout-only rebuild was installed on
the outer node. No PVC was deleted.

### Host FD store confirmation retest (2026-12-11)

A later local host image, `docker.io/library/sysrunc-seccomp:it-218-fdstore-query`
(`sha256:5bc56b5fe694cde2c8998c17d04ea2353390be4356f11e888a6a7b75ac220ef2`),
replaced the systemd FD store barrier with a D-Bus query that verifies the
specific retained descriptor before allowing container startup. It was imported
into the outer node's containerd and installed by the host DaemonSet; it was
not published. The installed `/usr/bin/sysrunc-fs` SHA256 was
`a994ee2165b0fed7c36d505182549fc45533f4c12b848ac5bcc835b230e960fc`,
matching the local build. The installer logged `Sysrunc update completed` and
the node returned to `sysrunc-runtime=running`. The loaded handler used
`/usr/bin/sysrunc-oci-runtime`, and its `.runtime` selected unchanged K3s runc
SHA256 `d8f59265a83f7c411df82d81e2d073568d6c50c0478a12af9038d3e759b723e3`.

Fresh outer Pod `default/sysrunc-seccomp-l0-fdstore-218`, UID
`515a3de2-c4d9-4d31-a0f1-bc1a5519ec38`, was Ready with zero restarts.
Admission injected `Localhost/sysrunc-fs.json`; its matching CRI sandbox
`66a48d1da11ef4b93c050751aa1096cf55e3314c143e1697190bf7b92a6c9248`
reported `runtimeHandler: sysrunc`. Inside the container, `Seccomp: 2`, real
`fuse sysruncfs`, virtual `/proc/sys/kernel/cap_last_cap`, an independent
`/dev/fuse` mount, and nginx HTTP 200 all passed. The paired FUSE fixture
passed in both `hostUsers:false` and unset modes, with exactly one independent
`/dev/fuse` and one FUSE `/proc/cpuinfo` mount each.

The installer recreated the dedicated CKM Server as
`k3k-ckm-sysrunc-fresh-1125-server-7b6d8cdf4f-67ct6`, UID
`06ea597f-3b19-4084-8776-d78fd145e7a0`. It reached 2/2 Ready with
`hostUsers:false`, and its matching outer CRI sandbox reported `sysrunc`.
The inner `sysrunc-seccomp-inner-final-1211` Pod was Ready; its current CRI
sandbox reported `sysrunc`, and the container showed `Seccomp: 2`, real
`sysruncfs`, virtual sysctl, and HTTP 200. The rootfs Pod was 2/2 Ready,
`/root` was writable, both historical PVC marker contents remained readable,
and HTTP returned 200. No PVC was deleted.

The host FS nevertheless logged one `Remove retained seccomp listener:
systemd fd store did not confirm ...: context deadline exceeded` during the
concurrent cleanup of older containers. This cleanup query blocked on systemd
D-Bus despite successful new Pod startup. A follow-up local image,
`it-218-fdstore-cleanup`, sends `FDSTOREREMOVE` without synchronously querying
systemd; added descriptors still require positive D-Bus confirmation. The
follow-up build passed `go test ./seccomp ./cmd/sysrunc-fs -count=1` and
`go test -race ./seccomp -count=1`. Its live host retest is recorded below.

The `it-218-fdstore-cleanup` image ID was
`sha256:78179014e6563855dcdd48377220bebe549e218443bd3bf498e365580f2da513`.
The second host installer completed and restored the node's `running` label;
its installed FS SHA256 `b065a7729e4c0df2ab4c98de3963142424ea46fbc4b8767950c30d6a6647b8e9`
matched the local build. Fresh outer Pod `sysrunc-seccomp-l0-cleanup-218`, UID
`2a0ed618-4c98-420c-b459-fca23a38e7aa`, was Ready with zero restarts and
injected `Localhost/sysrunc-fs.json`. Its current sandbox
`df7adc261cca5e5631f62946274e1b45317b9b6d5e0398eeef023a413e2126d2`
used `sysrunc`; `Seccomp: 2`, FUSE, `/dev/fuse`, virtual sysctl, and HTTP 200
passed. However, host FS logged `Cannot retain seccomp listener ...: systemd
fd store did not confirm ...: context deadline exceeded` for another
concurrently created container. The second image therefore did not close the
busy-host registration failure.

The next candidate, `it-218-fdstore-retry`, keeps the descriptor identity
check but allows up to 90 seconds of D-Bus retries. It also avoids holding
the FD store map mutex while awaiting systemd, so one slow registration does
not serialize all other registrations. Unit and race tests passed. Its live
host result follows.

The `it-218-fdstore-retry` image ID was
`sha256:53c2eaeebb3b062331c9d18d4d708448fba52e25cd80098dcdfc56d99b399dc0`.
The third host installer logged `Sysrunc update completed`, the node returned
to `sysrunc-runtime=running`, and installed `/usr/bin/sysrunc-fs` SHA256
`aceed8c8f12f2c1ae086ff087f490a276c3f834b588b279ebae09714713c2450`
matched the local build. The image was imported into outer containerd and
used by the installer and admission, not published.

Fresh outer Pod `sysrunc-seccomp-l0-retry-218`, UID
`7d23f62b-e3a7-4962-ad9b-1a077c1506b5`, became Ready. Its first container
start hit a host systemd cgroup scope timeout and retried once; this happened
before seccomp listener registration. The running container then passed
`Seccomp: 2`, real `sysruncfs`, independent `/dev/fuse`, virtual
`/proc/sys/kernel/cap_last_cap`, and HTTP 200. A second fresh outer Pod,
`sysrunc-seccomp-l0-retry-stable-218`, UID
`794bb35e-8276-494b-980f-756be502c4e9`, reached Ready with zero restarts.
Admission injected `Localhost/sysrunc-fs.json`, its current CRI sandbox
`faa68607e553deddc67072be9e95f9abc4f13c764e61672613981e0e5dd15f27`
used `sysrunc`, and the same seccomp, FUSE, device, sysctl, and HTTP probes
passed. The paired FUSE fixture passed for both `hostUsers:false` and unset
modes, each with exactly one `/dev/fuse` and one FUSE `/proc/cpuinfo` mount.
No FD store or retained listener error appeared in the host FS journal from
the third service start at 07:42 UTC through the final checks around 07:52 UTC.

The third installer recreated dedicated CKM Server Pod
`k3k-ckm-sysrunc-fresh-1125-server-7b6d8cdf4f-xsk28`, UID
`8fd5497e-07bb-478a-8706-1fc1b83110f9`. It reached 2/2 Ready with
`hostUsers:false`; its matching outer CRI sandbox used `sysrunc`. The inner
seccomp Pod's current sandbox also used `sysrunc`; its container passed
`Seccomp: 2`, real FUSE, virtual sysctl, and HTTP 200. The inner rootfs Pod
was 2/2 Ready, `/root` remained writable, both historical PVC markers were
readable, and HTTP returned 200. No PVC was deleted.

### Same build in the dedicated CKM inner K3s (2026-12-11)

The final `it-218-fdstore-retry` image was also imported into the dedicated
CKM's inner containerd, then selected by its installer DaemonSet and admission
Deployment. The inner installer replaced the release with
`4aeb403f6e60672bdb03a48c1c0f79589fbb9dabcc2f857139d533e326675412`.
Its running `sysrunc-fs` binary had SHA256
`aceed8c8f12f2c1ae086ff087f490a276c3f834b588b279ebae09714713c2450`,
matching the outer host and local build. The loaded inner `sysrunc` handler
points to that release's OCI adapter, whose `.runtime` file selects the
unchanged `/bin/runc` 1.4.2 (SHA256
`a31400938497ed9697be9fec1323acdac4f5fc5340d98ee893fc99c27148c0e3`).

The inner installer initially logged `Sysrunc daemon exited` during K3s and
FS replacement; the CKM Server's `k3s-server` container restarted. The
current Server Pod returned to 2/2 Ready, the installer was 2/2 Running, and
the new FS process, state socket, seccomp listener socket, and snapshotter
socket were present. Its FS log contained no error entries after recovery.
The inner `sysrunc-seccomp-inner-final-1211` Pod returned to 1/1 Ready with
current sandbox attempt 6 using `runtimeHandler: sysrunc`; an exec showed
`Seccomp: 2`, real `sysruncfs`, virtual sysctl, and HTTP 200. The existing
`sysrunc-l2-rootfs-1125` Pod was 2/2 Ready, `/root` remained writable, both
historical PVC markers remained readable, and HTTP returned 200. No PVC was
deleted. Admission tests (`go test ./... -count=1` in `admission/`) and FS
profile and OCI tests (`go test ./cmd/sysrunc-fs ./oci -count=1` in `fs/`)
passed.
