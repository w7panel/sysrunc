#!/usr/bin/env python3
"""Verify a live kubectl exec TTY resize reaches one container."""

import argparse
import fcntl
import os
import pty
import select
import signal
import struct
import subprocess
import sys
import termios
import time


def set_size(fd: int, rows: int, columns: int) -> None:
    fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", rows, columns, 0, 0))


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--kubeconfig", required=True)
    parser.add_argument("--namespace", default="default")
    parser.add_argument("--pod", required=True)
    parser.add_argument("--container", required=True)
    args = parser.parse_args()

    initial = b"24 80"
    resized = b"40 100"
    master, slave = pty.openpty()
    set_size(slave, 24, 80)
    command = [
        "kubectl", "--kubeconfig", args.kubeconfig, "exec", "-it",
        "-n", args.namespace, args.pod, "-c", args.container,
        "--", "/bin/sh", "-c", "stty size; sleep 4; stty size",
    ]
    process = subprocess.Popen(command, stdin=slave, stdout=slave, stderr=slave)
    os.close(slave)
    output = bytearray()
    sent_resize = False
    deadline = time.monotonic() + 15
    try:
        while time.monotonic() < deadline:
            readable, _, _ = select.select([master], [], [], 0.2)
            if readable:
                try:
                    chunk = os.read(master, 4096)
                except OSError:
                    break
                if not chunk:
                    break
                output.extend(chunk)
                if initial in output and not sent_resize:
                    set_size(master, 40, 100)
                    os.kill(process.pid, signal.SIGWINCH)
                    sent_resize = True
            if process.poll() is not None and not readable:
                break
        if process.poll() is None:
            process.kill()
        process.wait()
    finally:
        os.close(master)

    result = output.decode(errors="replace").strip()
    print(f"pod={args.pod} exit={process.returncode} resize_sent={sent_resize} output={result!r}")
    return 0 if process.returncode == 0 and sent_resize and initial in output and resized in output else 1


if __name__ == "__main__":
    sys.exit(main())
