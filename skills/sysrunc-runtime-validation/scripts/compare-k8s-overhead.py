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
    args = parser.parse_args()
    variants = [
        ("runc", "direct", "runc-direct-perf-218", False),
        ("crun", "direct", "crun", False),
        ("runc", "adapter-plain", "sysrunc", False),
        ("crun", "adapter-plain", "sysrunc-crun", False),
        ("runc", "adapter-fs", "sysrunc", True),
        ("crun", "adapter-fs", "sysrunc-crun", True),
    ]
    rows = []
    try:
        for round_index in range(args.rounds):
            order = variants[round_index % len(variants):] + variants[:round_index % len(variants)]
            for runtime, mode, runtime_class, fs in order:
                name = f"sysrunc-perf-{runtime}-{mode}-218-{round_index}"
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
                            rows.append([round_index, runtime, mode, elapsed, info["metadata"]["uid"], status.get("phase")])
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
            writer.writerow(["round", "runtime", "mode", "create_to_ready_s", "uid", "phase"])
            writer.writerows(rows)


if __name__ == "__main__":
    main()
