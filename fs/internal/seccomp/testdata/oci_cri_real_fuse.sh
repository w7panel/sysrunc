#!/bin/sh
# Invoked by TestOCIRealFuseIntegration inside private mount and PID namespaces.
# The Go test owns the full FS daemon and /run/sysrunc socket namespace.
set -eu
proof_dir=$1
bin_dir=$2
crictl=$3
crun=${SYSRUNC_OCI_CRI_CRUN:-$(command -v crun)}
[ -x "$crun" ] || { echo "Set SYSRUNC_OCI_CRI_CRUN to an executable crun path" >&2; exit 1; }
socket=$proof_dir/containerd.sock
mkdir -p "$proof_dir/bin"
cp "$bin_dir/sysrunc-oci-runtime" "$bin_dir/sysrunc-oci-prep" "$bin_dir/sysrunc-oci-hook" "$proof_dir/bin/"
cat >"$proof_dir/config.toml" <<EOF
version = 2
root = "$proof_dir/root"
state = "$proof_dir/state"
[grpc]
  address = "$socket"
[plugins."io.containerd.grpc.v1.cri"]
  sandbox_image = "localhost/proof:cri"
[plugins."io.containerd.grpc.v1.cri".containerd]
  default_runtime_name = "runc"
[plugins."io.containerd.grpc.v1.cri".containerd.runtimes.runc]
  runtime_type = "io.containerd.runc.v2"
[plugins."io.containerd.grpc.v1.cri".containerd.runtimes.runc.options]
  BinaryName = ""
  SystemdCgroup = false
[plugins."io.containerd.grpc.v1.cri".containerd.runtimes.crun]
  runtime_type = "io.containerd.runc.v2"
[plugins."io.containerd.grpc.v1.cri".containerd.runtimes.crun.options]
  BinaryName = "$crun"
  SystemdCgroup = false
EOF
containerd --config "$proof_dir/config.toml" >"$proof_dir/containerd.log" 2>&1 &
pid=$!
sandbox_id=
container_id=
cleanup_containers() {
  if [ -n "$container_id" ]; then
    "$crictl" --runtime-endpoint "unix://$socket" stop "$container_id" >/dev/null 2>&1 || true
    "$crictl" --runtime-endpoint "unix://$socket" rm "$container_id" >/dev/null 2>&1 || true
  fi
  if [ -n "$sandbox_id" ]; then
    "$crictl" --runtime-endpoint "unix://$socket" stopp "$sandbox_id" >/dev/null 2>&1 || true
    "$crictl" --runtime-endpoint "unix://$socket" rmp "$sandbox_id" >/dev/null 2>&1 || true
  fi
}
cleanup() {
  cleanup_containers
  kill "$pid" 2>/dev/null || true
  wait "$pid" 2>/dev/null || true
}
trap cleanup EXIT
i=0
while ! "$crictl" --runtime-endpoint "unix://$socket" --image-endpoint "unix://$socket" info >"$proof_dir/info.json" 2>"$proof_dir/info.err"; do
  i=$((i+1))
  if [ "$i" -ge 20 ]; then cat "$proof_dir/info.err" "$proof_dir/containerd.log"; exit 1; fi
  sleep 1
done
printf 'CRI available: %s\n' "$socket"
# 用实际目标进程解析 PATH，仅代理默认 handler，第三方 crun 保持原样。
cp "$proof_dir/info.json" "$proof_dir/before-info.json"
"$bin_dir/sysrunc-runtime-config" --multi --pid "$pid" --config "$proof_dir/config.toml" --wrapper "$proof_dir/bin/sysrunc-oci-runtime" --format routes >"$proof_dir/routes.json"
python3 - "$proof_dir" <<'PYTEST'
import json,pathlib,shutil,sys
p=pathlib.Path(sys.argv[1]); state=json.loads((p/'routes.json').read_text())
assert state['defaultHandler']=='runc'
assert {route['handler'] for route in state['routes']}=={'runc','crun'}
for route in state['routes']:
    if not route['wrapper']:
        continue
    wrapper=pathlib.Path(route['wrapper'])
    shutil.copy2(p/'bin/sysrunc-oci-runtime',wrapper)
    wrapper.with_name(wrapper.name+'.runtime').write_text(route['upstream']+'\n')
    wrapper.with_name(wrapper.name+'.routes').write_text(json.dumps(state))
PYTEST
"$bin_dir/sysrunc-runtime-config" --multi --pid "$pid" --config "$proof_dir/config.toml" --wrapper "$proof_dir/bin/sysrunc-oci-runtime" --state "$proof_dir/routes.json" --format config >"$proof_dir/config.new"
kill "$pid"
wait "$pid" || true
mv "$proof_dir/config.new" "$proof_dir/config.toml"
containerd --config "$proof_dir/config.toml" >>"$proof_dir/containerd.log" 2>&1 &
pid=$!
i=0
while ! "$crictl" --runtime-endpoint "unix://$socket" info >"$proof_dir/info.json" 2>"$proof_dir/info.err"; do
 i=$((i+1)); [ "$i" -lt 20 ] || exit 1; sleep 1
done
python3 - "$proof_dir" <<'PYTEST'
import json,pathlib,sys
p=pathlib.Path(sys.argv[1])
before=json.loads((p/'before-info.json').read_text())['config']['containerd']
after=json.loads((p/'info.json').read_text())['config']['containerd']
assert before['defaultRuntimeName']==after['defaultRuntimeName']=='runc'
assert 'sysrunc' not in after['runtimes']
routes={route['handler']:route for route in json.loads((p/'routes.json').read_text())['routes']}
assert after['runtimes']['runc']['options']['BinaryName']==routes['runc']['wrapper']
assert pathlib.Path(routes['runc']['wrapper']+'.routes').exists()
# containerd 配置重载会将空注解列表从 null 规范化为 []。
for runtime in (before['runtimes']['crun'],after['runtimes']['crun']):
    for field in ('ContainerAnnotations','PodAnnotations'):
        runtime[field]=runtime.get(field) or []
assert before['runtimes']['crun']==after['runtimes']['crun'], (before['runtimes']['crun'],after['runtimes']['crun'])
assert routes['crun']['wrapper']==''
print('CRI_DEFAULT_WRAPPED_THIRD_PARTY_PRESERVED')
PYTEST

mkdir -p "$proof_dir/image/bin" "$proof_dir/image/proc" "$proof_dir/image/sys" "$proof_dir/image/dev" "$proof_dir/image/tmp"
cat >"$proof_dir/probe.c" <<'EOF'
#include <stdio.h>
#include <sys/statfs.h>
#include <unistd.h>
int main(int argc, char **argv) {
  if (argc > 1 && argv[1][0] == 'p') { for (;;) pause(); }
  struct statfs st;
  if (argc > 1 && argv[1][0] == 'n') {
    if (statfs("/proc/cpuinfo", &st) || st.f_type == 0x65735546) return 13;
    puts("CRI_NATIVE_OK"); return 0;
  }
  if (statfs("/proc/cpuinfo", &st) || st.f_type != 0x65735546) return 10;
  FILE *f = fopen("/proc/cpuinfo", "r");
  if (!f) return 11;
  char buf[64];
  size_t n = fread(buf, 1, sizeof(buf), f);
  fclose(f);
  if (!n) return 12;
  puts("CRI_REAL_FUSE_OK");
  return 0;
}
EOF
cc -static -O2 -o "$proof_dir/image/bin/probe" "$proof_dir/probe.c"
python3 - "$proof_dir" <<'PY'
import hashlib, json, pathlib, sys, tarfile
p = pathlib.Path(sys.argv[1])
with tarfile.open(p/'layer.tar', 'w') as layer:
    layer.add(p/'image', arcname='.')
digest = hashlib.sha256((p/'layer.tar').read_bytes()).hexdigest()
config = {'architecture':'amd64','os':'linux','config':{'Entrypoint':['/bin/probe','pause'],'Env':['PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin']},'rootfs':{'type':'layers','diff_ids':['sha256:'+digest]}}
(p/'config.json').write_text(json.dumps(config))
manifest = [{'Config':'config.json','RepoTags':['localhost/proof:cri'],'Layers':['layer.tar']}]
(p/'manifest.json').write_text(json.dumps(manifest))
with tarfile.open(p/'image.tar', 'w') as archive:
    for name in ('config.json','manifest.json','layer.tar'):
        archive.add(p/name, arcname=name)
PY
ctr --address "$socket" --namespace k8s.io images import "$proof_dir/image.tar"
printf 'CRI image imported\n'
cat >"$proof_dir/pod.json" <<EOF
{"metadata":{"name":"proof","namespace":"default","uid":"proof-pod","attempt":1},"log_directory":"$proof_dir/logs","annotations":{"sysrunc.io/fs":"true"},"linux":{"security_context":{"namespace_options":{"network":2}}}}
EOF
mkdir -p "$proof_dir/logs"
cat >"$proof_dir/container.json" <<'EOF'
{"metadata":{"name":"app","attempt":1},"image":{"image":"localhost/proof:cri"},"command":["/bin/probe"],"log_path":"app.log"}
EOF
# 不指定 handler 的普通容器经过默认 adapter，但没有 FS 挂载。
python3 - "$proof_dir" <<'PYTEST'
import json,pathlib,sys
p=pathlib.Path(sys.argv[1]);pod=json.loads((p/'pod.json').read_text());pod['annotations']={};pod['metadata']['uid']='native-proof'
(p/'plain-pod.json').write_text(json.dumps(pod))
c=json.loads((p/'container.json').read_text());c['command']=['/bin/probe','native'];c['log_path']='plain.log'
(p/'plain-container.json').write_text(json.dumps(c))
PYTEST
sandbox_id=$("$crictl" --runtime-endpoint "unix://$socket" runp "$proof_dir/plain-pod.json")
container_id=$("$crictl" --runtime-endpoint "unix://$socket" create "$sandbox_id" "$proof_dir/plain-container.json" "$proof_dir/plain-pod.json")
"$crictl" --runtime-endpoint "unix://$socket" start "$container_id" >/dev/null
i=0
while ! "$crictl" --runtime-endpoint "unix://$socket" logs "$container_id" 2>/dev/null | grep -q CRI_NATIVE_OK; do
 i=$((i+1)); [ "$i" -lt 20 ] || exit 1; sleep 1
done
printf 'CRI_NATIVE_OK\n'
cleanup_containers
container_id=
sandbox_id=
for handler in runc crun; do
  if [ "$handler" = runc ]; then
    sandbox_id=$("$crictl" --timeout 30s --runtime-endpoint "unix://$socket" --image-endpoint "unix://$socket" runp "$proof_dir/pod.json")
  else
    # 模拟 admission：FS Pod 清空 RuntimeClass，默认 dispatcher 按注解选 crun。
    python3 - "$proof_dir/pod.json" <<'PYROUTE'
import json,pathlib,sys
p=pathlib.Path(sys.argv[1]);pod=json.loads(p.read_text())
pod['annotations']['sysrunc.io/original-runtimeclass']='crun'
pod['annotations']['sysrunc.io/upstream-handler']='crun'
p.write_text(json.dumps(pod))
PYROUTE
    sandbox_id=$("$crictl" --timeout 30s --runtime-endpoint "unix://$socket" --image-endpoint "unix://$socket" runp "$proof_dir/pod.json")
  fi
  container_id=$("$crictl" --timeout 30s --runtime-endpoint "unix://$socket" --image-endpoint "unix://$socket" create "$sandbox_id" "$proof_dir/container.json" "$proof_dir/pod.json")
  "$crictl" --timeout 30s --runtime-endpoint "unix://$socket" --image-endpoint "unix://$socket" start "$container_id" >/dev/null
  i=0
  while ! "$crictl" --runtime-endpoint "unix://$socket" logs "$container_id" 2>/dev/null | grep -q CRI_REAL_FUSE_OK; do
    i=$((i+1))
    if [ "$i" -ge 20 ]; then cat "$proof_dir/containerd.log"; exit 1; fi
    sleep 1
  done
  i=0
  while ! "$crictl" --runtime-endpoint "unix://$socket" inspect "$container_id" 2>/dev/null |
    python3 -c 'import json,sys; status=json.load(sys.stdin)["status"]; sys.exit(status["state"] != "CONTAINER_EXITED" or status["exitCode"] != 0)' 2>/dev/null; do
    i=$((i+1))
    if [ "$i" -ge 50 ]; then
      "$crictl" --runtime-endpoint "unix://$socket" inspect "$container_id"
      exit 1
    fi
    sleep 0.1
  done
  printf 'CRI app read real FUSE at startup with handler=%s\n' "$handler"
  "$crictl" --runtime-endpoint "unix://$socket" stop "$container_id" >/dev/null
  "$crictl" --runtime-endpoint "unix://$socket" rm "$container_id" >/dev/null
  container_id=
  "$crictl" --runtime-endpoint "unix://$socket" stopp "$sandbox_id" >/dev/null
  "$crictl" --runtime-endpoint "unix://$socket" rmp "$sandbox_id" >/dev/null
  sandbox_id=
done
