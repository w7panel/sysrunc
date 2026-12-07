#!/usr/bin/env bash
set -euo pipefail

[[ -n "${L0_KUBECONFIG:-}" ]] || { echo 'required: L0_KUBECONFIG' >&2; exit 2; }
command -v kubectl >/dev/null || { echo 'kubectl is required' >&2; exit 2; }
command -v python3 >/dev/null || { echo 'python3 is required' >&2; exit 2; }

namespace=${FUSE_NAMESPACE:-default}
userns_pod=${FUSE_USERNS_POD:-sysrunc-fuse-device-userns}
default_pod=${FUSE_DEFAULT_POD:-sysrunc-fuse-device-default}
k() { kubectl --kubeconfig "$L0_KUBECONFIG" -n "$namespace" "$@"; }

check_pod() {
  local pod=$1 expected=$2
  k wait "pod/$pod" --for=condition=Ready --timeout=180s >/dev/null
  k get pod "$pod" -o json | python3 -c '
import json, sys
name, expected = sys.argv[1:]
pod = json.load(sys.stdin)
spec = pod["spec"]
if spec.get("runtimeClassName") != "sysrunc" or pod["metadata"].get("annotations", {}).get("sysrunc.io/fs") != "true":
    sys.exit("FAIL: {} must use sysrunc with FS annotation".format(name))
actual = spec.get("hostUsers")
if (expected == "false" and actual is not False) or (expected == "unset" and actual is not None):
    sys.exit("FAIL: {} has unexpected hostUsers={!r}".format(name, actual))
if any(volume.get("hostPath", {}).get("path") == "/dev/fuse" for volume in spec.get("volumes", [])):
    sys.exit("FAIL: {} must receive /dev/fuse without a hostPath volume".format(name))
if not any(item.get("type") == "Ready" and item.get("status") == "True" for item in pod.get("status", {}).get("conditions", [])):
    sys.exit("FAIL: {} is not Ready".format(name))
print("{}: uid={} hostUsers={}".format(name, pod["metadata"]["uid"], expected))
' "$pod" "$expected"
  k exec "$pod" -c app -- sh -ec '
    test -c /dev/fuse
    test "$(stat -c %t:%T /dev/fuse)" = a:e5
    dd if=/dev/fuse of=/dev/null count=0 >/dev/null 2>&1
    fuse_count=$(awk '\''$5 == "/dev/fuse" {n++} END {print n+0}'\'' /proc/self/mountinfo)
    cpu_count=$(awk '\''$5 == "/proc/cpuinfo" && $0 ~ / - fuse/ {n++} END {print n+0}'\'' /proc/self/mountinfo)
    echo "/dev/fuse mounts=$fuse_count /proc/cpuinfo FUSE mounts=$cpu_count"
    test "$fuse_count" = 1
    test "$cpu_count" = 1
  ' || { printf 'FAIL: %s needs an openable 10:229 /dev/fuse device with exactly one independent mount and one FUSE /proc/cpuinfo mount\n' "$pod" >&2; return 1; }
  printf 'PASS: %s has one independent /dev/fuse mount\n' "$pod"
}

check_pod "$userns_pod" false
check_pod "$default_pod" unset
