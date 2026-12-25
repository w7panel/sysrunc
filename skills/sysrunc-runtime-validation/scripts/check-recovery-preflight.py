#!/usr/bin/env python3
"""在宿主 FS 故障测试前检查 checkpoint 与宿主 FUSE 挂载是否可恢复。"""

import argparse
import json
import os
import re
import sys
from pathlib import Path


def decode_mount_path(value):
    return re.sub(r"\\([0-7]{3})", lambda match: chr(int(match.group(1), 8)), value)


def read_mounts(path):
    mounts = {}
    with open(path, encoding="utf-8") as source:
        for line in source:
            fields, separator, trailer = line.partition(" - ")
            if not separator:
                raise ValueError("mountinfo 行缺少分隔符")
            left = fields.split()
            right = trailer.split()
            if len(left) < 5 or len(right) < 2:
                raise ValueError("mountinfo 行字段不完整")
            major, minor = (int(part) for part in left[2].split(":"))
            mountpoint = decode_mount_path(left[4])
            mounts.setdefault(mountpoint, []).append(
                (major << 20 | minor, right[0], right[1])
            )
    return mounts


def check(checkpoint, root, mounts):
    # Go 的空 slice 会写成 null；没有 FS 会话也是有效的 checkpoint。
    containers = checkpoint.get("Containers") or []
    known = {str(root / item["ID"]): item for item in containers}
    problems = []
    for path, values in mounts.items():
        if not path.startswith(str(root) + os.sep):
            continue
        if path not in known:
            problems.append(f"未入 checkpoint 的挂载: {path}")
            continue
        expected = set(known[path].get("Devices", []))
        for device, fs_type, source in values:
            if fs_type != "fuse" or source != "sysruncfs" or device not in expected:
                problems.append(f"checkpoint 挂载身份不匹配: {path}")
    for entry in root.iterdir():
        if str(entry) in known or str(entry) in mounts:
            continue
        if entry.is_symlink() or not entry.is_dir() or any(entry.iterdir()):
            problems.append(f"未入 checkpoint 的非空路径: {entry}")
    return len(containers), sum(path in known for path in mounts), problems


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--checkpoint", type=Path, default=Path("/dev/shm/sysrunc/fs-restart.json"))
    parser.add_argument("--root", type=Path, default=Path("/var/lib/sysruncfs"))
    parser.add_argument("--mountinfo", type=Path, default=Path("/proc/self/mountinfo"))
    args = parser.parse_args()
    try:
        checkpoint = json.loads(args.checkpoint.read_text())
        if checkpoint.get("Version") != 1:
            raise ValueError("checkpoint 版本不是 1")
        containers, mounted, problems = check(checkpoint, args.root, read_mounts(args.mountinfo))
        result = {"checkpoint_containers": containers, "known_mount_paths": mounted, "problems": problems}
        print(json.dumps(result, ensure_ascii=False))
        return 1 if problems else 0
    except (OSError, ValueError, KeyError, TypeError) as error:
        print(json.dumps({"error": str(error)}, ensure_ascii=False), file=sys.stderr)
        return 2


if __name__ == "__main__":
    sys.exit(main())
