#!/usr/bin/env python3
"""检查 checkpoint、宿主挂载及活进程命名空间，禁止遗漏存活 FUSE 会话后重启。"""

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


def check_process_mounts(checkpoint, proc_root, additional=()):
    known = {device for saved in (checkpoint, *additional)
             for item in saved.get("Containers") or []
             for device in item.get("Devices", [])}
    seen, unknown, problems = set(), set(), []
    for process in proc_root.iterdir():
        if not process.name.isdigit():
            continue
        try:
            namespace = os.readlink(process / "ns/mnt")
            if namespace in seen:
                continue
            mounts = read_mounts(process / "mountinfo")
            if os.readlink(process / "ns/mnt") != namespace:
                problems.append(f"检查期间进程 {process.name} 的 mount namespace 改变，请重新检查")
                continue
            seen.add(namespace)
        except (FileNotFoundError, ProcessLookupError):
            continue
        except (OSError, ValueError) as error:
            if process.exists():
                problems.append(f"无法读取活进程 {process.name} mountinfo: {error}")
            continue
        for values in mounts.values():
            for device, fs_type, source in values:
                if (fs_type in ("fuse", "fuse.sysruncfs") and source == "sysruncfs"
                        and device not in known and (namespace, device) not in unknown):
                    unknown.add((namespace, device))
                    problems.append(f"活进程 {process.name} 的 {namespace} 存在未入 checkpoint 的 FUSE 设备: {device}")
    return len(seen), problems


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--checkpoint", type=Path, default=Path("/dev/shm/sysrunc/fs-restart.json"))
    parser.add_argument("--root", type=Path, default=Path("/var/lib/sysruncfs"))
    parser.add_argument("--mountinfo", type=Path, default=Path("/proc/self/mountinfo"))
    parser.add_argument("--proc-root", type=Path, default=Path("/proc"))
    parser.add_argument("--additional-checkpoint", type=Path, action="append", default=[],
                        help="其他层独立 FS 的实际 checkpoint；用于识别其挂载，不替代目标层检查")
    args = parser.parse_args()
    try:
        checkpoint = json.loads(args.checkpoint.read_text())
        if checkpoint.get("Version") != 1:
            raise ValueError("checkpoint 版本不是 1")
        containers, mounted, problems = check(checkpoint, args.root, read_mounts(args.mountinfo))
        additional = [json.loads(path.read_text()) for path in args.additional_checkpoint]
        if any(saved.get("Version") != 1 for saved in additional):
            raise ValueError("附加 checkpoint 版本不是 1")
        namespaces, process_problems = check_process_mounts(checkpoint, args.proc_root, additional)
        problems.extend(process_problems)
        result = {"checkpoint_containers": containers, "known_mount_paths": mounted,
                  "mount_namespaces": namespaces, "problems": problems}
        print(json.dumps(result, ensure_ascii=False))
        return 1 if problems else 0
    except (OSError, ValueError, KeyError, TypeError) as error:
        print(json.dumps({"error": str(error)}, ensure_ascii=False), file=sys.stderr)
        return 2


if __name__ == "__main__":
    sys.exit(main())
