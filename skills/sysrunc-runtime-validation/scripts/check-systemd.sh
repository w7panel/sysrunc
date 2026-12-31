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
if spec.get("runtimeClassName") or spec.get("hostUsers") is not False:
    sys.exit("FAIL: systemd FS Pod must use the default adapter with hostUsers=false")
annotations = data["metadata"].get("annotations", {})
if "sysrunc.io/original-runtimeclass" not in annotations or "sysrunc.io/upstream-handler" not in annotations:
    sys.exit("FAIL: missing admission runtime routing annotations")
annotation = data["metadata"].get("annotations", {}).get("sysrunc.io/rootfs-rw-layer", "")
if data["metadata"].get("annotations", {}).get("sysrunc.io/fs") != "true":
    sys.exit("FAIL: systemd Pod must enable Sysrunc FS")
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
command = app.get("command", [])
bootstrap = (len(command) == 3 and command[:2] == ["/bin/sh", "-ec"]
             and all(line in command[2] for line in (
                 "ln -sfn /dev/null /etc/systemd/system/netplan-configure.service",
                 "ssh-keygen -A", "exec /sbin/init")))
if app.get("image") not in ("oowy/systemd:ubuntu-26.04",
                            "registry.cdn.w7.cc/oowy/systemd:ubuntu-26.04") or not (command == ["/sbin/init"] or bootstrap):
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
check_systemd() {
  k exec "$pod" -c "$container" -- sh -ec '
  test "$(cat /proc/1/comm)" = systemd
  test "$(stat -f -c %T /sys/fs/cgroup)" = cgroup2fs
  test -w /sys/fs/cgroup/init.scope/cgroup.procs
  test "$(systemctl is-active basic.target)" = active
  test "$(systemctl is-active multi-user.target)" = active
  test "$(systemctl is-active systemd-journald)" = active
  test "$(systemctl is-active ssh)" = active
  test "$(systemctl is-system-running)" = running
  test -z "$(systemctl --failed --no-legend --plain)"
  for unit in sys-kernel-config.mount sys-kernel-debug.mount sys-kernel-tracing.mount; do
    test "$(systemctl show --value -p ConditionResult "$unit")" = no
  done
  grep -q sysruncfs /proc/self/mountinfo
  test -r /proc/cpuinfo
'
}

# Kubernetes can mark a Pod Ready before PID 1 reaches multi-user.target.
# Give the named systemd workload time to finish booting, but keep the UID,
# container start time, and restart count from the first Ready observation.
for attempt in {1..60}; do
  if check_output=$(check_systemd 2>&1); then
    break
  fi
  if (( attempt == 60 )); then
    printf 'FAIL: systemd checks did not pass within 120s: %s\n' "$check_output" >&2
    k exec "$pod" -c "$container" -- systemctl --failed --no-legend --plain >&2 || true
    exit 1
  fi
  sleep 2
done
sleep "$stability_seconds"
after=$(inspect)
if [[ "$after" != "$before" ]]; then
  printf 'FAIL: systemd Pod restarted or was replaced: before=%s after=%s\n' "$before" "$after" >&2
  exit 1
fi
printf 'systemd image passed: pod=%s/%s uid/restarts/start=%s stable=%ss\n' \
  "$namespace" "$pod" "$after" "$stability_seconds"
