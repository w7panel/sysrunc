import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path


SCRIPT = Path(__file__).with_name("check-recovery-preflight.py")


class RecoveryPreflightTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name) / "root"
        self.root.mkdir()
        (self.root / "known").mkdir()
        self.checkpoint = Path(self.temp.name) / "checkpoint.json"
        self.checkpoint.write_text(
            json.dumps({"Version": 1, "Containers": [{"ID": "known", "Devices": [1]}]})
        )
        self.mountinfo = Path(self.temp.name) / "mountinfo"
        self.mountinfo.write_text(f"1 0 0:1 / {self.root}/known rw - fuse sysruncfs rw\n")
        self.proc = Path(self.temp.name) / "proc"
        self.proc.mkdir()

    def run_check(self, *extra):
        result = subprocess.run(
            [sys.executable, str(SCRIPT), "--checkpoint", str(self.checkpoint),
             "--root", str(self.root), "--mountinfo", str(self.mountinfo),
             "--proc-root", str(self.proc), *extra],
            text=True, capture_output=True,
        )
        return result.returncode, json.loads(result.stdout or result.stderr)

    def test_clean_checkpoint(self):
        code, result = self.run_check()
        self.assertEqual(code, 0)
        self.assertEqual(result["known_mount_paths"], 1)
        self.assertEqual(result["problems"], [])

    def test_unknown_mount_blocks_test(self):
        (self.root / "unknown").mkdir()
        with self.mountinfo.open("a") as output:
            output.write(f"2 0 0:2 / {self.root}/unknown rw - fuse sysruncfs rw\n")
        code, result = self.run_check()
        self.assertEqual(code, 1)
        self.assertIn("未入 checkpoint 的挂载", result["problems"][0])

    def test_unknown_data_blocks_test(self):
        unknown = self.root / "unknown"
        unknown.mkdir()
        (unknown / "data").write_text("keep")
        code, result = self.run_check()
        self.assertEqual(code, 1)
        self.assertIn("未入 checkpoint 的非空路径", result["problems"][0])
        self.assertEqual((unknown / "data").read_text(), "keep")

    def test_known_mount_device_mismatch_blocks_test(self):
        self.mountinfo.write_text(f"1 0 0:2 / {self.root}/known rw - fuse sysruncfs rw\n")
        code, result = self.run_check()
        self.assertEqual(code, 1)
        self.assertIn("checkpoint 挂载身份不匹配", result["problems"][0])

    def add_process(self, pid, device):
        process = self.proc / str(pid)
        (process / "ns").mkdir(parents=True)
        (process / "ns/mnt").symlink_to(f"mnt:[{pid}]")
        (process / "mountinfo").write_text(
            f"1 0 0:{device} /proc/cpuinfo /proc/cpuinfo ro - fuse sysruncfs rw\n")
        return process

    def test_only_container_namespace_has_unknown_mount(self):
        self.add_process(101, 2)
        code, result = self.run_check()
        self.assertEqual(code, 1)
        self.assertEqual(result["known_mount_paths"], 1)
        self.assertIn("未入 checkpoint 的 FUSE 设备", result["problems"][0])

    def test_known_container_namespace(self):
        self.add_process(101, 1)
        code, result = self.run_check()
        self.assertEqual(code, 0)
        self.assertEqual(result["mount_namespaces"], 1)

    def test_independent_fs_checkpoint_preserves_unknown_mount_checks(self):
        self.add_process(101, 2)
        extra = Path(self.temp.name) / "inner.json"
        extra.write_text(json.dumps({"Version": 1, "ViewOnly": True,
                                     "Containers": [{"ID": "inner", "Devices": [2]}]}))
        code, result = self.run_check("--additional-checkpoint", str(extra))
        self.assertEqual(code, 0)
        self.add_process(102, 3)
        code, result = self.run_check("--additional-checkpoint", str(extra))
        self.assertEqual(code, 1)
        self.assertEqual(len(result["problems"]), 1)
        self.assertIn("设备: 3", result["problems"][0])

    def test_unreadable_live_mountinfo_blocks_test(self):
        process = self.add_process(101, 1)
        (process / "mountinfo").unlink()
        (process / "mountinfo").mkdir()
        code, result = self.run_check()
        self.assertEqual(code, 1)
        self.assertIn("无法读取活进程", result["problems"][0])


if __name__ == "__main__":
    unittest.main()
