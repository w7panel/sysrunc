# Standalone K3s Deployment on 218

Use `../fixtures/standalone-k3s-disk-218.yaml` to exercise K3s inside a Sysrunc
Pod without the `w7panel-ckm` controller. The fixture keeps the K3s image,
native snapshotter, rootfs annotation, private user namespace, and inner
network CIDRs used by `w7panel-ckm/pkg/resources/k3s_deployment.go`, while
removing its CR, token Secret, Service, and generated script. The independent
ConfigMap carries the mirror endpoints from `w7panel/etc/registries.yaml`.
The startup command copies its projected `registries.yaml` into the writable
rootfs before starting K3s, including after Pod recreation; do not mount a
read-only ConfigMap directly over the persistent K3s configuration file.
The Deployment is named `default/sysrunc-standalone-k3s-disk-218` and has a
dedicated `disk-default` 20Gi PVC of the same name. The older
`default/sysrunc-standalone-k3s-218` Deployment and its 8Gi `local-path` PVC
remain a separate historical test; do not mutate that bound PVC to switch
storage classes. On 218 that `local-path` claim exposed the host filesystem
despite its 8Gi request; the new Longhorn claim exposes a separate 20Gi
filesystem. The new Deployment uses `Recreate`
so two K3s servers do not write the same data directory concurrently.

1. Check the 218 kubeconfig, installed Sysrunc image and FS binary digest,
   RuntimeClass handler, node label, and existing PVC. Record the current
   Pod UID and host `/proc/1/mountinfo` count. Apply the fixture. Do not
   delete or reuse a business CKM or its PVC.
2. Require the Pod to become 2/2 Ready with `hostUsers:false`,
   `runtimeClassName: sysrunc`, the injected `sysrunc-rootfs` sidecar, and
   `sysrunc.io/rootfs-rw-layer`. A first app `StartError` is acceptable only
   when the normal retry reaches Ready. Check current sandbox handler and
   snapshotter. Run `df -h / /var/lib/rancher/k3s /var/lib/kubelet` inside
   `k3s-server` and inspect `/proc/self/mountinfo`; require the K3s data
   directories to use the dedicated 20Gi PVC. Check `df -h /` in the host
   PID 1 mount namespace separately when diagnosing disk pressure. This
   fixture exercises the rootfs path; it does not set
   `sysrunc.io/fs: "true"` for virtual `/proc` files.
3. In the `k3s-server` container, use `/bin/kubectl --kubeconfig
   /etc/rancher/k3s/k3s.yaml get nodes -o wide` and `get pods -A`. Require
   the inner node to be Ready. Apply
   `../fixtures/standalone-inner-deployment-218.yaml` through the inner
   `/bin/kubectl`, require its Deployment to become Available, and read the
   projected service account namespace from its HTTP response. Resolve the
   fixture's Service name with `nslookup` and fetch
   `http://sysrunc-inner-projected-218.default.svc.cluster.local/` from an
   inner application Pod using the inner cluster DNS; require the response
   `default`. The outer K3s container uses the outer cluster's DNS and will
   return NXDOMAIN for this name. This proves the projected
   volume, K3s Service DNS, Service routing, and kubelet mount propagation.
   Require the inner CoreDNS, local-path-provisioner, and metrics-server
   Deployments to become Available. Check their image-pull events and the
   generated `agent/etc/containerd/certs.d/docker.io/hosts.toml` for the
   configured mirror; a copied YAML alone does not prove K3s used it.
   For inner storage, apply `../fixtures/standalone-inner-pvc-218.yaml`,
   require its `local-path` PVC to bind and its Deployment to become
   Available, then record `/data/marker`. Keep this PVC across the outer
   restart. Afterward, recreate only the inner test Deployment's Pod and
   require a new UID with the same marker value.
   On 218, if inner containerd still times out pulling Docker Hub's
   `rancher/mirrored-pause:3.6` and `busybox:1.36`, copy those exact
   images from the host's K3s containerd to the inner containerd with
   `k3s ctr images export - IMAGE | kubectl exec -i ... -- /bin/ctr
   --address /run/k3s/containerd/containerd.sock --namespace k8s.io images
   import -`, then retry the inner Pod. Check `crictl images` in the inner
   container. Record the pull timeout separately from runtime startup.
4. In the outer container, inspect `/var/lib/kubelet` and
   `/var/lib/rancher/k3s` mount propagation in `/proc/self/mountinfo`. In the
   host PID 1 mount namespace, compare `/proc/1/mountinfo` entries under the
   dedicated PVC's `system/special/var/lib/kubelet`,
   `system/special/var/lib/rancher/k3s`, and `system/special/run/k3s`
   before and after the inner Pod starts. New inner kubelet or containerd
   mounts must not propagate onto the host PVC. `/run/k3s` is an additional
   special path in this fixture; it must use `MS_SLAVE` too, because native
   snapshotter rootfs binds appear beneath it. A `master:` entry without a
   `shared:` entry in the outer container's mountinfo is the expected state.
   Record host systemd PID 1 CPU over several two-second `top` samples, but
   do not claim this new Pod fixes existing old mount stacks.
5. Write a marker under `/var/lib/rancher/k3s`, recreate only this
   Deployment's Pod, and require a new UID, the same marker, Ready inner
   node, and no new host PVC child mounts. Keep the inner test Deployment
   and inner PVC Deployment running during recreation; require both and the
   three K3s system Deployments to return to Available, then read the
   projected namespace again through the Service. Container restarts during
   inner K3s recovery are possible; check final readiness and behavior. A disposable inner Pod with
   `restartPolicy: Never` can become `Unknown` after the outer K3s process
   restarts; delete that named Pod and create a fresh projected-volume Pod to
   verify recovery. Keep the PVC for review. Record
   any failed startup, kubelet, FS, or unmount events before another edit.

If the `local-path` PVC stays Pending, inspect the provisioner's helper Pod
and events first. On a busy 218 host, it can take longer than the API
object creation; a Pending PVC is not a Sysrunc runtime result. A stuck
deleting CKM Server Pod with mounts in the host namespace is a separate
cleanup task. Deleting its `Ckm` CR alone does not prove those mounts were
unmounted and may remove its PVC. Do not delete a CKM or PVC by discovery.

If host PID 1 CPU is high, count its `rootfs/special` mountinfo entries and
attribute them to named PVCs before changing anything. The 2026-12-16 218
case had 18,331 such entries, mainly from three old test CKMs, while this
standalone PVC contributed zero. Cleanup is limited to a CKM explicitly
identified as disposable, paused, and without a running Server Pod; preserve
its PVC. For a stale shared PVC bind copy, change only that copy to
`rprivate`, then use normal recursive unmount. Unmount remaining entries
beneath that PVC's `rootfs/special` source path deepest first, verifying the
target prefix for each mount and stopping on errors. Do not use lazy unmount
or extend the operation to business CKMs. Recount host mounts and sample PID
1 CPU afterward; see `RUNTIME_AGNOSTIC_VALIDATION.md` for the measured result.

After replacing this standalone K3s Pod, an old inner test Pod may appear
`Unknown` while its persisted containerd sandbox is `SANDBOX_NOTREADY`.
If the host still shows a mount under this fixture's
`system/special/run/k3s/.../sandboxes/OLD_ID/shm`, confirm `OLD_ID` belongs
to that old inner test Pod with inner `crictl pods --id OLD_ID -o json`.
Delete only that named, disposable inner Pod through the new K3s API and
recheck host mountinfo. On 218 this removed the final stale `shm` mount;
the outer kubelet could not unmount the old PVC while it remained. Keep
the PVC and the new inner Pod intact.
