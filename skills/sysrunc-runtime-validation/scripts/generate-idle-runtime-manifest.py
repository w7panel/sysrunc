#!/usr/bin/env python3
"""生成 218 宿主三运行时、三模式的具名空闲负载测试清单。"""

import argparse
import json


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--namespace", default="default")
    parser.add_argument("--node", default="server1")
    parser.add_argument("--image", default="docker.io/library/busybox:1.36")
    args = parser.parse_args()

    runtimes = {
        "runc": ("runc-direct-idle-218", "sysrunc"),
        "crun": ("crun-direct-idle-218", "sysrunc-crun"),
        "youki": ("youki-direct-idle-218", "sysrunc-youki-idle-218"),
    }
    items = [
        {"apiVersion": "node.k8s.io/v1", "kind": "RuntimeClass",
         "metadata": {"name": direct}, "handler": direct}
        for direct, _ in runtimes.values()
    ]
    items.append({"apiVersion": "node.k8s.io/v1", "kind": "RuntimeClass",
                  "metadata": {"name": "sysrunc-youki-idle-218"},
                  "handler": "sysrunc-youki-idle-218"})
    for runtime, (direct, adapter) in runtimes.items():
        for mode in ("direct", "plain", "fs"):
            metadata = {
                "name": f"sysrunc-idle-{runtime}-{mode}-218",
                "namespace": args.namespace,
                "labels": {"app": "sysrunc-idle-matched-218", "runtime": runtime, "mode": mode},
            }
            if mode == "fs":
                metadata["annotations"] = {"sysrunc.io/fs": "true"}
            items.append({
                "apiVersion": "v1", "kind": "Pod", "metadata": metadata,
                "spec": {
                    "nodeName": args.node,
                    "runtimeClassName": direct if mode == "direct" else adapter,
                    "restartPolicy": "Always",
                    "containers": [{
                        "name": "app", "image": args.image,
                        "imagePullPolicy": "IfNotPresent",
                        "command": ["/bin/sleep", "36000"],
                        "resources": {"requests": {"cpu": "10m", "memory": "16Mi"},
                                      "limits": {"cpu": "1", "memory": "128Mi"}},
                    }],
                },
            })
    print(json.dumps({"apiVersion": "v1", "kind": "List", "items": items}, ensure_ascii=False))


if __name__ == "__main__":
    main()
