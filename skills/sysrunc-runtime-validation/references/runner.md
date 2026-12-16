# Scoped acceptance runner

Use `scripts/validate.py` for repeated, named workload checks. It does not install
Sysrunc, change a CRI handler, pull an image, create a PVC, or publish an artifact.
Prepare those once, then reuse the image and PVC across runs. The runner uses
`kubectl`, `crictl`, and standard Python 3; it needs no Python packages.

Create a JSON config outside the repo for the target. Example for a host-node
case (replace the host, paths, names, and expected values):

```json
{
  "kubeconfig": "/path/to/host-kubeconfig",
  "namespace": "default",
  "cri_command": ["ssh", "test-node", "k3s", "crictl"],
  "node_command": ["ssh", "test-node"],
  "stability_seconds": 30,
  "cases": [
    {
      "name": "ubuntu-runc-rootfs",
      "pod": "sysrunc-accept-ubuntu-runc-001",
      "container": "ubuntu",
      "manifest": "/path/to/named-pod-and-pvc.yaml",
      "expected_handler": "sysrunc",
      "expected_binary": "/usr/bin/sysrunc-oci-runtime",
      "expected_snapshotter": "sysrunc",
      "expected_upstream": "/usr/bin/sysrunc",
      "expected_host_users": false,
      "expected_image": "registry.cdn.w7.cc/oowy/systemd:ubuntu-26.04",
      "marker_path": "/root/sysrunc-accept-marker",
      "fs": true,
      "systemd": true
    }
  ]
}
```

The manifest must contain exactly one Pod with the configured name and
namespace; it may also contain a PVC document, but the PVC must already exist.
The runner creates only the Pod. Keep the PVC when changing the Pod name for
another fresh run. Use distinct Pod and PVC names for concurrent cases. The
`cri_command` prefix must run `crictl` on the **node hosting that Pod**; the
`node_command` prefix must run `cat` and `sha256sum` on that same node. A
fixed SSH host is suitable only for a Pod pinned to that host. For an L1 CKM,
the prefixes can instead use `kubectl exec <named CKM server> -- /bin/crictl`
and `kubectl exec <named CKM server> --`, with the appropriate L0 kubeconfig
and namespace in those command arrays. The workload's `kubeconfig` must point
to L1. Verify the CKM Server Pod and node identity separately as in
[targets.md](targets.md).
Set `expected_host_users` to `null` when the field must be omitted, or to
`false` when testing a user namespace. Use a distinct case for each image,
handler, and `hostUsers` combination that the request requires.

Run only the scope relevant to the change:

```sh
python3 skills/sysrunc-runtime-validation/scripts/validate.py smoke --config /tmp/accept.json --case ubuntu-runc-rootfs
python3 skills/sysrunc-runtime-validation/scripts/validate.py fresh --config /tmp/accept.json --case ubuntu-runc-rootfs
python3 skills/sysrunc-runtime-validation/scripts/validate.py persistence --config /tmp/accept.json --case ubuntu-runc-rootfs --allow-recreate
python3 skills/sysrunc-runtime-validation/scripts/validate.py full --config /tmp/accept.json --allow-recreate
python3 skills/sysrunc-runtime-validation/scripts/validate.py full --config /tmp/accept.json --allow-recreate --jobs 2
```

| Profile | Behavior | Use |
| --- | --- | --- |
| `smoke` | Reuses an existing Pod. Checks Ready, current UID and CRI sandbox, adapter and selected upstream hash, real FS mount, seccomp, virtual reads, and requested workload assertions. | Routine check or post-restart recovery. |
| `fresh` | Requires the named Pod to be absent. Creates it and repeats all checks after an unchanged 30-second (or longer) stability window. | Runtime, FS, installer, or image change. |
| `persistence` | Requires the named Pod and PVC. Writes a unique marker, deletes and recreates only that Pod, verifies a new UID and the marker, and reruns stable checks. | Rootfs, PVC, recovery, or mount propagation change. |
| `full` | Runs `fresh` and, for cases with `marker_path`, `persistence` across all configured cases. | Release acceptance matrix. |

The runner emits one JSON result per case and returns nonzero if any case
fails. It prints `kubectl describe pod` on failure. A pass includes the
current CRI handler, `binary_name`, snapshotter, upstream path, and hashes
when `node_command` is configured. Set `expected_adapter_sha256` and
`expected_upstream_sha256` to pin an artifact. Without `node_command`, the
hash fields are absent; collect those manually before claiming installed
runtime identity. The runner reads an adjacent `<binary_name>.runtime` file;
for an environment-selected upstream runtime, inspect its selection and hash
manually.

`--jobs` runs independent cases concurrently. Mutating profiles reject
parallel cases that reference the same PVC. Keep the default of one job when
the test node lacks enough CPU or memory for simultaneous systemd and Docker
startup.

For an existing Docker child, set `docker_child` and `docker_port`. The runner
checks `dockerd`, the data root and driver, the running child, and its
published local HTTP port. It explicitly starts the named child after Pod
creation or recreation. Image pulls, fresh Docker installation, bridge DNS,
external HTTP, PVC unmount propagation, FS recovery counters, and daemon logs
remain the checks in [workloads.md](workloads.md) and the main skill. Do not
report those as passed from the runner's JSON alone. A `smoke` result does not
prove fresh startup, and a locally imported image does not prove a published
release.
