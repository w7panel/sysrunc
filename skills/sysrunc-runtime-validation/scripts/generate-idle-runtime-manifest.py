#!/usr/bin/env python3
"""生成 目标宿主三运行时、三模式的具名空闲负载测试清单。"""

import argparse
import json


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--namespace", default="default")
    parser.add_argument("--node", required=True)
    parser.add_argument("--image", default="docker.io/library/busybox:1.36")
    for runtime in ("runc", "crun", "youki"):
        parser.add_argument(f"--direct-{runtime}-class", default=f"{runtime}-direct-idle")
        parser.add_argument(f"--adapter-{runtime}-class", default=runtime)
    args = parser.parse_args()

    runtimes = {
        runtime: (getattr(args, f"direct_{runtime}_class"), getattr(args, f"adapter_{runtime}_class"))
        for runtime in ("runc", "crun", "youki")
    }
    items = []  # RuntimeClass 和 handler 必须预先配置并核对，不在测试中创建。
    for runtime, (direct, adapter) in runtimes.items():
        for mode in ("direct", "plain", "fs"):
            metadata = {
                "name": f"sysrunc-idle-{runtime}-{mode}",
                "namespace": args.namespace,
                "labels": {"app": "sysrunc-idle-matched", "runtime": runtime, "mode": mode},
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
