---
name: sysrunc-in-sysrunc-test
description: Validate a dedicated Sysrunc-in-Sysrunc CKM K3s cluster and its L2 workloads with the historical nested acceptance matrix. For current L0/L1 systemd, Docker, or unchanged OCI runtime validation, use sysrunc-runtime-validation.
---

# Sysrunc nested integration test

For a current L0/L1 systemd or Docker workload, or the FS-owned OCI adapter
with an unchanged runc or crun, use [sysrunc-runtime-validation](../sysrunc-runtime-validation/SKILL.md).
This skill keeps the dedicated CKM and L2 acceptance history.

Use this skill when accepting a dedicated L0 Kubernetes → L1 CKM K3s → L2
workload topology. Read [the acceptance matrix](references/acceptance-matrix.md)
before changing the cluster. Record the image digest or binary hash, chart
revision, CKM identity, storage class, Pod names, and failed assertions.

## Scope and namespace rules

- L0 is the host Kubernetes cluster. The **L1 K3s Server Pod scheduled on L0**
  must have `spec.hostUsers: false`. Verify its outer runtime class and
  `/dev/fuse` access. Apply the same rule to any Pod that runs another nested
  K3s server.
- L1 is K3s inside that Server Pod. Its agent and admission Pods do not need
  `hostUsers: false` merely because the K3s Server Pod has it.
- L1 must load a `sysrunc` CRI handler with `BinaryName` pointing to the new
  Sysrunc binary and `snapshotter = "sysrunc"`. A RuntimeClass object or a
  Running Pod alone does not prove which binary handled the sandbox.
- L2 is an ordinary workload Pod created in L1 with `runtimeClassName: sysrunc`.
  It does not need `hostUsers: false`. Confirm its CRI sandbox uses
  `runtimeHandler: sysrunc`, then check HTTP and PVC behavior.
- FS-enabled Pods are a separate gate. If admission sets `hostUsers: false`
  and kubelet reports that the handler lacks user namespace support, mark FS,
  seccomp notify, and FS-dependent rootfs cases **failed**. Do not infer their
  success from the ordinary nginx case or from a live FS socket.
- The `/dev/fuse` regression is a separate L0 FS gate. Test both
  `hostUsers:false` and unset `hostUsers`: a usable 10:229 character device
  alone is insufficient. Each FS Pod needs exactly one independent
  `/dev/fuse` mount, installed by FS without a Pod hostPath volume. The fix
  belongs in FS; do not add an OCI mount back to runc.
- The Ubuntu and OpenCloudOS 9 systemd images are **L0 workload tests**. They
  do not run K3s. Run each with the L0 `sysrunc` handler, `hostUsers: false`,
  and its own rootfs PVC. An image `VOLUME /sys/fs/cgroup` must not hide cgroup2.

## Safe execution

Use a named, disposable CKM and unique test resource names. Pass the L0
kubeconfig and the exact CKM Server Pod explicitly. Never select a business CKM by discovery or run the
old `sysbox-in-sysbox` scripts: those scripts hardcode Sysbox handlers, Charts,
and cleanup targets. Do not uninstall or replace L0 Sysbox while validating
an isolated CKM. A test image imported only into L1 containerd proves that
local build, not a published release.

The read-only status checker can collect the baseline for an existing CKM and
L2 Pod:

```bash
L0_KUBECONFIG=/path/to/host.config \
CKM_NAMESPACE=<outer-namespace> CKM_SERVER_POD=<outer-server-pod> \
L2_NAMESPACE=default L2_POD=<test-pod> \
  bash skills/sysrunc-in-sysrunc-test/scripts/check-status.sh
```

The checker runs `/bin/kubectl` and `/bin/crictl` inside the CKM Server's
`k3s-server` container. Set `CKM_SERVER_CONTAINER` only if the container has a
different name. No external L1 kubeconfig or L1 Helm binary is needed.

## L0 `/dev/fuse` mount regression test

Apply [the paired FS fixture](fixtures/fuse-device.yaml) on L0 with unique Pod
names, then run the checker against those names. It requires Ready Pods, the
`sysrunc` runtime, `sysrunc.io/fs`, no `/dev/fuse` hostPath, an openable 10:229
character device, exactly one separate `/dev/fuse` mount, and exactly one
FUSE `/proc/cpuinfo` mount in **both** user namespace modes.

```bash
kubectl --kubeconfig "$L0_KUBECONFIG" apply -f skills/sysrunc-in-sysrunc-test/fixtures/fuse-device.yaml
L0_KUBECONFIG=/path/to/host.config \
  bash skills/sysrunc-in-sysrunc-test/scripts/check-fuse-device.sh
```

Set `FUSE_NAMESPACE`, `FUSE_USERNS_POD`, and `FUSE_DEFAULT_POD` for renamed
fixtures. Also inspect `/dev/fuse` in the named CKM Server Pod and a fresh
L2 FS Pod. Record the FS binary hash and deployed image digest: a local unit
test of the FS mount logic does not close the live 218 gate.

Then follow the functional cases in the matrix. A failed case remains failed
until the cause is fixed and the same assertion is rerun. Keep the test PVCs
and their markers for review; delete only named disposable resources when
cleanup is requested, and require explicit storage cleanup authorization before
deleting PVCs.

For the L2 storage gates, apply
[the two-PVC fixture](fixtures/l2-pvc-persistence.yaml) inside the named CKM
Server with `/bin/kubectl --kubeconfig /etc/rancher/k3s/k3s.yaml`. Change its
three names together for a fresh run. After checking image-file initialization,
write distinct markers in `/usr/share/nginx/html` and `/srv/data`, record the
Pod UID, delete and recreate **only that Pod**, and verify a new UID, both
markers, and HTTP. Keep both PVCs.

## L0 systemd image test

Apply [the dedicated fixture](fixtures/systemd-ubuntu-26.yaml) to L0 after
choosing the intended namespace and storage class. Its Pod uses
`registry.cdn.w7.cc/oowy/systemd:ubuntu-26.04`, generates SSH host keys,
masks the CNI-inapplicable `netplan-configure.service`, then execs `/sbin/init`
with Sysrunc FS and a dedicated rootfs PVC. The
first app start may retry while the rootfs sidecar is being created; wait for
the Pod to become Ready. Do not reuse a business PVC or a rootfs path already
mounted by another Pod.

```bash
kubectl --kubeconfig "$L0_KUBECONFIG" apply -f skills/sysrunc-in-sysrunc-test/fixtures/systemd-ubuntu-26.yaml
L0_KUBECONFIG=/path/to/host.config \
  bash skills/sysrunc-in-sysrunc-test/scripts/check-systemd.sh
```

The checker requires systemd as PID 1, a writable cgroup2 `init.scope`, active
`basic.target`, `multi-user.target`, journald, and SSH, a `running` systemd
state, zero failed units, a real Sysrunc FS mount, Pod Ready, and no app-container restart
or Pod replacement during the 30-second stability window. Set
`SYSTEMD_NAMESPACE`, `SYSTEMD_POD`, and `SYSTEMD_CONTAINER` when checking a
different named test Pod. Preserve its PVC and rootfs path for review.

## L0 OpenCloudOS 9 systemd image test

Apply [the OpenCloudOS fixture](fixtures/systemd-opencloudos-9.yaml) to L0
with a dedicated PVC and unique rootfs path. The admission webhook injects the
`sysrunc-rootfs` pause sidecar from the rootfs annotation. The app runs the
unmodified `opencloudos/opencloudos9-init:latest` image via `/sbin/init`,
without privileged mode, `setpriv`, or masked systemd units. Record the
resolved image ID because the `latest` tag can change.

```bash
kubectl --kubeconfig "$L0_KUBECONFIG" apply -f skills/sysrunc-in-sysrunc-test/fixtures/systemd-opencloudos-9.yaml
L0_KUBECONFIG=/path/to/host.config \
  bash skills/sysrunc-in-sysrunc-test/scripts/check-opencloudos-systemd.sh
```

The checker verifies a Ready Pod, systemd `running`, no failed units, active
targets, and stable app identity for 30 seconds. For `hostUsers:false`, Sysrunc
must remove `CAP_SYS_RAWIO` from PID 1 and `kubectl exec`; the original
debugfs, tracefs, and configfs mount units then have `ConditionResult=no` and
remain inactive. Check that none of the three filesystems was mounted. This is
systemd startup acceptance, **not** acceptance of those mounts. Preserve the
test PVC and rootfs path for review. As with the Ubuntu fixture, the first app
start can retry while the sidecar is created; judge the stable Ready state.
