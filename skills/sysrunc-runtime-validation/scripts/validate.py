#!/usr/bin/env python3
"""Run scoped Sysrunc runtime acceptance cases from an explicit JSON config."""

import argparse
from concurrent.futures import ThreadPoolExecutor
import json
import shlex
import subprocess
import sys
import time
import uuid
from pathlib import Path


def run(argv, *, input_text=None, check=True):
    result = subprocess.run(argv, input=input_text, text=True, capture_output=True)
    if check and result.returncode:
        raise RuntimeError(f"{' '.join(argv)}: {result.stderr.strip() or result.stdout.strip()}")
    return result


def words(value):
    return shlex.split(value) if isinstance(value, str) else value


def decode_objects(output):
    decoder = json.JSONDecoder()
    items = []
    while output.strip():
        output = output.lstrip()
        item, end = decoder.raw_decode(output)
        items.extend(item.get("items", [item]))
        output = output[end:]
    return items


class Case:
    def __init__(self, common, data):
        self.data = data
        self.name = data["name"]
        self.namespace = data.get("namespace", common.get("namespace", "default"))
        self.pod = data["pod"]
        self.container = data["container"]
        self.kubeconfig = data.get("kubeconfig") or common["kubeconfig"]
        self.cri = words(data.get("cri_command", common.get("cri_command", [])))
        self.node = words(data.get("node_command", common.get("node_command", [])))
        self.stability = int(data.get("stability_seconds", common.get("stability_seconds", 30)))
        if self.stability < 30:
            raise ValueError(f"{self.name}: stability_seconds must be at least 30")

    def k(self, *args, input_text=None):
        return run(["kubectl", "--kubeconfig", self.kubeconfig, "-n", self.namespace, *args], input_text=input_text).stdout

    def get_pod(self):
        return json.loads(self.k("get", "pod", self.pod, "-o", "json"))

    def exists(self):
        return run(["kubectl", "--kubeconfig", self.kubeconfig, "-n", self.namespace,
                    "get", "pod", self.pod, "-o", "name"], check=False).returncode == 0

    def manifest_pod(self):
        path = self.data.get("manifest")
        if not path:
            raise ValueError(f"{self.name}: manifest required")
        items = decode_objects(run(["kubectl", "create", "--dry-run=client", "-f", path,
                                    "-o", "json"]).stdout)
        pods = [item for item in items if item.get("kind") == "Pod"]
        if len(pods) != 1 or pods[0]["metadata"]["name"] != self.pod:
            raise ValueError(f"{self.name}: manifest must contain exactly the named Pod")
        pod = pods[0]
        if pod["metadata"].get("namespace", "default") != self.namespace:
            raise ValueError(f"{self.name}: manifest Pod namespace mismatch")
        if self.container not in [x["name"] for x in pod["spec"]["containers"]]:
            raise ValueError(f"{self.name}: container not found in manifest")
        pvc_names = {v["persistentVolumeClaim"]["claimName"] for v in pod["spec"].get("volumes", [])
                     if "persistentVolumeClaim" in v}
        for claim in pvc_names:
            self.k("get", "pvc", claim, "-o", "name")
        return pod

    def wait_ready(self):
        self.k("wait", f"pod/{self.pod}", "--for=condition=Ready", "--timeout=180s")

    def status(self):
        pod = self.get_pod()
        if not any(x.get("type") == "Ready" and x.get("status") == "True"
                   for x in pod.get("status", {}).get("conditions", [])):
            raise RuntimeError("Pod is not Ready")
        if "expected_host_users" in self.data and pod["spec"].get("hostUsers") != self.data["expected_host_users"]:
            raise RuntimeError("Pod hostUsers does not match expected value")
        containers = {x["name"]: x for x in pod["spec"]["containers"]}
        if self.data.get("expected_image") and containers[self.container]["image"] != self.data["expected_image"]:
            raise RuntimeError("application image does not match expected value")
        statuses = {x["name"]: x for x in pod.get("status", {}).get("containerStatuses", [])}
        app = statuses.get(self.container, {})
        if not app.get("ready") or "running" not in app.get("state", {}):
            raise RuntimeError("application container is not running and Ready")
        return pod, (pod["metadata"]["uid"], app["restartCount"], app["state"]["running"]["startedAt"])

    def exec(self, script):
        return self.k("exec", self.pod, "-c", self.container, "--", "sh", "-ec", script).strip()

    def cri_identity(self, uid):
        if not self.cri:
            raise ValueError(f"{self.name}: cri_command required to prove current sandbox")
        pods = json.loads(run([*self.cri, "pods", "-o", "json"]).stdout).get("items", [])
        matches = [p for p in pods if p.get("metadata", {}).get("uid") == uid and
                   p.get("metadata", {}).get("name") == self.pod and
                   p.get("metadata", {}).get("namespace") == self.namespace and
                   p.get("state") == "SANDBOX_READY"]
        if len(matches) != 1:
            raise RuntimeError(f"expected one Ready CRI sandbox for Pod UID {uid}; found {len(matches)}")
        sandbox = matches[0]
        handler = sandbox.get("runtimeHandler", "")
        expected = self.data.get("expected_handler", "")
        if handler != expected:
            raise RuntimeError(f"CRI runtimeHandler={handler!r}, expected={expected!r}")
        detail = json.loads(run([*self.cri, "inspectp", sandbox["id"]]).stdout)
        info = detail.get("info", {})
        binary = info.get("runtimeOptions", {}).get("binary_name", "")
        snapshotter = info.get("snapshotter", "")
        if self.data.get("expected_binary") and binary != self.data["expected_binary"]:
            raise RuntimeError(f"CRI binary_name={binary!r}, expected={self.data['expected_binary']!r}")
        if self.data.get("expected_snapshotter") and snapshotter != self.data["expected_snapshotter"]:
            raise RuntimeError(f"CRI snapshotter={snapshotter!r}, expected={self.data['expected_snapshotter']!r}")
        if not binary:
            raise RuntimeError("CRI inspectp did not report runtimeOptions.binary_name")
        identity = {"handler": handler, "binary": binary, "snapshotter": snapshotter}
        if self.node:
            # The selected runtime is read from the wrapper's adjacent file on the same node.
            selected = run([*self.node, "cat", binary + ".runtime"]).stdout.strip()
            if not selected.startswith("/"):
                raise RuntimeError(f"invalid selected upstream runtime: {selected!r}")
            if self.data.get("expected_upstream") and selected != self.data["expected_upstream"]:
                raise RuntimeError(f"selected upstream={selected!r}, expected={self.data['expected_upstream']!r}")
            hashes = run([*self.node, "sha256sum", binary, selected]).stdout.splitlines()
            if len(hashes) != 2:
                raise RuntimeError("runtime hash collection failed")
            identity.update(upstream=selected, adapter_sha256=hashes[0].split()[0],
                            upstream_sha256=hashes[1].split()[0])
            for field in ("adapter_sha256", "upstream_sha256"):
                if self.data.get("expected_" + field) and identity[field] != self.data["expected_" + field]:
                    raise RuntimeError(f"{field}={identity[field]}, expected={self.data['expected_' + field]}")
        return identity

    def workload(self):
        fs = self.data.get("fs", True)
        script = "test -r /proc/cpuinfo; cat /proc/cpuinfo >/dev/null\n"
        if fs:
            script += "grep -q sysruncfs /proc/self/mountinfo; cat /proc/sys/kernel/hostname >/dev/null\n"
            script += "grep -q '^Seccomp:[[:space:]]*2$' /proc/self/status\n"
        if self.data.get("systemd", True):
            script += """test "$(cat /proc/1/comm)" = systemd
test "$(stat -f -c %T /sys/fs/cgroup)" = cgroup2fs
test -w /sys/fs/cgroup/init.scope/cgroup.procs
test "$(systemctl is-active basic.target)" = active
test "$(systemctl is-active multi-user.target)" = active
test "$(systemctl is-active systemd-journald)" = active
test "$(systemctl is-system-running)" = running
test -z "$(systemctl --failed --no-legend --plain)"
"""
        if self.data.get("docker_child"):
            child = shlex.quote(self.data["docker_child"])
            port = int(self.data["docker_port"])
            script += "pidof dockerd; docker version --format '{{.Server.Version}}'; "
            if self.data.get("systemd", True):
                script += "test \"$(systemctl is-active docker)\" = active; "
            script += f"docker info --format '{{{{.DockerRootDir}}}} {{{{.Driver}}}}'; " \
                      f"test \"$(docker inspect -f '{{{{.State.Running}}}}' {child})\" = true; " \
                      f"curl -fsS --max-time 10 http://127.0.0.1:{port}/ >/dev/null\n"
        self.exec(script)

    def check(self, stable, boot_wait=False):
        if boot_wait:
            self.wait_ready()
        deadline = time.monotonic() + 120
        while True:
            _, stamp = self.status()
            try:
                self.workload()
                break
            except RuntimeError:
                if not boot_wait or time.monotonic() >= deadline:
                    raise
                time.sleep(2)
        identity = self.cri_identity(stamp[0])
        if stable:
            time.sleep(self.stability)
            _, after = self.status()
            if after != stamp:
                raise RuntimeError(f"Pod UID/restarts/start changed: {stamp} -> {after}")
            self.workload()
            after_identity = self.cri_identity(stamp[0])
            if after_identity != identity:
                raise RuntimeError("CRI/runtime identity changed during stability window")
        return {"uid": stamp[0], "restarts": stamp[1], "started_at": stamp[2], **identity}

    def create(self, manifest_pod):
        self.k("create", "-f", "-", input_text=json.dumps(manifest_pod))

    def start_child(self):
        child = self.data.get("docker_child")
        if not child:
            return
        deadline = time.monotonic() + 120
        while True:
            try:
                self.k("exec", self.pod, "-c", self.container, "--", "docker", "start", child)
                return
            except RuntimeError:
                if time.monotonic() >= deadline:
                    raise
                time.sleep(2)

    def fresh(self):
        pod = self.manifest_pod()
        if self.exists():
            raise RuntimeError(f"{self.name}: Pod already exists; fresh requires a new named Pod")
        self.create(pod)
        self.wait_ready()
        self.start_child()
        return self.check(stable=True, boot_wait=True)

    def persistence(self):
        manifest = self.manifest_pod()
        if not self.exists():
            raise RuntimeError(f"{self.name}: existing named Pod required for persistence")
        claim_names = {v["persistentVolumeClaim"]["claimName"] for v in manifest["spec"].get("volumes", [])
                       if "persistentVolumeClaim" in v}
        if not claim_names:
            raise ValueError(f"{self.name}: persistence requires an explicit PVC")
        current = self.get_pod()
        current_claims = {v["persistentVolumeClaim"]["claimName"] for v in current["spec"].get("volumes", [])
                          if "persistentVolumeClaim" in v}
        if not claim_names.issubset(current_claims):
            raise ValueError(f"{self.name}: current Pod does not use manifest PVCs")
        layers = json.loads(current["metadata"].get("annotations", {}).get("sysrunc.io/rootfs-rw-layer", "[]"))
        volume_names = {v["name"] for v in manifest["spec"].get("volumes", [])
                        if v.get("persistentVolumeClaim", {}).get("claimName") in claim_names}
        if not any(layer.get("name") == self.container and layer.get("volumeName") in volume_names
                   for layer in layers):
            raise ValueError(f"{self.name}: no rootfs layer for app container and manifest PVC")
        path = self.data.get("marker_path")
        if not path or not path.startswith("/root/") or "'" in path:
            raise ValueError(f"{self.name}: marker_path must be an absolute /root/ path without quotes")
        old = self.check(stable=False)
        token = str(uuid.uuid4())
        self.exec(f"printf '%s' '{token}' > '{path}'")
        self.k("delete", "pod", self.pod, "--wait=true", "--timeout=180s")
        self.create(manifest)
        self.wait_ready()
        self.start_child()
        new = self.check(stable=True, boot_wait=True)
        if new["uid"] == old["uid"]:
            raise RuntimeError("Pod UID did not change after recreation")
        found = self.exec(f"cat '{path}'")
        if found != token:
            raise RuntimeError("persistent marker did not survive Pod recreation")
        new["previous_uid"] = old["uid"]
        new["marker"] = path
        return new

    def diagnostics(self):
        if self.exists():
            result = run(["kubectl", "--kubeconfig", self.kubeconfig, "-n", self.namespace,
                          "describe", "pod", self.pod], check=False)
            return result.stdout[-8000:]
        return ""


def execute_case(args, config, name):
    case = Case(config, config["case_map"][name])
    try:
        if args.profile == "smoke":
            result = case.check(stable=False)
        elif args.profile == "fresh":
            result = case.fresh()
        elif args.profile == "persistence":
            result = case.persistence()
        else:
            fresh_result = case.fresh()
            result = case.persistence() if case.data.get("marker_path") else fresh_result
        return {"case": name, "profile": args.profile, "status": "pass", **result}, ""
    except (RuntimeError, ValueError, KeyError) as exc:
        return {"case": name, "profile": args.profile, "status": "fail", "error": str(exc)}, case.diagnostics()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("profile", choices=["smoke", "fresh", "persistence", "full"])
    parser.add_argument("--config", required=True, type=Path)
    parser.add_argument("--case", action="append", dest="selected", help="case name; repeatable")
    parser.add_argument("--allow-recreate", action="store_true",
                        help="required for persistence or full; deletes only named test Pods, never PVCs")
    parser.add_argument("--jobs", type=int, default=1, help="independent cases to run in parallel (default: 1)")
    args = parser.parse_args()
    config = json.loads(args.config.read_text())
    all_cases = {item["name"]: item for item in config["cases"]}
    names = args.selected or (list(all_cases) if args.profile == "full" else [])
    if not names or any(name not in all_cases for name in names):
        parser.error("select valid --case names; full defaults to every configured case")
    if args.profile in ("persistence", "full") and not args.allow_recreate:
        parser.error("persistence and full require --allow-recreate")
    if args.jobs < 1:
        parser.error("--jobs must be positive")
    if len({(all_cases[name].get("namespace", config.get("namespace", "default")), all_cases[name]["pod"])
            for name in names}) != len(names):
        parser.error("selected cases must have distinct namespace/Pod pairs")
    if args.jobs > 1 and args.profile != "smoke":
        used_claims = set()
        for name in names:
            case = Case(config, all_cases[name])
            pod = case.manifest_pod()
            claims = {(case.namespace, v["persistentVolumeClaim"]["claimName"])
                      for v in pod["spec"].get("volumes", []) if "persistentVolumeClaim" in v}
            overlap = used_claims.intersection(claims)
            if overlap:
                parser.error(f"parallel cases share PVCs: {sorted(overlap)}")
            used_claims.update(claims)
    config["case_map"] = all_cases
    failed = False
    with ThreadPoolExecutor(max_workers=args.jobs) as pool:
        for result, diagnostics in pool.map(lambda name: execute_case(args, config, name), names):
            print(json.dumps(result))
            if result["status"] == "fail":
                failed = True
                if diagnostics:
                    print(diagnostics, file=sys.stderr)
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
