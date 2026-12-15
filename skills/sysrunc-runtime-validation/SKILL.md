---
name: sysrunc-runtime-validation
description: Validate Sysrunc FS with an unchanged OCI runtime on L0 or nested L1, including systemd and Docker workloads. Use for runtime selection, installation, Pod behavior, and persistence checks; use sysrunc-in-sysrunc-test for the older dedicated CKM L2 acceptance history.
---

# Sysrunc runtime validation

Validate the runtime that actually handled a workload, its FS behavior, and the workload's own behavior. Treat **L0/L1** as locations and **systemd/Docker** as workload types: run only the combinations relevant to the request, and report each combination separately. In the CKM topology, the L0 target is the explicitly named CKM Server Pod on the host Kubernetes cluster; L1 is K3s inside that CKM. An L1 application Pod is an L2 workload in the older skill's terminology. A sibling Pod on the host cluster is an auxiliary comparison, not proof for the L0 CKM target.

This skill covers the FS-owned OCI adapter experiment. `charts/sysrunc/values.yaml` selects an absolute upstream binary with `ociAdapter.upstreamRuntimePath`; an empty value selects the bundled Sysrunc runtime. The wrapper, preparation tool, and hook live under `fs/cmd/sysrunc-oci-*`. Do not count a RuntimeClass name, a Ready Pod, or an FS socket alone as proof that an unchanged runc or crun was used.

## Choose the target and evidence

Read [targets and runtime identity](references/targets.md) for L0 or L1 setup, installation, and handler checks. Read [workload checks](references/workloads.md) for systemd or Docker. The older [nested acceptance skill](../sysrunc-in-sysrunc-test/SKILL.md) supplies a known L0 systemd fixture and CKM/L2 probes; its fixed `check-status.sh` assumes `BinaryName` ends in `/sysrunc`, so adapt that assertion when the handler selects `sysrunc-oci-runtime`.

For the Oowy Ubuntu 22.04 and Rocky Linux 10 images on the host cluster's default runc handler, use the [two-image default runc acceptance](references/oowy-default-runc.md). It covers both omitted `hostUsers` and `hostUsers: false` without `runtimeClassName`.
When validating an alternate outer OCI handler such as `sysrunc-crun`, repeat
both images and both `hostUsers` modes. Check the current CRI sandbox handler
separately from Docker's child runtime, and run the Docker pull, bridge DNS,
external HTTP, and published port checks in each requested combination.

Before changing a cluster, identify the kubeconfig, cluster, namespace, dedicated CKM if L1, workload name, selected upstream runtime, image or binary digest, Chart release/revision, and PVCs. Use named disposable workloads; keep persistent test data available for review. Do not select a business CKM or delete PVCs by discovery. A locally imported image proves a source build, not a published release.

## Proof sequence

1. For code changes, run relevant tests in `fs/`. To prove actual FUSE and two unchanged runtimes, use the opt-in `TestOCIRealFuseIntegration` instructions in `RUNTIME_AGNOSTIC_VALIDATION.md`; its isolated containerd CRI case and real `/dev/fuse` are distinct from the mock mount RPC test. Record any skipped prerequisites.
2. On each requested L0 or L1 target, inspect the installed CRI handler and binary path, the wrapper's selected upstream runtime, installed binary hash, FS daemon, and snapshotter. Confirm the workload's current CRI sandbox uses the expected handler. An installed wrapper does not prove the specific Pod used it.
3. When FS is enabled, check its behavior inside the workload before evaluating systemd or Docker: inspect `/proc/self/mountinfo` for `sysruncfs`, read a virtual file such as `/proc/cpuinfo`, and exercise a relevant seccomp-backed operation. A successful socket connection is only a health signal.
   After an installer upgrade or FS restart, repeat the virtual-file read in Pods that were already running. A Pod can remain Ready while FUSE recovery is still scanning, and a read can temporarily return `Transport endpoint is not connected`. Check the FS recovery journal or counters, then retry the same Pod after the scan; record a persistent failure only if reads still fail after recovery completes. Preserve its UID until that distinction is clear.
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

Do not infer L1 success from L0, systemd success from Docker, or ordinary container success from an FS enabled workload. The old [acceptance matrix](../sysrunc-in-sysrunc-test/references/acceptance-matrix.md) remains the detailed historical L0→L1→L2 record; use its evidence where a task specifically involves that topology.
