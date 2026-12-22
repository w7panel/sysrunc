#!/usr/bin/env python3
"""比较同节点、同负载的重构前后 OCI 启动数据。"""

import argparse
import csv
import math
import statistics
import sys
from collections import defaultdict


def load(path):
    groups = defaultdict(lambda: defaultdict(list))
    with open(path, newline="", encoding="utf-8") as source:
        for row in csv.DictReader(source):
            if row["pass"] not in ("measure", "rss"):
                continue
            key = (row["runtime"], row["mode"])
            groups[key][row["pass"]].append(row)
    return groups


def percentile(values, percent):
    ordered = sorted(values)
    return ordered[math.ceil(len(ordered) * percent) - 1]


def metrics(rows):
    measured = rows["measure"]
    rss = rows["rss"]
    if len(measured) < 100 or len(rss) < 100:
        raise ValueError("P99 验收要求每阶段至少 100 轮")
    return {
        "wall_p99_ms": percentile([float(row["wall_ms"]) for row in measured], 0.99),
        "cpu_median_ms": statistics.median(float(row["cpu_ms"]) for row in measured),
        "rss_p95_kib": percentile([int(row["rss_kib"]) for row in rss], 0.95),
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("baseline")
    parser.add_argument("candidate")
    args = parser.parse_args()
    baseline, candidate = load(args.baseline), load(args.candidate)
    if not baseline or baseline.keys() != candidate.keys():
        parser.error("基线和候选版本必须包含相同的运行时与模式")
    failed = False
    for key in sorted(baseline):
        old, new = metrics(baseline[key]), metrics(candidate[key])
        limits = {
            "wall_p99_ms": old["wall_p99_ms"] * 1.25 + 10,
            "cpu_median_ms": old["cpu_median_ms"] * 1.20,
            "rss_p95_kib": old["rss_p95_kib"] * 1.20 + 4096,
        }
        for name in old:
            passed = new[name] <= limits[name]
            failed |= not passed
            print(f"{key[0]}/{key[1]} {name}: baseline={old[name]:.2f} candidate={new[name]:.2f} limit={limits[name]:.2f} {'PASS' if passed else 'FAIL'}")
    return 1 if failed else 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except (KeyError, TypeError, ValueError, OSError) as error:
        print(f"性能数据无效: {error}", file=sys.stderr)
        sys.exit(2)
