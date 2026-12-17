#!/usr/bin/env python3
"""在同一节点读取真实 cgroup 计数，比较直连、adapter 空载与 FS 的 proc 读取。"""
import argparse
import csv
import json
import os
import shlex
import subprocess
import time

KUBECTL = []
AGENT = ""
PODS = {}


def run(*args):
    result = subprocess.run(args, text=True, capture_output=True)
    if result.returncode:
        raise RuntimeError(f"{args}: {result.stderr}")
    return result.stdout.strip()


def host(*args):
    return run(*KUBECTL, "exec", AGENT, "--", "nsenter", "-t", "1", "-m", "-p", "-r", "--", *args)


def pod_cgroup(pod):
    info = json.loads(run(*KUBECTL, "get", "pod", pod, "-o", "json"))
    cid = info["status"]["containerStatuses"][0]["containerID"].split("://", 1)[1]
    runtime = json.loads(host("k3s", "crictl", "inspect", cid))
    pid = runtime["info"]["pid"]
    line = host("cat", f"/proc/{pid}/cgroup")
    path = line.split("::", 1)[1]
    if not path.startswith("/kubepods.slice/") or "\n" in path:
        raise ValueError(f"unexpected cgroup: {path}")
    return "/sys/fs/cgroup" + path


def snapshot(paths):
    script = "\n".join(
        f"awk '$1 == \"usage_usec\" {{print $2}}' {shlex.quote(path + '/cpu.stat')}; "
        f"cat {shlex.quote(path + '/memory.current')}"
        for path in paths.values()
    )
    values = [int(value) for value in host("sh", "-c", script).splitlines()]
    if len(values) != len(paths) * 2:
        raise ValueError(f"unexpected snapshot: {values}")
    return {name: (values[2 * i], values[2 * i + 1]) for i, name in enumerate(paths)}


def seccomp_mode(pod, status_path):
    output = run(*KUBECTL, "exec", pod, "--", "grep", "^Seccomp:", status_path)
    fields = output.split()
    if len(fields) != 2 or fields[0] != "Seccomp:":
        raise ValueError(f"{pod} 的 {status_path} Seccomp 状态异常：{output}")
    return int(fields[1])


def effective_sysruncfs_mount(mountinfo, resource, device):
    visible_device = f"{os.major(device)}:{os.minor(device)}"
    for line in mountinfo.splitlines():
        if " - " not in line:
            continue
        mount, filesystem = line.split(" - ", 1)
        fields = mount.split()
        fs_fields = filesystem.split()
        if (len(fields) >= 5 and len(fs_fields) >= 2 and
                fields[2] == visible_device and fields[4] == resource and
                fs_fields[:2] == ["fuse", "sysruncfs"]):
            return True
    return False


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--kubeconfig", required=True)
    parser.add_argument("--namespace", default="default")
    parser.add_argument("--agent-pod", required=True)
    parser.add_argument("--direct-pod", required=True)
    parser.add_argument("--plain-pod")
    parser.add_argument("--fs-pod", required=True)
    parser.add_argument("--direct-runtime-class", required=True)
    parser.add_argument("--plain-runtime-class")
    parser.add_argument("--fs-runtime-class", required=True)
    parser.add_argument("--resource", choices=("/proc/cpuinfo", "/proc/meminfo"), required=True)
    parser.add_argument("--reads", type=int, default=1000)
    parser.add_argument("--idle-seconds", type=float, default=10)
    parser.add_argument("--output", required=True)
    args = parser.parse_args()
    if args.reads < 1 or args.idle_seconds <= 0:
        parser.error("--reads 和 --idle-seconds 必须大于零")
    if bool(args.plain_pod) != bool(args.plain_runtime_class):
        parser.error("--plain-pod 和 --plain-runtime-class 必须同时设置")

    global KUBECTL, AGENT, PODS
    KUBECTL = ["kubectl", "--kubeconfig", args.kubeconfig, "-n", args.namespace]
    AGENT = args.agent_pod
    PODS = {"direct": args.direct_pod}
    runtime_classes = {"direct": args.direct_runtime_class}
    if args.plain_pod:
        PODS["plain"] = args.plain_pod
        runtime_classes["plain"] = args.plain_runtime_class
    PODS["fs"] = args.fs_pod
    runtime_classes["fs"] = args.fs_runtime_class
    for mode, runtime_class in runtime_classes.items():
        pod = json.loads(run(*KUBECTL, "get", "pod", PODS[mode], "-o", "json"))
        if pod["spec"].get("runtimeClassName") != runtime_class:
            raise ValueError(f"{PODS[mode]} RuntimeClass 不符合预期")
        if pod["status"].get("phase") != "Running":
            raise ValueError(f"{PODS[mode]} 尚未运行")
        mountinfo = run(*KUBECTL, "exec", PODS[mode], "--", "cat", "/proc/self/mountinfo")
        device = int(run(*KUBECTL, "exec", PODS[mode], "--", "stat", "-c", "%d", args.resource))
        mounted = effective_sysruncfs_mount(mountinfo, args.resource, device)
        if mounted != (mode == "fs"):
            raise ValueError(f"{PODS[mode]} 的 {args.resource} 挂载不符合预期")

    service_cgroup = host("systemctl", "show", "sysrunc-fs.service", "-p", "ControlGroup", "--value")
    if not service_cgroup.startswith("/system.slice/"):
        raise ValueError(f"unexpected FS cgroup: {service_cgroup}")
    paths = {"daemon": "/sys/fs/cgroup" + service_cgroup}
    paths.update({mode: pod_cgroup(pod) for mode, pod in PODS.items()})
    security = {
        mode: {"exec": seccomp_mode(pod, "/proc/self/status"),
               "pid1": seccomp_mode(pod, "/proc/1/status")}
        for mode, pod in PODS.items()
    }
    print(json.dumps({"cgroups": paths, "seccomp": security}, ensure_ascii=False), flush=True)
    rows = []
    order = list(PODS)
    for sequence, mode in enumerate(("idle", *order, *reversed(order), "idle")):
        before = snapshot(paths)
        start = time.perf_counter()
        if mode == "idle":
            time.sleep(args.idle_seconds)
        else:
            script = f'i=0; while [ "$i" -lt {args.reads} ]; do cat {args.resource} >/dev/null; i=$((i+1)); done'
            run(*KUBECTL, "exec", PODS[mode], "--", "sh", "-ec", script)
        wall = time.perf_counter() - start
        after = snapshot(paths)
        row = {"sequence": sequence, "mode": mode, "resource": args.resource,
               "reads": 0 if mode == "idle" else args.reads, "wall_s": round(wall, 6),
               "exec_seccomp": "" if mode == "idle" else security[mode]["exec"],
               "pid1_seccomp": "" if mode == "idle" else security[mode]["pid1"]}
        for name in paths:
            row[name + "_cpu_ms"] = round((after[name][0] - before[name][0]) / 1000, 3)
            row[name + "_memory_before_kib"] = before[name][1] // 1024
            row[name + "_memory_after_kib"] = after[name][1] // 1024
        rows.append(row)
        print(json.dumps(row, ensure_ascii=False), flush=True)
    with open(args.output, "w", newline="") as output:
        writer = csv.DictWriter(output, fieldnames=rows[0].keys(), lineterminator="\n")
        writer.writeheader()
        writer.writerows(rows)


if __name__ == "__main__":
    main()
