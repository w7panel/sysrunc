#!/usr/bin/env bats

setup() {
  source <(sed '/^case "${1:-}" in$/,$d' "$BATS_TEST_DIRNAME/../scripts/sysrunc-inner-agent.sh")
  agent_dir="$BATS_TEST_TMPDIR/agent"
  routes="$agent_dir/runtime-routes.json"
  node_agent_dir="$agent_dir"
  image_bins="$BATS_TEST_TMPDIR/image/bin"
  image_script="$BATS_TEST_TMPDIR/image/sysrunc-inner-k3s.sh"
  active_config="$BATS_TEST_TMPDIR/active-config.toml"
  mkdir -p "$image_bins" "$agent_dir"
  for name in sysrunc sysrunc-fs sysrunc-fd-broker sysrunc-snapshotter fusermount3 fuse-overlayfs rsync \
    sysrunc-runtime-config sysrunc-oci-runtime sysrunc-oci-prep sysrunc-oci-hook sysrunc-oci-shim; do
    printf '#!/bin/sh\n' >"$image_bins/$name"
    chmod +x "$image_bins/$name"
  done
  printf '#!/bin/sh\n' >"$image_script"
  upstream_runtime=""
}

@test "nested release selects an upstream runtime without modifying runc" {
  stage_payload
  [ -f "$node_bin_dir/sysrunc-oci-prep.view-only" ]
  [ ! -e "$node_bin_dir/sysrunc-oci-prep.rootfs-only" ]
  original_release=$release
  [ ! -e "$node_bin_dir/sysrunc-oci-runtime.runtime" ]

  upstream_runtime=/bin/runc
  stage_payload
  [ "$release" != "$original_release" ]
  [ "$(cat "$node_bin_dir/sysrunc-oci-runtime.runtime")" = /bin/runc ]
  selected_release=$release
  rm "$node_bin_dir/sysrunc-oci-runtime.runtime"
  stage_payload
  [ "$release" = "$selected_release" ]
  [ "$(cat "$node_bin_dir/sysrunc-oci-runtime.runtime")" = /bin/runc ]
  suffix=$(printf '%s' runc | sha256sum | cut -c1-12)
  wrapper="$node_bin_dir/sysrunc-oci-runtime-$suffix"
  printf '{"defaultHandler":"runc","routes":[{"handler":"runc","wrapper":"%s","upstream":"/bin/runc"}]}\n' "$wrapper" >"$routes"
  cat >"$active_config" <<EOF
[plugins.'io.containerd.cri.v1.runtime']
  restrict_oom_score_adj = true
[plugins.'io.containerd.cri.v1.runtime'.containerd.runtimes.runc]
  snapshotter = "sysrunc"
[plugins.'io.containerd.cri.v1.runtime'.containerd.runtimes.runc.options]
  BinaryName = "$wrapper"
EOF
  active_has_adapter
  sed -i 's/restrict_oom_score_adj = true/restrict_oom_score_adj = false/' "$active_config"
  ! active_has_adapter
  sed -i 's/restrict_oom_score_adj = false/restrict_oom_score_adj = true/' "$active_config"
  sed -i "s/\"/'/g" "$active_config"
  active_has_adapter

  printf '{"defaultHandler":"runc","routes":[{"handler":"runc","wrapper":"%s","upstream":"/bin/runc"},{"handler":"vendor","wrapper":"/bin/sysrunc-oci-runtime-vendor","upstream":"/bin/crun"}]}\n' "$wrapper" >"$routes"
  ! active_has_adapter
  printf '\n[plugins.\x27io.containerd.cri.v1.runtime\x27.containerd.runtimes.vendor.options]\n  BinaryName = \x27/bin/sysrunc-oci-runtime-vendor\x27\n' >>"$active_config"
  active_has_adapter

  sed -i 's@sysrunc-oci-runtime@runc@g' "$active_config"
  ! active_has_adapter
}

@test "内层启动收到已解析的上游路径" {
  upstream_runtime=/vendor/bin/runc
  stage_payload
  find_target() { return 0; }
  in_node() {
    [ "$SYSRUNC_OCI_UPSTREAM_RUNTIME" = /vendor/bin/runc ]
    [ "$SYSRUNC_INNER_BIN_DIR" = "$node_bin_dir" ]
  }
  launch_runtime true
}

@test "内层发布标签保留有效路由并一次更新新增与失效路由" {
  printf '{"defaultHandler":"runc","routes":[{"handler":"runc","eligible":true}]}' > "$routes"
  in_node() {
    case "$*" in
      *'get nodes'*) echo inner ;;
      *'get node inner'*) printf '{"metadata":{"labels":{"sysrunc.io/dispatch-default":"ready","sysrunc.io/dispatch-stale":"ready"}}}' ;;
      *'label node'*) printf '%s\n' "$*" >> "$agent_dir/label-calls" ;;
      *) return 1 ;;
    esac
  }
  publish_routes
  [ "$(wc -l < "$agent_dir/label-calls")" -eq 1 ]
  call=$(cat "$agent_dir/label-calls")
  [[ "$call" == *'sysrunc.io/dispatch-501e03083c73=ready'* ]]
  [[ "$call" == *'sysrunc.io/dispatch-stale-'* ]]
  [[ "$call" != *'sysrunc.io/dispatch-default-'* ]]
}

@test "内层配置升级请求重启前保留已有路由标签" {
  template="$agent_dir/config.tmpl"
  find_target() { return 0; }
  stage_payload() { node_bin_dir="$image_bins"; }
  save_original() { :; }
  status() { return 1; }
  active_has_adapter() { return 1; }
  clear_routes() { echo unexpected-clear > "$agent_dir/cleared"; }
  in_node() {
    case "$*" in
      *'--format delegate'*) echo /bin/runc ;;
      *'--format routes'*) echo '{"defaultHandler":"runc","routes":[]}' ;;
      *) return 1 ;;
    esac
  }
  launch_runtime() { echo updated > "$template"; }
  request_restart() { touch "$agent_dir/requested"; }
  install_once
  [ -e "$agent_dir/requested" ]
  [ ! -e "$agent_dir/cleared" ]
}
