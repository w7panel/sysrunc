#!/usr/bin/env bash
set -euo pipefail

if [[ -z "${L0_KUBECONFIG:-}" ]]; then
  echo 'required: L0_KUBECONFIG' >&2
  exit 2
fi
command -v kubectl >/dev/null || { echo 'kubectl is required' >&2; exit 2; }
command -v python3 >/dev/null || { echo 'python3 is required' >&2; exit 2; }

namespace=${SYSTEMD_NAMESPACE:-default}
pod=${SYSTEMD_POD:-sysrunc-systemd-ubuntu-26}
container=${SYSTEMD_CONTAINER:-ubuntu}
stability_seconds=${SYSTEMD_STABILITY_SECONDS:-30}
[[ "$stability_seconds" =~ ^[0-9]+$ ]] || { echo 'SYSTEMD_STABILITY_SECONDS must be a nonnegative integer' >&2; exit 2; }

k() { kubectl --kubeconfig "$L0_KUBECONFIG" -n "$namespace" "$@"; }

inspect() {
  k get pod "$pod" -o json | python3 -c '
import json, sys
pod, container = sys.argv[1:]
data = json.load(sys.stdin)
spec = data["spec"]
if spec.get("runtimeClassName") != "sysrunc" or spec.get("hostUsers") is not False:
    sys.exit("FAIL: systemd Pod must use sysrunc with hostUsers=false")
annotation = data["metadata"].get("annotations", {}).get("sysrunc.io/rootfs-rw-layer", "")
try:
    layers = json.loads(annotation)
except ValueError:
    sys.exit("FAIL: missing or invalid rootfs annotation")
layer = next((layer for layer in layers if layer.get("name") == container
              and layer.get("persistentSpecialMounts") is True), None)
if layer is None:
    sys.exit("FAIL: systemd container needs a persistent special rootfs layer")
volumes = {item["name"]: item for item in spec.get("volumes", [])}
if not volumes.get(layer.get("volumeName"), {}).get("persistentVolumeClaim", {}).get("claimName"):
    sys.exit("FAIL: systemd rootfs layer must use a PVC")
containers = {item["name"]: item for item in spec["containers"]}
app = containers.get(container, {})
if app.get("image") != "oowy/systemd:ubuntu-26.04" or app.get("command") != ["/sbin/init"]:
    sys.exit("FAIL: unexpected systemd test image or command")
statuses = {item["name"]: item for item in data.get("status", {}).get("containerStatuses", [])}
status = statuses.get(container, {})
if not status.get("ready") or "running" not in status.get("state", {}):
    sys.exit("FAIL: systemd container is not running and ready")
if not any(item.get("type") == "Ready" and item.get("status") == "True"
           for item in data.get("status", {}).get("conditions", [])):
    sys.exit("FAIL: systemd Pod is not Ready")
print("{} {} {}".format(data["metadata"]["uid"], status["restartCount"],
                        status["state"]["running"]["startedAt"]))
' "$pod" "$container"
}

k wait "pod/$pod" --for=condition=Ready --timeout=180s >/dev/null
before=$(inspect)
k exec "$pod" -c "$container" -- sh -ec '
  test "$(cat /proc/1/comm)" = systemd
  test "$(stat -f -c %T /sys/fs/cgroup)" = cgroup2fs
  test -w /sys/fs/cgroup/init.scope/cgroup.procs
  test "$(systemctl is-active basic.target)" = active
  test "$(systemctl is-active multi-user.target)" = active
'
sleep "$stability_seconds"
after=$(inspect)
if [[ "$after" != "$before" ]]; then
  printf 'FAIL: systemd Pod restarted or was replaced: before=%s after=%s\n' "$before" "$after" >&2
  exit 1
fi
printf 'systemd image passed: pod=%s/%s uid/restarts/start=%s stable=%ss\n' \
  "$namespace" "$pod" "$after" "$stability_seconds"
