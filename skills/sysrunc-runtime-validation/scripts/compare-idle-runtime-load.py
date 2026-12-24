#!/usr/bin/env python3
"""目标节点上按同一时间窗口比较三运行时、三模式 Pod 的空闲资源。"""

import argparse
import csv
import json
import os
import subprocess
import time


SNAPSHOT_CODE = """
import json, os, sys
paths = json.loads(sys.argv[1])
result = {}
for name, item in paths.items():
    cgroup = item['cgroup']
    cpu = next(int(line.split()[1]) for line in open(cgroup + '/cpu.stat') if line.startswith('usage_usec '))
    memory = int(open(cgroup + '/memory.current').read().strip())
    entry = {'cpu_usec': cpu, 'memory_bytes': memory}
    if 'shim_pid' in item:
        pid = item['shim_pid']
        stat = open('/proc/%d/stat' % pid).read().split()
        entry['shim_cpu_ticks'] = int(stat[13]) + int(stat[14])
        entry['shim_pss_kib'] = next(int(line.split()[1]) for line in open('/proc/%d/smaps_rollup' % pid) if line.startswith('Pss:'))
    result[name] = entry
print(json.dumps(result))
"""


def run(*args):
    result = subprocess.run(args, text=True, capture_output=True)
    if result.returncode:
        raise RuntimeError(f"{args}: {result.stderr}")
    return result.stdout.strip()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--kubeconfig", required=True)
    parser.add_argument("--namespace", default="default")
    parser.add_argument("--agent-pod", required=True)
    parser.add_argument("--idle-seconds", type=float, default=15)
    parser.add_argument("--rounds", type=int, default=4)
    parser.add_argument("--output", required=True)
    for runtime in ("runc", "crun", "youki"):
        parser.add_argument(f"--direct-{runtime}-class", default=f"{runtime}-direct-idle")
        parser.add_argument(f"--adapter-{runtime}-class", default=runtime)
    args = parser.parse_args()
    if args.idle_seconds <= 0 or args.rounds < 1:
        parser.error("--idle-seconds 和 --rounds 必须大于零")

    kubectl = ["kubectl", "--kubeconfig", args.kubeconfig, "-n", args.namespace]

    def host(*cmd):
        return run(*kubectl, "exec", args.agent_pod, "--", "nsenter", "-t", "1", "-m", "-p", "-r", "--", *cmd)

    runtimes = {
        runtime: (getattr(args, f"direct_{runtime}_class"), getattr(args, f"adapter_{runtime}_class"))
        for runtime in ("runc", "crun", "youki")
    }
    pods = json.loads(run(*kubectl, "get", "pods", "-l", "app=sysrunc-idle-matched", "-o", "json"))["items"]
    by_name = {pod["metadata"]["name"]: pod for pod in pods}
    sandboxes = json.loads(host("k3s", "crictl", "pods", "-o", "json"))["items"]
    handlers = json.loads(host("k3s", "crictl", "info"))["config"]["containerd"]["runtimes"]
    shims = host("ps", "-eo", "pid=,args=").splitlines()
    service_cgroup = host("systemctl", "show", "sysrunc-fs.service", "-p", "ControlGroup", "--value")
    paths = {"daemon": {"cgroup": "/sys/fs/cgroup" + service_cgroup}}
    identity = {}
    for runtime, (direct_class, adapter_class) in runtimes.items():
        for mode in ("direct", "plain", "fs"):
            name = f"sysrunc-idle-{runtime}-{mode}"
            pod = by_name[name]
            expected = direct_class if mode == "direct" else adapter_class
            if (pod["spec"].get("runtimeClassName") != expected or
                    "hostUsers" in pod["spec"] or
                    pod["status"].get("phase") != "Running" or
                    len(pod["status"].get("containerStatuses", [])) != 1 or
                    not all(status.get("ready") and status.get("restartCount") == 0
                            for status in pod["status"].get("containerStatuses", []))):
                raise ValueError(f"Pod 配置或状态不符：{name}")
            uid = pod["metadata"]["uid"]
            matches = [item for item in sandboxes if item["metadata"].get("uid") == uid and
                       item.get("state") == "SANDBOX_READY"]
            if len(matches) != 1 or matches[0].get("runtimeHandler") != expected:
                raise ValueError(f"当前 sandbox handler 不符：{name}: {matches}")
            sandbox = matches[0]["id"]
            shim = [int(line.split(None, 1)[0]) for line in shims if f" -id {sandbox} " in line]
            if len(shim) != 1:
                raise ValueError(f"shim PID 不唯一：{name}: {shim}")
            cid = pod["status"]["containerStatuses"][0]["containerID"].split("://", 1)[1]
            process = json.loads(host("k3s", "crictl", "inspect", cid))["info"]["pid"]
            cgroup = host("cat", f"/proc/{process}/cgroup").split("::", 1)[1]
            if not cgroup.startswith("/kubepods.slice/") or "\n" in cgroup:
                raise ValueError(f"cgroup 异常：{name}: {cgroup}")
            parent = os.path.dirname(cgroup)
            mountinfo = run(*kubectl, "exec", name, "--", "cat", "/proc/self/mountinfo")
            device = int(run(*kubectl, "exec", name, "--", "stat", "-c", "%d", "/proc/cpuinfo"))
            major_minor = f"{os.major(device)}:{os.minor(device)}"
            mounted = any((fields := line.split(" - ")) and len(fields) == 2 and
                          len(fields[0].split()) >= 5 and fields[0].split()[2] == major_minor and
                          fields[0].split()[4] == "/proc/cpuinfo" and
                          fields[1].split()[:2] == ["fuse", "sysruncfs"]
                          for line in mountinfo.splitlines())
            if mounted != (mode == "fs"):
                raise ValueError(f"有效 FUSE 挂载不符：{name}")
            run(*kubectl, "exec", name, "--", "cat", "/proc/cpuinfo")
            paths[name] = {"cgroup": "/sys/fs/cgroup" + parent, "shim_pid": shim[0]}
            runtime_config = handlers[expected]
            identity[name] = {
                "runtime": runtime, "mode": mode, "uid": uid, "sandbox": sandbox,
                "container_id": cid,
                "handler": expected, "binary": runtime_config["options"]["BinaryName"],
                "snapshotter": runtime_config.get("snapshotter"), "shim_pid": shim[0],
                "effective_fuse": mounted,
                "pid1_seccomp": run(*kubectl, "exec", name, "--", "grep", "^Seccomp:", "/proc/1/status").split()[-1],
                "exec_seccomp": run(*kubectl, "exec", name, "--", "grep", "^Seccomp:", "/proc/self/status").split()[-1],
            }
    print(json.dumps(identity, ensure_ascii=False), flush=True)

    rows = []
    for window in range(1, args.rounds + 1):
        before = json.loads(host("python3", "-c", SNAPSHOT_CODE, json.dumps(paths)))
        start = time.monotonic()
        time.sleep(args.idle_seconds)
        after = json.loads(host("python3", "-c", SNAPSHOT_CODE, json.dumps(paths)))
        elapsed = time.monotonic() - start
        daemon_cpu_ms = (after["daemon"]["cpu_usec"] - before["daemon"]["cpu_usec"]) / 1000
        for name, info in identity.items():
            first, last = before[name], after[name]
            row = {
                "window": window, "wall_s": round(elapsed, 3), "pod": name,
                "runtime": info["runtime"], "mode": info["mode"], "uid": info["uid"],
                "handler": info["handler"], "binary": info["binary"],
                "snapshotter": info["snapshotter"], "effective_fuse": info["effective_fuse"],
                "pid1_seccomp": info["pid1_seccomp"], "exec_seccomp": info["exec_seccomp"],
                "pod_cpu_ms": round((last["cpu_usec"] - first["cpu_usec"]) / 1000, 3),
                "pod_memory_before_kib": first["memory_bytes"] // 1024,
                "pod_memory_after_kib": last["memory_bytes"] // 1024,
                "shim_cpu_ms": round((last["shim_cpu_ticks"] - first["shim_cpu_ticks"]) * 1000 / os.sysconf("SC_CLK_TCK"), 3),
                "shim_pss_before_kib": first["shim_pss_kib"],
                "shim_pss_after_kib": last["shim_pss_kib"],
                "shared_fs_cpu_ms": round(daemon_cpu_ms, 3),
                "shared_fs_memory_before_kib": before["daemon"]["memory_bytes"] // 1024,
                "shared_fs_memory_after_kib": after["daemon"]["memory_bytes"] // 1024,
            }
            rows.append(row)
        print(json.dumps({"window": window, "wall_s": round(elapsed, 3),
                          "shared_fs_cpu_ms": round(daemon_cpu_ms, 3)}, ensure_ascii=False), flush=True)

    final_pods = json.loads(run(*kubectl, "get", "pods", "-l", "app=sysrunc-idle-matched", "-o", "json"))["items"]
    final_by_name = {pod["metadata"]["name"]: pod for pod in final_pods}
    for name, info in identity.items():
        pod = final_by_name.get(name)
        if (pod is None or pod["metadata"]["uid"] != info["uid"] or
                pod["status"].get("phase") != "Running" or
                len(pod["status"].get("containerStatuses", [])) != 1 or
                not pod["status"]["containerStatuses"][0].get("ready") or
                pod["status"]["containerStatuses"][0].get("restartCount") != 0 or
                not pod["status"]["containerStatuses"][0].get("containerID", "").endswith(info["container_id"])):
            raise ValueError(f"采样结束时 Pod 身份或运行状态变化：{name}")

    with open(args.output, "w", newline="") as output:
        writer = csv.DictWriter(output, fieldnames=rows[0].keys(), lineterminator="\n")
        writer.writeheader()
        writer.writerows(rows)


if __name__ == "__main__":
    main()
