# Oowy systemd images on the default runc handler

Accept `registry.cdn.w7.cc/oowy/systemd:ubuntu-22.04` and `registry.cdn.w7.cc/oowy/systemd:rockylinux-10` separately on the **outer host cluster**. The goal is for Pods without `runtimeClassName` to run through the default CRI handler, the Sysrunc OCI adapter, and an unchanged upstream runc. Test each image twice: with `hostUsers` omitted, then with `hostUsers: false`. These four results are separate; an earlier Ready state or a pass under `runtimeClassName: sysrunc` does not satisfy this check.

## Prepare the node and disposable Pods

On 218, use the host cluster kubeconfig and `server1`. Record the kubeconfig context, node, adapter binary hash, selected upstream runc path/hash, and loaded containerd configuration. The opt-in Helm value is `ociAdapter.defaultRuncSystemd: true`; configure `ociAdapter.upstreamRuntimePath` to the existing K3s runc. In the loaded `/var/lib/rancher/k3s/agent/etc/containerd/config.toml`, `runc.options.BinaryName` must point to `/usr/bin/sysrunc-oci-runtime`. The adjacent `/usr/bin/sysrunc-oci-runtime.runtime` file must contain the absolute upstream runc path. Keep the original business Deployments and PVCs untouched.

Create four named disposable Pods, one per matrix row. Each uses `restartPolicy: Always`, `nodeName: server1`, a single `systemd` container, `imagePullPolicy: IfNotPresent`, and `command: ["/sbin/init"]`. Do **not** set `runtimeClassName` or an FS/rootfs annotation. Set `hostUsers` exactly as shown:

For a fresh Ubuntu 22.04 rootfs, the image can lack SSH host keys. Direct
`/sbin/init` then leaves `ssh.service` failed with `sshd: no hostkeys
available`, so `is-system-running` is `degraded` even when the OCI adapter
and systemd targets work. Record that direct-init result, then test a fresh
named Pod with `command: ["/bin/sh", "-ec", "ssh-keygen -A; exec /sbin/init"]`
under the same runtime and `hostUsers` mode. Require
`is-system-running=running`, zero failed units, and active `ssh.service` in
this initialized Pod. Do not attribute missing image host keys to a runtime
failure.

| Pod suffix | Image | `hostUsers` |
| --- | --- | --- |
| `ubuntu-no-userns` | `registry.cdn.w7.cc/oowy/systemd:ubuntu-22.04` | omit field |
| `rockylinux-no-userns` | `registry.cdn.w7.cc/oowy/systemd:rockylinux-10` | omit field |
| `ubuntu-userns` | `registry.cdn.w7.cc/oowy/systemd:ubuntu-22.04` | `false` |
| `rockylinux-userns` | `registry.cdn.w7.cc/oowy/systemd:rockylinux-10` | `false` |

For example, the Ubuntu omitted-field Pod is:

```yaml
apiVersion: v1
kind: Pod
metadata:
  name: oowy-ubuntu-default-runc-no-userns-218
  namespace: default
spec:
  nodeName: server1
  restartPolicy: Always
  enableServiceLinks: false
  containers:
    - name: systemd
      image: registry.cdn.w7.cc/oowy/systemd:ubuntu-22.04
      imagePullPolicy: IfNotPresent
      command: ["/sbin/init"]
```

Change the name and image for Rocky Linux. Add `hostUsers: false` under `spec` for the other two Pods. Keep these names distinct from business resources.

After the four baseline Pods pass, also check the entrypoint used by the Oowy business Deployments: replace `command: ["/sbin/init"]` in one disposable Pod per image with the Deployment's `/bin/sh`, `-ec`, cloud-init setup script ending in `exec /sbin/init`. Use `hostUsers: false`, omit `runtimeClassName`, and apply the same systemd and CRI assertions below. This catches a failure in command recognition that a direct `/sbin/init` probe would miss. Do not change the business Deployments for this check.

```yaml
command:
  - /bin/sh
  - -ec
  - |-
    config_file=/etc/cloud/cloud.cfg.d/99-zpk.cfg
    if [ -n "${CLOUD_INIT_CONFIG:-}" ]; then
      mkdir -p /etc/cloud/cloud.cfg.d
      printf 's\n' "$CLOUD_INIT_CONFIG" > "$config_file"
    else
      rm -f "$config_file"
    fi
    exec /sbin/init
```

## Check each result

Wait for Ready, then check the live container. Run these commands for **each** Pod:

```sh
kubectl -n default get pod "$POD" -o jsonpath='{.metadata.uid}{" "}{.spec.runtimeClassName}{" "}{.spec.hostUsers}{" "}{.status.containerStatuses[0].restartCount}{" "}{.status.containerStatuses[0].state.running.startedAt}{"\n"}'
kubectl -n default exec "$POD" -- sh -ec '
  test "$(ps -p 1 -o comm=)" = systemd
  test "$(stat -fc %T /sys/fs/cgroup)" = cgroup2fs
  test -w /sys/fs/cgroup/init.scope/cgroup.procs
  test "$(systemctl is-active basic.target)" = active
  test "$(systemctl is-active multi-user.target)" = active
  cat /proc/self/uid_map
'
```

For the omitted-field Pods, `/proc/self/uid_map` should show the host mapping `0 0 4294967295`. For `hostUsers: false`, require a nonidentity mapping. Check `kubectl describe pod` and container logs when an assertion fails. Check the Pod's Kubernetes UID against the current CRI sandbox UID using node `crictl pods --name "$POD" -o json`; require `runtimeHandler: ""` for that sandbox. A blank `runtimeClassName` alone is insufficient evidence. Verify the loaded `runc.options.BinaryName` and `.runtime` file again after Pod creation.

For an existing Pod that predates a handler configuration change, inspect its sandbox with `crictl inspectp SANDBOX_ID`: require `info.runtimeOptions.binary_name` to name the OCI adapter and `info.snapshotter` to match the intended test path. Containerd retains those options from sandbox creation. A currently loaded default handler does not retroactively change an older Pod's runtime or snapshotter; recreate only a named disposable Pod when checking the new configuration.

Record the restart count and `startedAt`, wait at least 30 seconds, and repeat Ready, restart count, `startedAt`, PID 1, cgroup, and systemd target checks. Count a Pod as passed only if it remains Ready, the start time and restart count are unchanged, and all assertions still pass. A Pod that briefly becomes Ready before systemd fails is a failure. Report the four rows individually, including any Pending, StartError, or image pull failure and its events. These Pods do not request a rootfs layer, so they do not establish rootfs persistence or FS mount behavior.

## CPU and memory view for the two images

When resource virtualization is in scope, run a separate FS-enabled Pod for
each image and requested outer runtime. Give each Pod an explicit CPU and
memory limit, such as `2` CPUs and `3Gi`, and record its current CRI handler,
Pod UID, `sysruncfs` mounts, and the installed FS binary hash. Keep a matching
unlimited Pod as a comparison. Check that `/proc/cpuinfo` processor entries,
`/proc/stat` per-CPU rows, `/sys/devices/system/cpu/online`, and
`/proc/meminfo` `MemTotal` agree with the effective cgroup `cpu.max` and
`memory.max`. For an unlimited Pod, compare against the node capacity instead
of expecting the limited Pod's values.

Exercise live accounting: run a short, bounded CPU load and compare the
increase in `cpu.stat usage_usec` with the increase in `/proc/stat` busy
ticks; allocate and remove a temporary memory file and compare
`memory.current` with `/proc/meminfo` `MemFree`. Check `btime` against
`/proc/uptime`, and check that `procs_running` rises during the CPU load and
returns afterward. Remove the test load and file. Recheck the same files
after an FS service restart only when that restart is already authorized and
controlled for the shared node.

Report `/proc/stat` `processes`, `nproc`, and `/proc/self/status`
`Cpus_allowed_list` separately. `processes` is cumulative forks, so a
current-task count is not a valid substitute. `nproc` and
`Cpus_allowed_list` reflect scheduler affinity; a CPU time quota does not
restrict affinity by itself. Do not claim that every CPU or process view is
virtualized merely because `/proc/cpuinfo` and `/proc/meminfo` match limits.

## FS and rootfs follow-up for annotated business Pods

Before adding rootfs or a PVC, use a disposable nginx Pod with `sysrunc.io/fs: "true"` and `sysrunc.io/seccomp-profile: "true"`, no RuntimeClass, and `hostUsers` omitted. This isolates the TAPD seccompProfile webhook path from the rootfs sidecar and user namespace. Require the API server's server-side dry run to inject container `Localhost/sysrunc-fs.json`; an existing Pod `RuntimeDefault` seccomp profile must be rejected as a conflict. In the live Pod require an empty current CRI `runtimeHandler`, the adapter `binary_name`, `Seccomp: 2`, a real `sysruncfs` mount, a readable virtual sysctl, working HTTP, and stable Ready after 30 seconds. Check the host's generated `/var/lib/kubelet/seccomp/sysrunc-fs.json` for the fixed `/run/sysrunc/sysfs-seccomp.sock` listener and all seven notify syscalls. The same checks with `hostUsers: false` cover the user namespace case. Remove the disposable Pod when complete; it needs no PVC.

When validating the Rocky Linux template's `sysrunc.io/fs` and `sysrunc.io/rootfs-rw-layer`, enable `ociAdapter.defaultRuncRootfs: true` together with `ociAdapter.defaultRuncSystemd`, `snapshotter.enabled`, and `admission.enabled`. This routes newly created default-handler Pods through the Sysrunc snapshotter, so test this opt-in separately from the systemd baseline and monitor other new default Pods. Add a dedicated test PVC and use the same annotations with `sysrunc.io/seccomp-profile: "true"`. With the `local-path` StorageClass's `WaitForFirstConsumer` binding, select `server1` using `nodeSelector: {kubernetes.io/hostname: server1}`; a fixed `nodeName` bypasses scheduling and can leave the PVC Pending. Keep the PVC during Pod recreation.

Use a separate PVC and rootfs path for each image. For example, create `oowy-ubuntu-rootfs-218` and `oowy-rockylinux-rootfs-218` as `ReadWriteOnce` `local-path` claims, then apply this Pod template once per image. For Ubuntu use `IMAGE_NAME=ubuntu` and `IMAGE_TAG=ubuntu-22.04`; for Rocky Linux use `IMAGE_NAME=rockylinux` and `IMAGE_TAG=rockylinux-10`. Set `PVC_NAME` to that image's claim. The `rootfs-rw-layer` value is a JSON array encoded as a YAML string; its `volumeName` must match the Pod volume.

```yaml
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: PVC_NAME
  namespace: default
spec:
  accessModes: [ReadWriteOnce]
  storageClassName: local-path
  resources:
    requests:
      storage: 1Gi
```

```yaml
apiVersion: v1
kind: Pod
metadata:
  name: oowy-IMAGE_NAME-rootfs-default-runc-218
  namespace: default
  annotations:
    sysrunc.io/fs: "true"
    sysrunc.io/seccomp-profile: "true"
    sysrunc.io/rootfs-rw-layer: '[{"name":"systemd","volumeName":"system-rootfs","path":"system-rootfs/oowy-IMAGE_NAME-default-runc-218/system","persistentSpecialMounts":true}]'
spec:
  nodeSelector:
    kubernetes.io/hostname: server1
  restartPolicy: Always
  hostUsers: false
  volumes:
    - name: system-rootfs
      persistentVolumeClaim:
        claimName: PVC_NAME
  containers:
    - name: systemd
      image: registry.cdn.w7.cc/oowy/systemd:IMAGE_TAG
      imagePullPolicy: IfNotPresent
      command: ["/sbin/init"]
```

For Ubuntu, replace the direct init command with the cloud-init shell command above. If checking the exact Deployment environment, also set its `IMAGE_VERSION` and `PVC_NAME` environment variables (`22.04` for Ubuntu, `10` for Rocky Linux). For Rocky Linux, run the direct init template first and then repeat with its Deployment's cloud-init shell command. Keep the app container name equal to the `name` in the rootfs annotation. Do not copy Deployment metadata such as UID, resourceVersion, or status into a test Pod.

The original Ubuntu template uses `sysbox/rootfs-rw-layer`. Change that annotation key to `sysrunc.io/rootfs-rw-layer` when migrating the template to default runc. On 218, Sysbox's existing webhook rejects the old annotation when `runtimeClassName` is omitted; a server-side dry run confirmed this. Keep the original business Deployment unchanged while testing the migrated template in a disposable Pod.

Require the admission webhook to inject `sysrunc-rootfs` and `securityContext.seccompProfile: {type: Localhost, localhostProfile: sysrunc-fs.json}` into the app container while leaving `runtimeClassName` unset. Confirm the loaded default `runc` handler forwards `sysrunc.io/rootfs-rw-layer`, `sysrunc.io/rootfs-specialmounts`, `sysrunc.io/fs`, and `sysrunc.io/ticker` through `pod_annotations`. Verify the current CRI sandbox's empty `runtimeHandler`, a real `sysruncfs` mount in the app, seccomp mode 2, a virtual `/proc` or `/proc/sys` read, and the systemd checks above. Write a unique marker under `/root`, delete and recreate only the named test Pod with the same PVC, and require the marker in the new Pod UID. An initial `sysrunc sidecar oci spec unavailable` error is acceptable only if the app retries and the Pod reaches Ready. A Pod stuck in `StartError` fails.

On admission builds that put `sysrunc-rootfs` first, also check `.spec.containers` order, events for the new Pod UID, and initial app restart count. The sidecar should be created before the app so a first-start spec error is a regression to investigate, even if the app later recovers.
Rootfs annotation entries must name regular app containers. An init container starts before this regular sidecar and is not a valid rootfs target; `sysrunc-rootfs` is a reserved name and must be rejected as an entry target rather than replaced silently.

For each recreated Pod, record its old and new Kubernetes UIDs and verify that they differ. Check `grep '^Seccomp:' /proc/self/status`, `grep 'sysruncfs' /proc/self/mountinfo`, and a read of `/proc/sys/kernel/hostname` inside the app. Check the marker after recreation before writing anything else to `/root`. Require stable Ready, PID 1 systemd, cgroup2, active `basic.target` and `multi-user.target`, the expected user namespace mapping, and an empty CRI sandbox handler again after recreation. Record all retries and their events; repeated `openat2: resource temporarily unavailable` errors are a reliability finding even when a later retry succeeds.

Also create an unannotated default-handler Pod after enabling the snapshotter. Its projected ServiceAccount volume should be readable through `/var/run/secrets/kubernetes.io/serviceaccount` before systemd or another init remounts `/run`. On the common image layout where `/var/run` is a link to `/run`, the OCI prep may set the mount destination to `/run/secrets/kubernetes.io/serviceaccount`; check the live mount and original path together. The two Oowy systemd images remount `/run` during startup, which hides this volume in both older and newer test Pods. Do not use token visibility after systemd starts as their pass criterion. If runc reports `securejoin.OpenInRoot ... openat2 ... resource temporarily unavailable`, record the image's `/var/run` link and the OCI mount destination; this failure was reproduced when resolving that link on a FUSE rootfs.

## 218 source-build result, 2026-12-11

## Deployment system disk acceptance

When checking the controller path, create one named, one-replica test
Deployment per image. Put `sysrunc.io/rootfs-disk-size: 1Gi`,
`sysrunc.io/rootfs-disk-storage: local-path`, and a unique
`sysrunc.io/rootfs-disk-volume` claim name on each Deployment's top-level
annotations. Put `sysrunc.io/fs: "true"` and
`sysrunc.io/seccomp-profile: "true"` on each Pod template. Use
`hostUsers: false`, `nodeSelector` for `server1`, and the matching Oowy
image and cloud-init shell entrypoint above. Leave `runtimeClassName`
absent. A server-side dry run must keep it absent, generate a rootfs entry
for the app, and create no PVC. The live Deployment should create and bind
only its named PVC; the Pod webhook should inject a first-position
`sysrunc-rootfs` sidecar and the app's localhost seccomp profile. Require
`kubectl.kubernetes.io/default-container` to name the app, and verify
`kubectl exec` without `-c` enters that app. The pause sidecar has no shell.

For each image, require 2/2 Ready with zero app restarts, PID 1 systemd,
writable cgroup2, active `basic.target` and `multi-user.target`,
`Seccomp: 2`, a real `sysruncfs` mount, and a nonidentity UID map. Match
the current Pod UID to its CRI sandbox and require an empty
`runtimeHandler`, `binary_name=/usr/bin/sysrunc-oci-runtime`, and the
Sysrunc snapshotter. Write a unique `/root` marker, observe stable Ready
and unchanged start time for at least 30 seconds, then delete only the
named test Pod. Require the Deployment's new Pod UID, the retained marker,
and all runtime and workload checks again. Keep the two dedicated PVCs
for review.

When Docker is requested inside these rootfs-backed systemd Pods, install
the daemon inside each dedicated test workload and use its own data root.
Require `docker.service` active, a local `dockerd` PID, both client and
server versions, and a successful child `docker run`. Docker 29's default
overlayfs image store can start its daemon but fail the child mount on the
outer FUSE rootfs; test `vfs` with an independent data root and report that
configuration explicitly. A local imported shell image can distinguish
nested runtime failure from registry access failure. If bridge/iptables are
disabled for the test, use `--network none` and report networking as untested.
When networking is requested, enable Docker's default bridge while retaining
the independent `vfs` data root and legacy image store. Validate the daemon
configuration before restarting it. In each of the four image/`hostUsers`
combinations, require a child container with a default route through
`docker0`, a successful DNS lookup through the cluster DNS, and an external
TCP connection that receives an HTTP status line. For example, run a locally
imported BusyBox image with `busybox ip route` and `busybox nslookup
example.com`, then use a local Bash image with `/dev/tcp/archive.ubuntu.com/80`
to send a minimal HTTP request. Record the actual status code; a 403 or 404
still proves the request reached an HTTP server, but does not prove the URL's
content was retrievable. Check the same destination from the outer Pod if a
child probe fails. Test registry pulls separately from child networking, and
recheck Docker service state and Pod readiness/restarts afterward.

For the 218 Oowy Docker acceptance, also pull
`ccr.ccs.tencentyun.com/afan-public/nginx:latest` from **each workload's own
Docker daemon**. Record the registry digest, then start a named child on the
default bridge with `-p 18080:80`. Require `docker ps` to show it running and
publishing `18080->80/tcp`, and require `curl` to return HTTP 200 from the
child's port 80. Where the outer image has `curl`, request the child bridge IP
on port 80 directly and the outer Pod's `127.0.0.1:18080`; otherwise use a
temporary Kubernetes port-forward to the outer Pod's port 18080 and local
`curl`. State which path was used. Repeat for both images with `hostUsers`
omitted and `false`, then check 2/2 Ready and unchanged restart counts. Stop
temporary port-forwards after the check.

When comparing Docker child OCI runtimes, register an alternate runtime in
the **test workload's** `/etc/docker/daemon.json`, validate the config, then
restart only that workload's Docker service. Run the same CCR Nginx image with
`docker run --runtime crun` under a distinct name and published port. Check
`docker inspect` for `HostConfig.Runtime=crun`, record the crun binary path,
version, and hash, and repeat both direct child-port and published-port
`curl` checks. A Docker child using crun does not prove the outer Kubernetes
Pod used crun; that requires a separate CRI handler and current sandbox
identity check. Record older-runtime compatibility failures separately from
network or Sysrunc FS failures.

Repeat the complete Deployment and rootfs path with `hostUsers` omitted for
both images, using two **new** Deployment names and PVCs. Do not reuse a
claim already mounted by a `hostUsers: false` Deployment. Require the
server-side dry run and live Pods to keep both `hostUsers` and
`runtimeClassName` absent. Repeat the CRI, seccomp, FUSE, systemd, CPU,
UID-map, marker, Pod-recreation, and stability checks; require the identity
UID map `0 0 4294967295`. Keep the four Deployment modes and their PVCs
separate in the acceptance report.

Measure CPU over a timed interval for both images, including after Pod
recreation. Record the change in the app cgroup's `cpu.stat usage_usec`
and in PID 1's `/proc/1/stat` CPU ticks over at least 20 seconds. On Ubuntu,
also record `systemd-resolved` CPU ticks; on Rocky Linux record the busiest
systemd service process. A Ready Pod can still be consuming one full core.
If CPU approaches one core, inspect the process's epoll FD registrations,
the referenced FUSE files, and `/proc/PID/mountinfo` from that process's
mount namespace. An `epoll_wait -> fuse_file_poll` hotspot together with a
disconnected `/proc/sys/kernel/hostname` is the 218 regression seen in TAPD
story `1162789787001016458`. Verify the dedicated Pod's FUSE paths remain
readable after any FS daemon restart. Do not restart the node's shared FS
daemon solely for this check while business Pods depend on it; use an
isolated real-FUSE abort test for the poll behavior, and report the live
daemon-restart check as not run until a controlled rollout.

On 218, both Deployment paths passed with locally imported admission image
`docker.io/library/sysrunc-runtime-agnostic:it-218-20261214g`:

| Image | First Pod UID | Recreated Pod UID | Retained marker |
| --- | --- | --- | --- |
| Ubuntu 22.04 | `2493a2e0-9d37-428c-87d7-07ed030e51da` | `8ca1303d-2ce1-42a1-8485-51f596153947` | `ubuntu-deployment-1214-218` |
| Rocky Linux 10 | `54af27cd-ff5e-4005-9e11-9d5edfd7f082` | `74eb4593-9cc3-44de-baf6-6be47800d701` | `rocky-deployment-1214-218` |

This checks a locally imported image on one host node. The source image
and detailed evidence are in `RUNTIME_AGNOSTIC_VALIDATION.md`.

## 218 source-build result, 2026-12-11

On host node `server1`, all four baseline Pods passed the checks above and remained Ready with zero restarts and unchanged `startedAt` beyond 30 seconds:

| Image | `hostUsers` omitted | `hostUsers: false` |
| --- | --- | --- |
| Ubuntu 22.04 | pass, UID `5cffae1a-b3ec-4f7f-94ca-6adf2395c087` | pass, UID `841dc2e6-c73d-48d4-8b0c-122c4d598c5a` |
| Rocky Linux 10 | pass, UID `19588b4f-579a-4851-a87d-878bd5348931` | pass, UID `ed058b7b-a204-4e9c-b4cb-bc1dec001681` |

The two additional Pods using the business cloud-init shell command and `hostUsers: false` also passed after more than 30 seconds, with UIDs `52052ba9-3b9a-41d9-868b-180e47fa6631` (Ubuntu) and `00fabbcd-ad71-4e91-aad6-7637effdceb8` (Rocky Linux). All six observed CRI sandboxes reported an empty `runtimeHandler`. The loaded default runc `BinaryName` was `/usr/bin/sysrunc-oci-runtime`; its `.runtime` file selected K3s's existing `/var/lib/rancher/k3s/data/18fd43a317b2366d41914bc17e9effe1cf7af9d12a97fcf5ec8909cb9cc4fdeb/bin/runc` (SHA-256 `d8f59265a83f7c411df82d81e2d073568d6c50c0478a12af9038d3e759b723e3`). The adapter SHA-256 was `c3ea0783035a5e649c901e1ff9f80266ae3e997c50900db837730da5a822338b`. This is an installed source build check, not a published chart or image release check. The two business-command test Pods were removed after acceptance; the four baseline Pods remain for inspection.

### FS, seccomp, and PVC rootfs extension on 218

The default `runc` handler was additionally configured to forward the four Sysrunc annotations and use `snapshotter = "sysrunc"`; the admission service was run from a locally compiled test binary with both default-runc switches enabled. A disposable nginx Pod without a RuntimeClass and with `sysrunc.io/fs: "true"` plus `sysrunc.io/seccomp-profile: "true"` passed: the webhook injected `Localhost/sysrunc-fs.json`, the current CRI sandbox reported an empty handler, and the container showed `Seccomp: 2`, real `fuse sysruncfs`, readable virtual `/proc/sys/kernel/hostname`, and working local HTTP.

Both Oowy images then passed a dedicated PVC rootfs test with `hostUsers: false`, no RuntimeClass, `sysrunc.io/fs`, the localhost seccomp profile, and `sysrunc.io/rootfs-rw-layer`. Rocky Linux used `/sbin/init`; Ubuntu used the cloud-init shell entrypoint above. For each, the webhook injected `sysrunc-rootfs`, PID 1 was systemd, cgroup2 and both systemd targets worked, `Seccomp: 2` and `fuse sysruncfs` were present, and the CRI sandbox handler was empty. A marker written to `/root` survived recreation with the same PVC and a new Pod UID:

| Image | First Pod UID | Recreated Pod UID | Retained marker |
| --- | --- | --- | --- |
| Rocky Linux 10 | `95b08bdd-6997-4b01-b8dc-ef64158e4d9f` | `86b38dcb-9ecd-4b08-b9ea-46d9d5640943` | `rootfs-default-runc-218-1211` |
| Ubuntu 22.04 | `02c63394-2bb2-48d3-a3f3-73225032b29f` | `53ca12ec-0552-4b69-bdf0-b905b25f40ad` | `ubuntu-rootfs-default-runc-218-1211` |

The first app start in each Pod reported `sysrunc sidecar oci spec unavailable`; the app retried and the Pods became 2/2 Ready. One Rocky Linux attempt also hit `openat2: resource temporarily unavailable` under node load before retrying successfully. Keep the PVCs and judge the current Ready state and marker, not the earlier error alone. This extension is still a source-build, single-node check; it has not validated a published installer image or a wider host rollout.

## 218 locally imported installer image, 2026-12-14

The current working tree was built into `docker.io/library/sysrunc-runtime-agnostic:it-218-20261214` (image ID `sha256:2d0eb8df8b0c8f0dd1768d91a76d06a78a7dda703f504826d56149002f901a59`) and imported into 218 containerd. The installer DaemonSet and admission Deployment used this image for the check. It was **not pushed or published**. The installer completed, `server1` was Ready with `sysrunc-runtime=running`, and the installed adapter, prep, and admission binaries matched the image. The selected upstream was the existing K3s runc, SHA-256 `d8f59265a83f7c411df82d81e2d073568d6c50c0478a12af9038d3e759b723e3`.

The two dedicated Pods were recreated with their original PVCs. Both had no `runtimeClassName`, `hostUsers: false`, an injected `Localhost/sysrunc-fs.json` profile and `sysrunc-rootfs` sidecar, and current CRI sandboxes with an empty `runtimeHandler`, `binary_name=/usr/bin/sysrunc-oci-runtime`, and `snapshotter=sysrunc`. Both recovered from one initial sidecar-spec start error and reached 2/2 Ready. A later check found stable app start times and restart counts; PID 1 systemd, cgroup2, active `basic.target` and `multi-user.target`, `Seccomp: 2`, a real `sysruncfs` mount, and nonidentity UID maps passed again.

| Image | Recreated Pod UID | `/root/sysrunc-varrun-marker` retained |
| --- | --- | --- |
| Ubuntu 22.04 | `7a02e64c-f0d6-47a3-937a-df46a0764af0` | `varrun-ubuntu-218-1211` |
| Rocky Linux 10 | `18dcf449-9195-4240-87d0-8a21ca1b69e8` | `varrun-rocky-218-1211` |

An unannotated nginx Pod, UID `88e9bfd4-5957-41b0-9e8f-23c03f5a2c8f`, also used the empty handler and the adapter with the Sysrunc snapshotter. It remained Ready with zero restarts, served HTTP, and read its ServiceAccount namespace through `/var/run/secrets/kubernetes.io/serviceaccount`. The four earlier direct-init baseline Pods remain Running for both images and both `hostUsers` settings; their present restart counts include a node restart and are not the zero-restart acceptance sample recorded above. The two original Oowy business Deployments also returned to Ready, but their existing annotations and RuntimeClasses differ from this disposable default-runc test.

Four **fresh** direct-init Pods were then created under the locally imported image setup, so this baseline does not depend on the older sandboxes. Each new sandbox had an empty `runtimeHandler`, `binary_name=/usr/bin/sysrunc-oci-runtime`, and `snapshotter=sysrunc`. PID 1, writable cgroup2, and both systemd targets passed immediately and again after more than 30 seconds. All four remained Ready with zero restarts and unchanged `startedAt` (`2026-12-14T02:55:19Z`):

| Image | `hostUsers` | Pod UID | UID map |
| --- | --- | --- | --- |
| Ubuntu 22.04 | omitted | `191573a6-f050-4c53-9a4f-4f21a2191f70` | `0 0 4294967295` |
| Rocky Linux 10 | omitted | `efe91fbb-0e8f-42de-87c2-3d8f11c1d580` | `0 0 4294967295` |
| Ubuntu 22.04 | `false` | `bdb8d10b-96f6-4bc5-8c05-8d7ae149599a` | `0 1165623296 65536` |
| Rocky Linux 10 | `false` | `37bba50a-7a25-43cb-9f1d-8bd1ede1cab4` | `0 2128084992 65536` |

The loaded host `runc` handler selected the adapter and forwarded the four Sysrunc Pod annotations. The adapter file selected the existing K3s runc; installed adapter and prep hashes were `c3ea0783035a5e649c901e1ff9f80266ae3e997c50900db837730da5a822338b` and `080ce6291491f568e51e88289a174282f0b9fcfa30de27ec43086e239b5155bc`. The fresh Pods have no PVC and can be removed after recording their evidence.

The TAPD webhook path was additionally checked on 218 without a user namespace or rootfs annotation. A server-side dry run injected container `Localhost/sysrunc-fs.json` while leaving both `runtimeClassName` and `hostUsers` unset; a separate dry run with Pod `RuntimeDefault` seccomp was denied with a profile conflict. The host-generated JSON had listener `/run/sysrunc/sysfs-seccomp.sock` and notify rules for `mount`, `umount2`, `sysinfo`, `openat`, `openat2`, `statx`, and `getdents64`. Live nginx Pod `sysrunc-seccomp-no-userns-218`, UID `c461bbba-90f3-4e33-be9e-93be54057a77`, used an empty sandbox handler, `binary_name=/usr/bin/sysrunc-oci-runtime`, and `snapshotter=sysrunc`. It showed `Seccomp: 2`, real `sysruncfs`, an identity UID map, a readable virtual hostname, and working HTTP. After more than 30 seconds it remained Ready with zero restarts and unchanged `startedAt` (`2026-12-14T03:11:15Z`).

Rocky Linux's dedicated rootfs Pod was then rebuilt with its Deployment's `/bin/sh -ec` cloud-init command, using the same PVC and marker. Its UID changed from `18dcf449-9195-4240-87d0-8a21ca1b69e8` to `5570b387-339a-4c0c-a844-29f57b3829fb`. The new Pod had `hostUsers: false`, no RuntimeClass, the injected localhost seccomp profile and rootfs sidecar, and an empty sandbox handler with the adapter and Sysrunc snapshotter. Its first app start reported `sysrunc sidecar oci spec unavailable`, then retried and reached 2/2 Ready. More than 30 seconds later, its app restart count remained 1 and `startedAt` remained `2026-12-14T02:59:33Z`; PID 1 systemd, cgroup2, both targets, `Seccomp: 2`, `sysruncfs`, nonidentity UID mapping, and the retained `varrun-rocky-218-1211` marker passed. The dedicated Pod and PVC remain for inspection.

### Sidecar-first admission recheck on 218

Admission was rolled to locally imported image `docker.io/library/sysrunc-runtime-agnostic:it-218-20261214c` (image ID `sha256:8408d293d436dd5298819bea9c520b68661d63d6f16b6830ab129db4bcc84866`; admission binary SHA-256 `8ec3ac1b81b7484197ebe52777c0833381cd08a5f1301a8db37b8fcf0c347384`). The host installer and runtime binaries were not changed. API server dry run returned container order `sysrunc-rootfs,oowy-rockylinux`.

Both dedicated Pods were recreated once with the same PVCs. Their new specs put `sysrunc-rootfs` before the app. Both reached 2/2 Ready on the first app start with zero restarts, and events for their **new UIDs** had no `sysrunc sidecar oci spec unavailable` error. More than 30 seconds later their app start times and zero restart counts were unchanged. Both retained their `/root/sysrunc-varrun-marker`, had systemd PID 1, writable cgroup2, active `basic.target` and `multi-user.target`, `Seccomp: 2`, `sysruncfs`, and readable virtual hostname. Current CRI sandboxes reported empty `runtimeHandler`, `binary_name=/usr/bin/sysrunc-oci-runtime`, and `snapshotter=sysrunc`.

| Image | Previous Pod UID | New Pod UID | App `startedAt` |
| --- | --- | --- | --- |
| Ubuntu 22.04 | `7a02e64c-f0d6-47a3-937a-df46a0764af0` | `6a15372d-3cca-4446-a9b8-3fafc5a2129b` | `2026-12-14T03:23:38Z` |
| Rocky Linux 10 | `5570b387-339a-4c0c-a844-29f57b3829fb` | `bbbc44af-cd33-49d7-a47c-9d02b9b903bc` | `2026-12-14T03:22:25Z` |

This is a one-node, two-Pod first-start check of the locally imported admission image; repeat it during a published rollout before claiming broader reliability.

The sidecar-first change exposed a validation edge: a rootfs entry named `sysrunc-rootfs` could previously pass entry validation and then be replaced by the canonical pause sidecar. Admission now rejects that reserved target. The updated local image `docker.io/library/sysrunc-runtime-agnostic:it-218-20261214d` (image ID `sha256:06f202f801325db86e8538eda5430d9b49155c0fd04123e065d7b98b845455f8`) ran on 218 with admission binary SHA-256 `55f3e03044ab5229f258e7813735beec36dab13f683cdece2e2654544c9a8ed0`. API server dry run denied the reserved target with `container name sysrunc-rootfs is reserved for the rootfs sidecar`, while a normal rootfs request still returned `sysrunc-rootfs,oowy-rockylinux`. An init-container target is rejected by the regular-container lookup and is covered by a unit test. This image was imported locally, not published.

Keep the two test PVCs. The temporary installer DaemonSet image change used `kubectl patch`; the later admission Deployment image change used `kubectl set image`. Helm release values still name the prior image and may overwrite this test setup on a later Helm upgrade. This result covers locally imported images on one outer host node, not a published release or a multi-node rollout.

## `/proc` CPU and memory acceptance

For each Oowy image, create a named FS-enabled Pod with a known CPU and memory
limit before judging virtualization. On 218, the disposable probes use
`hostUsers: false`, `sysrunc.io/fs: "true"`,
`sysrunc.io/seccomp-profile: "true"`, and limits of 2 CPUs and 3 GiB. Check
the default runc handler and, when crun is in scope, `sysrunc-crun` separately.
Require a `sysruncfs` mount for `/proc/cpuinfo`, `/proc/meminfo`, and
`/proc/stat`; two `processor` entries; two numbered `cpu` rows;
`MemTotal: 3145728 kB`; `cpu.max=200000 100000`; and
`memory.max=3221225472`. Keep the Pod UID, container start time, and restart
count with the result. `getconf _NPROCESSORS_ONLN` and `free -m` are useful
cross-checks. `nproc` may report the host affinity set (72 on 218), because
CPU quota does not itself narrow `sched_getaffinity`; report this separately
from the virtual `/proc` result.

When FS recovery is in scope, also re-read those files in pre-existing Pods
after a graceful `sysrunc-fs` restart without recreating the Pods. Include a
systemd service process with its own mount namespace, such as
`systemd-resolved`: its `/proc` and `/sys` parents may be shared and contain
nested FUSE mounts. Require readable files in both the app namespace and
service namespace, unchanged Pod UID and app start time, and no continuing
`FUSE recovery incomplete` errors. Keep business Deployments untouched.
