#!/usr/bin/env python3
"""在宿主上比较上游 OCI 运行时直连与 Sysrunc adapter 的单次启动开销。"""
import argparse
import csv
import json
import os
import resource
import shutil
import subprocess
import time
from pathlib import Path


def invoke(argv, env):
    start = time.perf_counter_ns()
    pid = os.fork()
    if pid == 0:
        os.execve(argv[0], argv, env)
    _, status, usage = os.wait4(pid, 0)
    wall_ms = (time.perf_counter_ns() - start) / 1e6
    if os.waitstatus_to_exitcode(status):
        raise RuntimeError(f"{argv} exit={os.waitstatus_to_exitcode(status)}")
    return wall_ms, (usage.ru_utime + usage.ru_stime) * 1000


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--rootfs", required=True)
    ap.add_argument("--workdir", required=True)
    ap.add_argument("--output", required=True)
    ap.add_argument("--rounds", type=int, default=30)
    ap.add_argument("--warmup", type=int, default=3)
    ap.add_argument("--youki", required=True)
    ap.add_argument("--adapter", default="/usr/bin/sysrunc-oci-runtime")
    ap.add_argument("--modes", default="direct,adapter-plain")
    ap.add_argument("--runtimes", default="runc,crun,youki")
    args = ap.parse_args()
    adapter = Path(args.adapter)
    if not adapter.is_absolute() or not adapter.is_file() or not os.access(adapter, os.X_OK):
        ap.error("--adapter 必须是可执行文件的绝对路径")
    work = Path(args.workdir)
    work.mkdir(parents=True, exist_ok=False)
    bundle = work / "bundle"
    bundle.mkdir()
    subprocess.run(["/usr/bin/sysrunc", "spec", "--bundle", str(bundle)], check=True)
    spec = json.loads((bundle / "config.json").read_text())
    spec["root"] = {"path": args.rootfs, "readonly": False}
    spec["process"]["args"] = ["/bin/true"]
    spec["process"]["terminal"] = False
    spec["hostname"] = "sysrunc-perf"
    spec.pop("annotations", None)
    original = json.dumps(spec, separators=(",", ":"))
    state = work / "state"
    state.mkdir()
    runtimes = {"runc": "/usr/bin/sysrunc", "crun": "/usr/local/bin/crun-1.30.1", "youki": args.youki}
    modes = args.modes.split(",")
    if any(mode not in ("direct", "adapter-plain", "adapter-fs") for mode in modes):
        raise ValueError("invalid --modes")
    selected = args.runtimes.split(",")
    if any(name not in runtimes for name in selected):
        raise ValueError("invalid --runtimes")
    variants = [(name, mode) for name in selected for mode in modes]
    rows = []
    try:
        for pass_name, rounds in (("warmup", args.warmup), ("measure", args.rounds), ("rss", args.rounds)):
            for index in range(rounds):
                for name, mode in variants[index % len(variants):] + variants[:index % len(variants)]:
                    current = json.loads(original)
                    if mode == "adapter-fs":
                        current["annotations"] = {"sysrunc.io/fs": "true"}
                    (bundle / "config.json").write_text(json.dumps(current))
                    container_id = f"sysrunc-perf-{name}-{mode}-{pass_name}-{index}"
                    binary = runtimes[name] if mode == "direct" else str(adapter)
                    env = os.environ.copy()
                    env["SYSRUNC_OCI_RUNTIME"] = runtimes[name]
                    argv = [binary, "--root", str(state), "run", "--bundle", str(bundle), container_id]
                    try:
                        if pass_name == "rss":
                            stamp = work / "time.txt"
                            subprocess.run(["/usr/bin/time", "-f", "%e %U %S %M", "-o", str(stamp), *argv], env=env, check=True)
                            wall, user, system, rss = stamp.read_text().strip().split()
                            row = [pass_name, index, name, mode, float(wall) * 1000, (float(user) + float(system)) * 1000, int(rss)]
                        else:
                            wall, cpu = invoke(argv, env)
                            row = [pass_name, index, name, mode, wall, cpu, ""]
                        if pass_name != "warmup":
                            rows.append(row)
                    finally:
                        subprocess.run([binary, "--root", str(state), "delete", "--force", container_id], env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
                print(f"{pass_name} {index + 1}/{rounds}", flush=True)
    finally:
        with open(args.output, "w", newline="") as output:
            writer = csv.writer(output)
            writer.writerow(["pass", "round", "runtime", "mode", "wall_ms", "cpu_ms", "rss_kib"])
            writer.writerows(rows)
        shutil.rmtree(work)


if __name__ == "__main__":
    main()
