#!/usr/bin/env bats

setup() {
  source <(sed '/^case "${1:-}" in$/,$d' "$BATS_TEST_DIRNAME/sysrunc-inner-agent.sh")
  agent_dir="$BATS_TEST_TMPDIR/agent"
  node_agent_dir="$agent_dir"
  image_bins="$BATS_TEST_TMPDIR/image/bin"
  image_script="$BATS_TEST_TMPDIR/image/sysrunc-inner-k3s.sh"
  active_config="$BATS_TEST_TMPDIR/active-config.toml"
  mkdir -p "$image_bins" "$agent_dir"
  for name in sysrunc sysrunc-fs sysrunc-fd-broker sysrunc-snapshotter fusermount3 fuse-overlayfs rsync \
    sysrunc-runtime-config sysrunc-oci-runtime sysrunc-oci-prep sysrunc-oci-hook; do
    printf '#!/bin/sh\n' >"$image_bins/$name"
    chmod +x "$image_bins/$name"
  done
  printf '#!/bin/sh\n' >"$image_script"
  upstream_runtime=""
}

@test "nested release selects an upstream runtime without modifying runc" {
  stage_payload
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
  cat >"$active_config" <<EOF
[plugins.'io.containerd.cri.v1.runtime'.containerd.runtimes.sysrunc]
  snapshotter = "sysrunc"
[plugins.'io.containerd.cri.v1.runtime'.containerd.runtimes.sysrunc.options]
  BinaryName = "$node_bin_dir/sysrunc-oci-runtime"
EOF
  active_has_adapter
  sed -i "s/\"/'/g" "$active_config"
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
