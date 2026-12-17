---
name: sysrunc-runtime-validation
description: Validate Sysrunc FS with an unchanged OCI runtime on the host cluster or inside CKM, including systemd and Docker workloads. Use for runtime selection, installation, Pod behavior, and persistence checks on the runtime-agnostic experiment branch.
---

# Sysrunc runtime validation

Validate the runtime that actually handled a workload, its FS behavior, and the workload's own behavior. Treat **L0/L1** as locations and **systemd/Docker** as workload types: run only the combinations relevant to the request, and report each combination separately. For new nested K3s tests on 218, use the [standalone Deployment with a 20Gi disk-default PVC](fixtures/standalone-k3s-disk-218.yaml) and [standalone acceptance](references/standalone-k3s.md). It runs K3s without a `Ckm` or k3k `Cluster` resource, so a controller cannot add unrelated changes or rotate the test Pod. Historical CKM results in this skill remain evidence for their named CKMs, not for the standalone Deployment.

This skill covers the FS-owned OCI adapter experiment. `charts/sysrunc/values.yaml` selects an absolute upstream binary with `ociAdapter.upstreamRuntimePath`; an empty value selects an upstream runc built with this image (`/usr/bin/sysrunc`) on the host or K3s' `/bin/runc` when nested. The wrapper, preparation tool, and hook live under `fs/cmd/sysrunc-oci-*`. Do not count a RuntimeClass name, a Ready Pod, or an FS socket alone as proof that an unchanged runc or crun was used.

## Choose the target and evidence

For repeated acceptance, use the [scoped acceptance runner](references/runner.md).
Choose `smoke` for an existing workload, `fresh` after a runtime or FS change,
`persistence` for rootfs/PVC or recovery changes, and `full` for the requested
release matrix. Configure explicit disposable Pod names, node-local CRI
commands, expected handler and runtime, and existing PVCs. The runner checks
the current sandbox and, with a node command, installed binary hashes. It also
checks real FS behavior, workload assertions, and stable Pod identity. Its JSON
result is evidence for those checks only. Keep the manual target, Docker
network, recovery, and published artifact checks below when they are relevant.
A 30-second stability window remains required for fresh and persistence
acceptance.

Read [targets and runtime identity](references/targets.md) for L0 or L1 setup, installation, and handler checks. Read [workload checks](references/workloads.md) for systemd or Docker. For an outer Ubuntu 26.04 systemd test with `hostUsers:false`, use this skill's [fixture](fixtures/systemd-ubuntu-26.yaml) and [checker](scripts/check-systemd.sh), with distinct test names and PVCs.
On 218, prefer the standalone K3s Deployment for new L0/L1 diagnostics. Do not create a new `Ckm` CR for Sysrunc acceptance. Preserve its dedicated PVC across Pod recreation and check host mount propagation before and after an inner Pod starts. See [standalone K3s acceptance](references/standalone-k3s.md).

For the Oowy Ubuntu 22.04 and Rocky Linux 10 images on the host cluster's default runc handler, use the [two-image default runc acceptance](references/oowy-default-runc.md). It covers both omitted `hostUsers` and `hostUsers: false` without `runtimeClassName`.
For a fresh, FS-enabled `hostUsers:false` systemd and `/proc` resource check on 218, use the [two-image fixture](fixtures/oowy-proc-systemd-userns-218.yaml) and the CPU and memory assertions in that reference. Use new Pod names for another run; a long-lived probe can retain failed systemd units from its original startup even when later FS reads recover.
When validating an alternate outer OCI handler such as `sysrunc-crun`, repeat
both images and both `hostUsers` modes. Check the current CRI sandbox handler
separately from Docker's child runtime, and run the Docker pull, bridge DNS,
external HTTP, and published port checks in each requested combination.
For a focused crun FS/seccomp test with `hostUsers:false` on 218, use
[this disposable Pod](fixtures/crun-fs-seccomp-userns-218.yaml). Require a
server-side dry run to inject `Localhost/sysrunc-fs.json`, then check the
current sandbox handler, selected crun binary, nonidentity UID map,
`Seccomp: 2`, actual `sysruncfs` mounts, a virtual `/proc/sys` read, HTTP 200,
and an unchanged UID and restart count over 30 seconds. Delete the named Pod
afterward; it has no PVC.
For gVisor acceptance, use a dedicated `runsc` handler and a separate
`sysrunc-runsc` adapter handler. Follow [gVisor checks](references/gvisor.md).
Report direct runsc and FS adapter results separately; require the same
Ubuntu and Rocky workload assertions only where the runsc sandbox starts.

Before changing a cluster, identify the kubeconfig, cluster, namespace, dedicated CKM if L1, workload name, selected upstream runtime, image or binary digest, Chart release/revision, and PVCs. Use named disposable workloads; keep persistent test data available for review. Do not select a business CKM or delete PVCs by discovery. A locally imported image proves a source build, not a published release.

On 218, an installer update that changes the OCI runtime or other host
binaries deletes Pods whose `runtimeClassName` is `sysrunc`; it does not select
default-runc Pods by this rule. An update changing only `sysrunc-fs` preserves
those Pods and recovers their existing FUSE mounts, even when the package
version changes. A version change alone does not require a Pod refresh.
Record the old Pod UID before upgrading. If a named disposable systemd Pod
is deleted, recreate it from its saved manifest with the same PVC and run the
checker on the new UID. Recovery errors for containers stopped by that
deletion must be correlated with the deletion log before classifying them as
failures of still-running workloads. The FS-only upgrade result on 218 is in
`RUNTIME_AGNOSTIC_VALIDATION.md`.
For a same-version systemd unit-only update, verify the installer detects the
changed unit but does not delete `sysrunc` RuntimeClass Pods. A broker-enabled
FS normally has zero listeners in systemd FD Store because the broker holds
them. Before an installer restart, confirm that the FS process points to the
live broker **and that the broker retains seccomp listener descriptors** when
the FS has existing mounts. An active broker unit and socket alone do not
prove it can recover those mounts. Then compare all FS and `sysrunc` Pod UIDs,
readiness, and restart counts before and after. The 218 unit-only check and
the legacy-precheck fix are recorded in `RUNTIME_AGNOSTIC_VALIDATION.md`.
After an installer start, require `sysrunc.service`,
`sysrunc-fd-broker.service`, and `sysrunc-fs.service` to be active, plus
`sysrunc-snapshotter.service` when enabled. The wrapper has a `Wants=`
dependency, so its active state alone does not establish FS startup. Do not
refresh Pods or report a successful installation when a component failed.
For host installs, require the installer Pod's
`/tmp/sysrunc-install-complete` readiness marker and final `Done.` log before
accepting a Helm `--wait` result. Earlier chart revisions could mark the Pod
Ready while the host script was still restarting FS; inspect the actual
DaemonSet probe and all host components on the target node.

## Proof sequence

1. For code changes, run relevant tests in `fs/`. To prove actual FUSE and two unchanged runtimes, use the opt-in `TestOCIRealFuseIntegration` instructions in `RUNTIME_AGNOSTIC_VALIDATION.md`; its isolated containerd CRI case and real `/dev/fuse` are distinct from the mock mount RPC test. Record any skipped prerequisites.
   For isolated recovery on 218, `TestMountRecoveryPrivileged` needs real
   `/dev/fuse`, `fusermount3`, and mounted tracefs. The offline-agent Pod has
   `/dev/fuse` but lacks the latter two in its own mount/root view. Build the
   current `fs/recovery` test binary, copy it to a named host `/tmp` path,
   and run it through that Pod with `nsenter -t 1 -m -p -r`; the test itself
   unshares a child mount namespace. Remove the test binary afterward and
   verify the host FS service and mount count. A pass here proves isolated
   mount recovery, not full daemon restart or live-container pidfd cleanup.
   When changing the bundled runtime or replacing its source with upstream runc,
   start a fresh FS enabled `hostUsers:false` Pod and inspect FS logs for
   `unexpected nsenter preliminary setup byte`. The old fork prefixed PID JSON
   with byte 0; upstream runc v1.3.7 starts with `{`. A successful compile or
   a preexisting Ready Pod does not exercise this protocol boundary.
2. On each requested L0 or L1 target, inspect the installed CRI handler and binary path, the wrapper's selected upstream runtime, installed binary hash, FS daemon, and snapshotter. Confirm the workload's current CRI sandbox uses the expected handler. An installed wrapper does not prove the specific Pod used it.
3. When FS is enabled, check its behavior inside the workload before evaluating systemd or Docker: inspect `/proc/self/mountinfo` for `sysruncfs`, read a virtual file such as `/proc/cpuinfo`, and exercise a relevant seccomp-backed operation. A successful socket connection is only a health signal.
   After an installer upgrade or FS restart, repeat the virtual-file read in Pods that were already running. A Pod can remain Ready while FUSE recovery is still scanning, and a read can temporarily return `Transport endpoint is not connected`. Check the FS recovery journal or counters, then retry the same Pod after the scan; record a persistent failure only if reads still fail after recovery completes. Preserve its UID until that distinction is clear.
   On a node with many restored containers, record the recovery metrics socket's scan candidate count, scan duration, attempts, successes, failures, and old-FD events. Compare the post-scan virtual reads and app start times of the same Pods. An exited target during the scan is a stale process, not a repaired mount; verify the final counters and workload behavior before judging it.
   For a controlled host FS restart, snapshot every FS-annotated Pod's UID,
   Ready state, and restart count before and after. Keep a named, disposable
   `hostUsers:false` FS Pod with no PVC through the restart; require its
   virtual read and app response to recover with the same UID. After deleting
   that Pod, match its app and sandbox IDs to FS unregistration logs and
   inspect the service's FD Store count. If an older systemd Pod is
   `degraded`, compare its failed-unit timestamps with the FS restart time
   before calling it a regression.
   Before an unclean-exit test, inspect the live FS process for
   `SYSRUNC_FD_BROKER_SOCKET`. If it is absent, do not kill the shared FS
   service as a crash probe. For a scoped FD handoff check,
   run the existing `TestSystemdFDStoreRestart` binary in a separate,
   bounded transient systemd unit with `Restart=on-failure`,
   `KillMode=process`, `FileDescriptorStoreMax`, and
   `FileDescriptorStorePreserve=yes`. Require the first process to exit with
   the pending request, the restarted process to pass, and the unit's FD
   Store to end empty. Clean the transient unit and test files. This checks
   listener retention, not a whole FS crash.
   For a complete broker-backed crash check, run the opt-in
   `TestOCIRealFuseBrokerCrash` in **both** private mount and PID namespaces.
   Set `SYSRUNC_OCI_BROKER_CRASH_INTEGRATION=1`,
   `SYSRUNC_OCI_PRIVATE_MOUNT_NS=1`, and an absolute `SYSRUNC_OCI_RUNTIME`.
   On 218, enter the host through the offline-agent Pod, then invoke
   `unshare -m -p -f --mount-proc --propagation private` before the test.
   The test isolates `/run/sysrunc` and `/dev/shm`, starts its own broker and
   FS, and SIGKILLs only that FS. Never run it against the shared host mount
   namespace or kill the installed host FS service for this check. If Go
   dependencies are unavailable inside the private namespace, build the
   seccomp test binary and the four `sysrunc-fs`/`sysrunc-oci-*` tools on a
   matching Linux architecture, compile the static `ociFuseProbe`, copy them
   to a host `/tmp` directory, and set `SYSRUNC_OCI_TEST_BIN_DIR` to it.
   Run once with `/usr/bin/sysrunc` and once with
   `/usr/local/bin/crun-1.30.1`. Require the same OCI PID, a virtual-file
   read after restart, a nonzero recovery success count, and zero failures.
   Remove test binaries and confirm the host FS service and existing Pods
   after both runs. This is isolated source validation, not proof that the
   shared host service is broker-enabled.
   Before enabling broker mode on a host already using systemd FD Store,
   validate the handoff in a transient unit with
   `TestSystemdFDStoreRestart` and `SYSBOX_FDSTORE_BROKER_SOCKET` pointing to
   a separate test broker. Require the pending seccomp request to complete
   and both FD stores to end empty. Repeat with the broker initially absent:
   the unit must retain its systemd listener, then complete after the broker
   starts and the same unit restarts. Also repeat without the broker variable
   to protect the existing systemd-only path.
   A complete first-time Helm installer migration needs a disposable node
   that actually starts with the old systemd FD Store and live FS mounts.
   The host installer DaemonSet uses `hostPID: true` and mounts the node's
   `/` at `/host`; another ordinary Pod on the current 218 node is not an
   isolated host for this test. Do not revert that shared node's live broker
   merely to manufacture the starting state. Use a separate nested node or
   disposable VM, then require the real image entrypoint, pending listener,
   live Pod virtual read, and final broker and systemd FD counts to pass.
   The 2026-12-17 isolated Ubuntu 26.04 VM on 218 passed a first-time local
   image Helm migration with two live listeners and an unchanged FS Pod UID;
   see `RUNTIME_AGNOSTIC_VALIDATION.md`. It did not keep a syscall pending
   during the upgrade or test a published image. For another K3s v1.37 VM,
   use overlayfs instead of `native` for large local images and verify that
   a freshly generated containerd v3 template retains the K3s CNI binary
   and config directories. Check Node Ready after the installer restart.
   To exercise the installer `stop_sysrunc` → unit/binary copy →
   `start_sysrunc` sequence with a real pending listener, use an isolated
   systemd manager that supports `FileDescriptorStorePreserve=yes` (the
   CentOS Stream 9 image's systemd 252 rejects it; Ubuntu 26.04's systemd
   259 works). Keep its mount and cgroup namespaces separate from the host.
   Start the FD Store test in a unit with `KillMode=process`,
   `NotifyAccess=main`, and FD Store preservation; confirm one stored listener
   and no tracee result. Install the broker unit and replacement FS test
   binary through the real installer functions. Require the pending syscall
   to return `424242`, both stores to empty, and all installed units to be
   active. Stub only unrelated sysctl writes and other binary payloads. This
   checks the installer component sequence, not the full Helm entrypoint or
   live Kubernetes FUSE recovery. See the isolated result in
   `RUNTIME_AGNOSTIC_VALIDATION.md`.
   When upgrading an old broker that already owns listeners, the installer
   must stop FS, install the new binary and unit, reload the still-running
   broker to copy every listener into its systemd FD Store, verify the stored
   count, and only then restart the broker. A failed handoff must leave the
   old broker running. Compare the broker's listener count before and after,
   as well as the FS Pod inventory. The 218 local-image Helm revision 66
   exercised this first-time broker handoff with 80 live listeners.
   For an installed-host unclean restart, first verify the broker unit is
   active, its PID and retained-listener count, the FS process environment,
   a fresh dirty checkpoint, and all FS-annotated Pods' UIDs, Ready states,
   and restart counts. Send SIGKILL only to the FS service's main process.
   Require systemd to restart FS while the broker PID and listener count
   remain stable, recovery failures stay zero, and the same Pods regain
   virtual-file reads and app responses with unchanged identities. Repeat
   Pod and service checks after 30 seconds and inspect host mount counts.
   For a broker crash check, require its unit to have
   FileDescriptorStoreMax>0 and FileDescriptorStorePreserve=yes, and require
   NFileDescriptorStore to equal the live broker seccomp-listener FD count.
   Record all FS Pod UIDs, readiness, and restart counts before sending
   SIGKILL only to the broker's main PID. Require a new broker PID,
   automatic restart, the same listener and FD Store counts, zero FS recovery
   failures, virtual reads, seccomp-backed operations, and app responses in
   the original Pods. Repeat the Pod comparison after 30 seconds. Do not
   kill a broker whose FD Store does not hold every live listener. The 218
   broker migration and installed-node crash results, including the final
   local-image Helm revision 68 repeat, are in
   RUNTIME_AGNOSTIC_VALIDATION.md.
   For broker write-lock changes, run the concurrent `list`/`get` unit test
   with the race detector, then verify fresh listener registration and
   unregistration with both default runc and crun, plus an installed-node
   broker restart. The 218 local-image Helm revision 69 results are in that
   validation document.
   For same-name listener replacement, inject a failed new FD Store add in
   an isolated test and require the old broker FD and stored copy to remain
   usable; then retry replacement after the store recovers. On a shared
   host, validate normal registration with fresh runc and crun Pods rather
   than disrupting systemd FD Store. The 218 revision 70 result and its
   simulated-failure boundary are in the validation document.
   To test the uncertain-add rollback against real systemd, run the compiled
   `TestFDBrokerSystemdReplacementRollback` binary in a separate transient
   unit with `Type=notify`, `NotifyAccess=all`,
   `FileDescriptorStoreMax>0`, and `FileDescriptorStorePreserve=yes`.
   Set `SYSRUNC_BROKER_ROLLBACK_TEST_DIR` to a dedicated host temporary
   directory. Require the test to pass, the unit to exit successfully with
   an empty FD Store, and the installed broker listener count and existing
   Pods to remain unchanged. Remove the transient files afterward. The
   218 isolated result is recorded in the validation document.
   For concurrent registration on 218, use named no-PVC Pods with cached
   images, `hostUsers:false`, FS and seccomp annotations, and both default
   runc and `sysrunc-crun` handlers. Server-side dry run must inject
   `Localhost/sysrunc-fs.json`. While creating the Pods together, query the
   broker's Unix `SOCK_SEQPACKET` socket with `{"op":"list"}` and record
   success count, failures, p95, and maximum latency. Require all Pods Ready
   with zero restarts for at least 30 seconds, real FS mounts and HTTP 200,
   and equal broker listener and systemd FD Store counts after transient exec
   listeners drain. Delete only the named test Pods, require counts to return
   to baseline, and compare existing FS Pod UIDs, readiness, and restarts.
   The 218 local-image 12-Pod result is in the validation document.
   The earlier 218 installed-node FS-crash result in
   `RUNTIME_AGNOSTIC_VALIDATION.md` used a directly staged source binary;
   a later local-image Helm upgrade preserved all 35 existing FS Pods and
   passed a fresh crun FS Pod check. That upgrade reused the already-staged
   binary and units, so first-time installer migration and published-image
   behavior still need separate validation.
   On Ubuntu hosts with `needrestart`, an unrelated `apt` transaction can
   automatically restart an old broker without FD Store and lose every
   retained seccomp listener. Before host package operations, verify
   `/etc/needrestart/conf.d/sysrunc-fd-broker.conf` is installed and sets
   `override_rc` for that exact service to `0`. The installer installs this
   guard even when its binaries and units are unchanged. It creates the
   configuration directory if absent, so installing needrestart after
   Sysrunc still loads the guard. A healthy FS mount
   after an accidental broker restart does not prove seccomp listeners survived;
   compare the broker's listener FD count before and after.
   The needrestart batch option skips the override decision and only prints
   candidate services, so its output cannot prove the broker is excluded from
   an automatic restart. Evaluate the installed Perl rule against the exact
   broker service name and an unrelated service. For a full selection and apt
   hook check, use the [disposable Ubuntu 26.04 systemd Pod](fixtures/needrestart-isolated-218.yaml)
   with hostUsers false, SYS_PTRACE, AppArmor Unconfined, and no PVC.
   Install needrestart, copy the
   host override, and start a dummy service named sysrunc-fd-broker.service
   from a copied executable. Unlink and replace that executable while the
   dummy service runs. First list candidates without the override: the
   service must appear under services to restart. Restore the override,
   require it under deferred restarts, then run needrestart in automatic mode
   and a small apt installation with NEEDRESTART_MODE=a. The dummy service
   PID must stay stable. Delete the Pod afterward and verify the real host
   broker PID, listener count, and FS Pod readiness. This tests package
   restart selection, not actual broker FD survival after a process failure.
   If an accidental broker restart has already lost listeners because no
   systemd FD Store held them, an FS restart cannot recreate them for
   existing containers. For disposable 218 test Pods,
   save the original manifests and PVC names, recreate one Pod at a time,
   and require a new UID, Ready state, retained rootfs marker where applicable,
   working virtual files, and new broker listeners. For controller-owned Pods,
   let the controller replace them. Check the full FS-profile Pod inventory
   after the repair; do not restart unrelated workloads by discovery.
4. Run the systemd and/or Docker assertions in the workload reference. For a rootfs layer, verify the persistent marker after recreation with the same PVC and a new Pod UID. A first app `StartError` while its sidecar is starting counts as a pass only if the app retries and the Pod becomes Ready.
5. Record pass, fail, or not run for each requested target and workload. Save exact failure events and daemon logs before changing implementation; fix the cause and rerun the same assertion. State whether the result covers source integration, an installed node, or a published artifact.

For `hostNetwork: true` Pods with FS virtual network sysctls, verify the
write boundary separately. Use a disposable Pod with AppArmor `Unconfined`
when the default profile blocks the write before it reaches FS. Read the
host value through the host network namespace, then write **only that same
value** to a virtual `/proc/sys/net/*` entry. A host-network Pod must get
`Operation not permitted` at open; a disposable Pod with its own network
namespace must be able to write and read back the value. Recheck the host
value afterward. Do not test by raising a live host sysctl. See the 218
hostNetwork write guard section in `RUNTIME_AGNOSTIC_VALIDATION.md`.

For the outer `hostUsers:false` private-network sysctl path on 218, use the
[disposable fixture](fixtures/private-net-userns-sysctl-218.yaml). Verify its
network namespace differs from the host's and `/proc/sys` is `sysruncfs`.
With AppArmor `Unconfined`, read each current value, write only that same value,
then read it back for `net.core.somaxconn`,
`net.ipv4.ip_unprivileged_port_start`, and `net.ipv4.ping_group_range`.
Recheck the host values afterward and require the Pod UID, Ready state,
start time, and restart count to remain stable for 30 seconds. A default
AppArmor profile can reject the open before FS handles it; record that as an
AppArmor result, not a virtual-sysctl failure.
To verify a changed virtual value without modifying a live host setting,
use `net.ipv4.neigh.default.gc_thresh1` in this disposable Pod. Save its
original value, change it by one, and restore it with a shell exit trap.
While the changed value is still in effect, read the host's value from the
host network and mount namespaces and read the same key in another Pod.
Require only the test Pod to see the changed value, then verify restoration.

Do not infer L1 success from L0, systemd success from Docker, or ordinary container success from an FS enabled workload. Use `RUNTIME_AGNOSTIC_VALIDATION.md` for this branch's recorded evidence and open validation gaps.

For a runc/crun/youki performance comparison, report Kubernetes Pod
create-to-Ready separately from direct OCI `run` time. Use the same cached
image, OCI spec, node, and trivial command for each runtime; warm up first,
rotate execution order, and collect repeated wall time, user/system CPU,
and peak RSS. A Python `wait4` child can inherit the Python parent's memory
peak before `exec`, so measure runtime peak RSS with GNU `/usr/bin/time -f %M`
in a separate identical sequence. Keep steady Pod memory and containerd shim
RSS separate from the short-lived OCI runtime process. Unmount the temporary
containerd image snapshot and remove runtime state after testing. The 218
direct OCI results and their limits are in `RUNTIME_AGNOSTIC_VALIDATION.md`.
The [218 raw benchmark rows](data/oci-direct-218-20261217.csv) keep the
high-resolution timing and GNU `time` RSS sequences separate.
