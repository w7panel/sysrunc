#!/usr/bin/env python3
"""在当前 kubeconfig 的单节点上轮换比较直连与 Sysrunc adapter 的 Pod 就绪时间。"""
import argparse
import csv
import json
import subprocess
import time


def kubectl(*args, data=None):
    return subprocess.run(["kubectl", *args], input=data, text=True, capture_output=True, check=True).stdout


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--node", required=True)
    parser.add_argument("--rounds", type=int, default=5)
    parser.add_argument("--output", required=True)
    parser.add_argument("--runtimes", default="runc,crun", help="逗号分隔：runc,crun,youki")
    parser.add_argument("--modes", default="direct,adapter-plain,adapter-fs", help="逗号分隔：direct,adapter-plain,adapter-fs")
    parser.add_argument("--direct-crun-class", default="crun-direct-perf")
    parser.add_argument("--direct-youki-class", default="youki-direct-perf")
    parser.add_argument("--adapter-youki-class", default="youki")
    parser.add_argument("--direct-runc-class", default="runc-direct-perf")
    parser.add_argument("--adapter-runc-class", default="runc")
    parser.add_argument("--adapter-crun-class", default="crun")
    args = parser.parse_args()
    selected = [value.strip() for value in args.runtimes.split(",")]
    if not selected or len(selected) != len(set(selected)) or any(
        value not in {"runc", "crun", "youki"} for value in selected
    ):
        parser.error("--runtimes 只能包含不重复的 runc、crun、youki")
    selected_modes = [value.strip() for value in args.modes.split(",")]
    if not selected_modes or len(selected_modes) != len(set(selected_modes)) or any(
        value not in {"direct", "adapter-plain", "adapter-fs"} for value in selected_modes
    ):
        parser.error("--modes 只能包含不重复的 direct、adapter-plain、adapter-fs")
    classes = {
        "runc": (args.direct_runc_class, args.adapter_runc_class),
        "crun": (args.direct_crun_class, args.adapter_crun_class),
        "youki": (args.direct_youki_class, args.adapter_youki_class),
    }
    variants = []
    for mode in selected_modes:
        for runtime in selected:
            direct, adapter = classes[runtime]
            variants.append((runtime, mode, direct if mode == "direct" else adapter, mode == "adapter-fs"))
    rows = []
    try:
        for round_index in range(args.rounds):
            order = variants[round_index % len(variants):] + variants[:round_index % len(variants)]
            for runtime, mode, runtime_class, fs in order:
                name = f"sysrunc-perf-{runtime}-{mode}-{round_index}"
                pod = {
                    "apiVersion": "v1", "kind": "Pod",
                    "metadata": {"name": name, "namespace": "default", "annotations": {"sysrunc.io/fs": "true"} if fs else {}},
                    "spec": {"nodeName": args.node, "restartPolicy": "Always", "terminationGracePeriodSeconds": 1, "containers": [{
                        "name": "app", "image": "docker.io/library/busybox:1.36", "imagePullPolicy": "IfNotPresent",
                        "command": ["/bin/sleep", "3600"]}]},
                }
                if runtime_class:
                    pod["spec"]["runtimeClassName"] = runtime_class
                start = time.perf_counter_ns()
                try:
                    kubectl("create", "-f", "-", data=json.dumps(pod))
                    deadline = time.monotonic() + 30
                    while time.monotonic() < deadline:
                        info = json.loads(kubectl("get", "pod", name, "-o", "json"))
                        status = info.get("status", {})
                        ready = any(x.get("type") == "Ready" and x.get("status") == "True" for x in status.get("conditions", []))
                        if ready:
                            elapsed = (time.perf_counter_ns() - start) / 1e9
                            if fs:
                                kubectl("exec", name, "--", "sh", "-ec", "grep /proc/cpuinfo /proc/self/mountinfo | grep -q sysruncfs; cat /proc/cpuinfo >/dev/null")
                            rows.append([round_index, runtime, mode, runtime_class, elapsed, info["metadata"]["uid"], status.get("phase"), fs])
                            break
                        time.sleep(.1)
                    else:
                        raise TimeoutError(f"{name} not Ready: {status}")
                finally:
                    kubectl("delete", "pod", name, "--ignore-not-found", "--grace-period=1", "--wait=true")
                print(f"round={round_index} {runtime} {mode} {elapsed:.3f}s", flush=True)
    finally:
        with open(args.output, "w", newline="") as output:
            writer = csv.writer(output)
            writer.writerow(["round", "runtime", "mode", "runtime_class", "create_to_ready_s", "uid", "phase", "fs_verified"])
            writer.writerows(rows)


if __name__ == "__main__":
    main()
