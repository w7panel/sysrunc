#!/usr/bin/env bash
set -euo pipefail

if [[ -z "${L0_KUBECONFIG:-}" ]]; then
  echo 'required: L0_KUBECONFIG' >&2
  exit 2
fi
command -v kubectl >/dev/null || { echo 'kubectl is required' >&2; exit 2; }
command -v python3 >/dev/null || { echo 'python3 is required' >&2; exit 2; }

namespace=${SYSTEMD_NAMESPACE:-default}
pod=${SYSTEMD_POD:-sysrunc-systemd-opencloudos-9}
container=${SYSTEMD_CONTAINER:-opencloudos}
stability_seconds=${SYSTEMD_STABILITY_SECONDS:-30}
[[ "$stability_seconds" =~ ^[0-9]+$ ]] || { echo 'SYSTEMD_STABILITY_SECONDS must be a nonnegative integer' >&2; exit 2; }

k() { kubectl --kubeconfig "$L0_KUBECONFIG" -n "$namespace" "$@"; }

inspect() {
  k get pod "$pod" -o json | python3 -c '
import json, sys
container = sys.argv[1]
data = json.load(sys.stdin)
spec = data["spec"]
if spec.get("runtimeClassName") != "sysrunc" or spec.get("hostUsers") is not False:
    sys.exit("FAIL: OpenCloudOS Pod must use sysrunc with hostUsers=false")
annotation = data["metadata"].get("annotations", {}).get("sysrunc.io/rootfs-rw-layer", "")
try:
    layers = json.loads(annotation)
except ValueError:
    sys.exit("FAIL: missing or invalid rootfs annotation")
layer = next((item for item in layers if item.get("name") == container), None)
if not layer or not layer.get("path"):
    sys.exit("FAIL: OpenCloudOS container needs a persistent rootfs layer")
volumes = {item["name"]: item for item in spec.get("volumes", [])}
if not volumes.get(layer.get("volumeName"), {}).get("persistentVolumeClaim", {}).get("claimName"):
    sys.exit("FAIL: rootfs layer must use a PVC")
containers = {item["name"]: item for item in spec["containers"]}
app = containers.get(container, {})
if app.get("image") != "opencloudos/opencloudos9-init:latest" or app.get("command") != ["/sbin/init"]:
    sys.exit("FAIL: unexpected OpenCloudOS image or command")
if app.get("securityContext", {}).get("privileged") is True:
    sys.exit("FAIL: OpenCloudOS app must be nonprivileged")
statuses = {item["name"]: item for item in data.get("status", {}).get("containerStatuses", [])}
status = statuses.get(container, {})
if not status.get("ready") or "running" not in status.get("state", {}):
    sys.exit("FAIL: OpenCloudOS container is not running and ready")
if not any(item.get("type") == "Ready" and item.get("status") == "True"
           for item in data.get("status", {}).get("conditions", [])):
    sys.exit("FAIL: OpenCloudOS Pod is not Ready")
print("{} {} {} {}".format(data["metadata"]["uid"], status["restartCount"],
                           status["state"]["running"]["startedAt"], status.get("imageID", "")))
' "$container"
}

k wait "pod/$pod" --for=condition=Ready --timeout=180s >/dev/null
before=$(inspect)
k exec "$pod" -c "$container" -- sh -ec '
  test "$(cat /proc/1/comm)" = systemd
  test "$(systemctl is-system-running)" = running
  test -z "$(systemctl --failed --no-legend --plain)"
  test "$(systemctl is-active basic.target)" = active
  test "$(systemctl is-active multi-user.target)" = active
  for unit in sys-kernel-debug.mount sys-kernel-tracing.mount sys-kernel-config.mount; do
    test "$(systemctl show "$unit" -p LoadState --value)" = loaded
    test "$(systemctl show "$unit" -p ActiveState --value)" = inactive
    test "$(systemctl show "$unit" -p ConditionResult --value)" = no
    test "$(systemctl is-enabled "$unit" 2>/dev/null)" != masked
  done
  for path in /sys/kernel/debug /sys/kernel/tracing /sys/kernel/config; do
    ! awk -v path="$path" '\''$5 == path {found=1} END {exit !found}'\'' /proc/self/mountinfo
  done
  for pid in 1 $$; do
    for field in CapBnd CapEff; do
      cap=$(awk -v field="$field:" '\''$1 == field {print $2}'\'' "/proc/$pid/status")
      test $(( (0x$cap >> 17) & 1 )) -eq 0
    done
  done
'
sleep "$stability_seconds"
after=$(inspect)
if [[ "$after" != "$before" ]]; then
  printf 'FAIL: OpenCloudOS Pod restarted or was replaced: before=%s after=%s\n' "$before" "$after" >&2
  exit 1
fi
printf 'OpenCloudOS 9 systemd passed: pod=%s/%s uid/restarts/start/imageID=%s stable=%ss; three mount units skipped, filesystems not mounted\n' \
  "$namespace" "$pod" "$after" "$stability_seconds"
