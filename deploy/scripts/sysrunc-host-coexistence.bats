#!/usr/bin/env bats

setup() {
  export SYSRUNC_VERSION=test
  source <(sed '$d' "$BATS_TEST_DIRNAME/sysrunc-deploy-k8s.sh")
  test_root="$BATS_TEST_TMPDIR/host"
  mkdir -p "$test_root/bin" "$test_root/var" "$test_root/artifacts" "$test_root/containerd" "$test_root/etc"
  host_bin="$test_root/bin"
  host_etc="$test_root/etc"
  host_var_lib_sysrunc_deploy_k8s="$test_root/var"
  host_k3s_containerd_conf_dir="$test_root/containerd"
  host_k3s_containerd_conf_template="$host_k3s_containerd_conf_dir/config-v3.toml.tmpl"
  host_k3s_containerd_conf_template_backup="$host_k3s_containerd_conf_template.orig"
  get_artifacts_dir() { echo "$test_root/artifacts"; }
  restart_k3s() { :; }
  for name in sysrunc sysrunc-fs sysrunc-fd-broker sysrunc-admission sysrunc-snapshotter sysrunc-oci-runtime sysrunc-oci-prep sysrunc-oci-hook; do
    printf '#!/bin/sh\n' > "$test_root/artifacts/$name"
    chmod +x "$test_root/artifacts/$name"
  done
  printf 'old Sysbox runtime\n' > "$host_bin/sysbox-runc"
  printf 'old Sysbox lite runtime\n' > "$host_bin/sysbox-runc-lite"
  sysrunc_snapshotter_enabled=false
  sysrunc_upstream_runtime=""
  sysrunc_default_runc_systemd=false
  sysrunc_default_runc_rootfs=false
}

@test "optional default runc adapter is scoped and reversible" {
  cat > "$host_k3s_containerd_conf_template" <<'EOF'
version = 3

[plugins.'io.containerd.cri.v1.runtime'.containerd.runtimes.runc]
  runtime_type = "io.containerd.runc.v2"

[plugins.'io.containerd.cri.v1.runtime'.containerd.runtimes.runc.options]
  SystemdCgroup = true

EOF
  sysrunc_upstream_runtime=/usr/bin/runc
  sysrunc_default_runc_systemd=true
  config_k3s_containerd_for_sysrunc
  grep -Fq 'BinaryName = ' "$host_k3s_containerd_conf_template"
  grep -Fq 'pod_annotations = ["sysrunc.io/rootfs-rw-layer"' "$host_k3s_containerd_conf_template"
  grep -Fq '# sysrunc-default-runc-systemd' "$host_k3s_containerd_conf_template"
  local template_inode
  template_inode=$(stat -c %i "$host_k3s_containerd_conf_template")
  config_k3s_containerd_for_sysrunc
  [ "$(stat -c %i "$host_k3s_containerd_conf_template")" = "$template_inode" ]
  [ "$(grep -c '# sysrunc-default-runc-systemd' "$host_k3s_containerd_conf_template")" -eq 2 ]
  sysrunc_default_runc_systemd=false
  config_k3s_containerd_for_sysrunc
  ! grep -Fq '# sysrunc-default-runc-systemd' "$host_k3s_containerd_conf_template"
  grep -Fq 'SystemdCgroup = true' "$host_k3s_containerd_conf_template"
}

@test "fresh K3s template enables default runc adapter and snapshotter" {
  restart_k3s() { printf 'restart\n' >> "$test_root/restarts"; }
  sysrunc_upstream_runtime=/usr/bin/runc
  sysrunc_snapshotter_enabled=true
  sysrunc_default_runc_systemd=true
  sysrunc_default_runc_rootfs=true

  [ ! -e "$host_k3s_containerd_conf_template" ]
  config_k3s_containerd_for_sysrunc
  [ -f "$host_k3s_containerd_conf_template" ]
  [ ! -e "$host_k3s_containerd_conf_template_backup" ]
  grep -Fq 'bin_dirs = ["/var/lib/rancher/k3s/data/cni"]' "$host_k3s_containerd_conf_template"
  grep -Fq 'conf_dir = "/var/lib/rancher/k3s/agent/etc/cni/net.d"' "$host_k3s_containerd_conf_template"
  grep -Fq '[proxy_plugins."sysrunc"]' "$host_k3s_containerd_conf_template"
  grep -Fq '[plugins.'"'"'io.containerd.cri.v1.runtime'"'"'.containerd.runtimes.sysrunc]' "$host_k3s_containerd_conf_template"
  grep -Fq 'snapshotter = "sysrunc" # sysrunc-default-runc-systemd' "$host_k3s_containerd_conf_template"
  grep -Fq "BinaryName = \"$host_bin/sysrunc-oci-runtime\" # sysrunc-default-runc-systemd" "$host_k3s_containerd_conf_template"
  [ "$(wc -l < "$test_root/restarts")" -eq 1 ]

  config_k3s_containerd_for_sysrunc
  [ "$(wc -l < "$test_root/restarts")" -eq 1 ]
}

@test "fresh K3s template retains the packaged upstream runc handler" {
  restart_k3s() { printf 'restart\n' >> "$test_root/restarts"; }
  sysrunc_snapshotter_enabled=true

  config_k3s_containerd_for_sysrunc
  grep -Fq '[proxy_plugins."sysrunc"]' "$host_k3s_containerd_conf_template"
  grep -Fq '[plugins.'"'"'io.containerd.cri.v1.runtime'"'"'.containerd.runtimes.sysrunc]' "$host_k3s_containerd_conf_template"
  grep -Fq "BinaryName = \"$host_bin/sysrunc\"" "$host_k3s_containerd_conf_template"
  ! grep -Fq '# sysrunc-default-runc-systemd' "$host_k3s_containerd_conf_template"
  [ "$(wc -l < "$test_root/restarts")" -eq 1 ]

  config_k3s_containerd_for_sysrunc
  [ "$(wc -l < "$test_root/restarts")" -eq 1 ]
}

@test "removing only the default runc adapter restarts K3s" {
  restart_k3s() { printf 'restart\n' >> "$test_root/restarts"; }
  cat > "$host_k3s_containerd_conf_template" <<'EOF'
version = 3

[plugins.'io.containerd.cri.v1.runtime'.containerd.runtimes.runc.options]
  BinaryName = "/usr/bin/sysrunc-oci-runtime" # sysrunc-default-runc-systemd
  SystemdCgroup = true

EOF
  unconfig_k3s_containerd_for_sysrunc
  [ "$(wc -l < "$test_root/restarts")" -eq 1 ]
  ! grep -Fq 'sysrunc-default-runc-systemd' "$host_k3s_containerd_conf_template"
  unconfig_k3s_containerd_for_sysrunc
  [ "$(wc -l < "$test_root/restarts")" -eq 1 ]
}

@test "default runc adapter refuses an incompatible annotation allowlist" {
  cat > "$host_k3s_containerd_conf_template" <<'EOF'
version = 3

[plugins.'io.containerd.cri.v1.runtime'.containerd.runtimes.runc]
  runtime_type = "io.containerd.runc.v2"
  pod_annotations = ["other.io/key"]

[plugins.'io.containerd.cri.v1.runtime'.containerd.runtimes.runc.options]
  SystemdCgroup = true
EOF
  sysrunc_upstream_runtime=/usr/bin/runc
  sysrunc_default_runc_systemd=true
  cp "$host_k3s_containerd_conf_template" "$test_root/before.toml"
  run config_k3s_containerd_for_sysrunc
  [ "$status" -ne 0 ]
  [[ "$output" == *'pod_annotations lacks sysrunc.io/rootfs-rw-layer'* ]]
  cmp -s "$test_root/before.toml" "$host_k3s_containerd_conf_template"
}

@test "default runc adapter conflict leaves template byte-for-byte unchanged" {
  cat > "$host_k3s_containerd_conf_template" <<'EOF'
version = 3

[plugins.'io.containerd.cri.v1.runtime'.containerd.runtimes.runc]
  runtime_type = "io.containerd.runc.v2"
  pod_annotations = ["sysrunc.io/rootfs-rw-layer", "sysrunc.io/rootfs-specialmounts", "sysrunc.io/fs", "sysrunc.io/ticker"]
  snapshotter = "overlayfs"

[plugins.'io.containerd.cri.v1.runtime'.containerd.runtimes.runc.options]
  BinaryName = "/usr/bin/other-runc"
  SystemdCgroup = true
EOF
  sysrunc_upstream_runtime=/usr/bin/runc
  sysrunc_default_runc_systemd=true
  cp "$host_k3s_containerd_conf_template" "$test_root/before.toml"
  run config_k3s_containerd_for_sysrunc
  [ "$status" -ne 0 ]
  [[ "$output" == *'custom BinaryName'* ]]
  cmp -s "$test_root/before.toml" "$host_k3s_containerd_conf_template"

  sed -i '/BinaryName =/d' "$host_k3s_containerd_conf_template"
  sysrunc_default_runc_rootfs=true
  sysrunc_snapshotter_enabled=true
  cp "$host_k3s_containerd_conf_template" "$test_root/before.toml"
  run config_k3s_containerd_for_sysrunc
  [ "$status" -ne 0 ]
  [[ "$output" == *'custom snapshotter'* ]]
  cmp -s "$test_root/before.toml" "$host_k3s_containerd_conf_template"
}

@test "default runc rootfs snapshotter is separately enabled and reversible" {
  cat > "$host_k3s_containerd_conf_template" <<'EOF'
version = 3

[plugins.'io.containerd.cri.v1.runtime'.containerd.runtimes.runc]
  runtime_type = "io.containerd.runc.v2"

[plugins.'io.containerd.cri.v1.runtime'.containerd.runtimes.runc.options]
  SystemdCgroup = true
EOF
  sysrunc_upstream_runtime=/usr/bin/runc
  sysrunc_default_runc_systemd=true
  sysrunc_default_runc_rootfs=true
  sysrunc_snapshotter_enabled=true
  config_k3s_containerd_for_sysrunc
  grep -Fq 'snapshotter = "sysrunc" # sysrunc-default-runc-systemd' "$host_k3s_containerd_conf_template"
  config_k3s_containerd_for_sysrunc
  [ "$(grep -c 'snapshotter = "sysrunc" # sysrunc-default-runc-systemd' "$host_k3s_containerd_conf_template")" -eq 1 ]
  sysrunc_default_runc_rootfs=false
  config_k3s_containerd_for_sysrunc
  ! grep -Fq 'snapshotter = "sysrunc" # sysrunc-default-runc-systemd' "$host_k3s_containerd_conf_template"
  grep -Fq 'runtimes.sysrunc]' "$host_k3s_containerd_conf_template"
}

@test "default runc rootfs requires its adapter and snapshotter" {
  sysrunc_default_runc_rootfs=true
  run config_k3s_containerd_for_sysrunc
  [ "$status" -ne 0 ]
  [[ "$output" == *'requires the default runc OCI adapter'* ]]
  sysrunc_default_runc_systemd=true
  sysrunc_upstream_runtime=/usr/bin/runc
  run config_k3s_containerd_for_sysrunc
  [ "$status" -ne 0 ]
  [[ "$output" == *'requires the Sysrunc snapshotter'* ]]
}

@test "host installer selects the OCI adapter only with an explicit upstream runtime" {
  mkdir -p "$test_root/usr/bin"
  printf '#!/bin/sh\n' >"$test_root/usr/bin/runc"
  chmod +x "$test_root/usr/bin/runc"
  sysrunc_upstream_runtime=/usr/bin/runc
  copy_sysrunc_to_host
  [ "$(cat "$host_bin/sysrunc-oci-runtime.runtime")" = /usr/bin/runc ]
  [ "$(selected_host_runtime_binary)" = "$host_bin/sysrunc-oci-runtime" ]
  config_k3s_containerd_for_sysrunc
  grep -Fq "BinaryName = \"$host_bin/sysrunc-oci-runtime\"" "$host_k3s_containerd_conf_template"
  sysrunc_upstream_runtime=""
  run is_sysrunc_config_changed
  [ "$status" -eq 0 ]
  rm_sysrunc_from_host
  [ ! -e "$host_bin/sysrunc-oci-runtime.runtime" ]
}

@test "packaged upstream runc can be selected before its first host install" {
  sysrunc_upstream_runtime="$host_bin/sysrunc"
  copy_sysrunc_to_host
  [ -x "$host_bin/sysrunc" ]
  [ "$(cat "$host_bin/sysrunc-oci-runtime.runtime")" = "$host_bin/sysrunc" ]
  [ "$(selected_host_runtime_binary)" = "$host_bin/sysrunc-oci-runtime" ]
}

@test "invalid upstream runtime is rejected before host binaries change" {
  sysrunc_upstream_runtime=/missing/runc
  run copy_sysrunc_to_host
  [ "$status" -ne 0 ]
  [ ! -e "$host_bin/sysrunc" ]
  [ ! -e "$host_bin/sysrunc-oci-runtime" ]
}

@test "invalid upstream runtime is rejected before stopping the existing service" {
  sysrunc_upstream_runtime=/missing/runc
  stop_sysrunc() { printf 'stopped\n' >"$test_root/stopped"; }
  run install_sysrunc
  [ "$status" -ne 0 ]
  [ ! -e "$test_root/stopped" ]
}

@test "host binary install and removal leave old Sysbox binaries intact" {
  copy_sysrunc_to_host
  [ "$(cat "$host_bin/sysbox-runc")" = 'old Sysbox runtime' ]
  [ "$(cat "$host_bin/sysbox-runc-lite")" = 'old Sysbox lite runtime' ]
  rm_sysrunc_from_host
  [ "$(cat "$host_bin/sysbox-runc")" = 'old Sysbox runtime' ]
  [ "$(cat "$host_bin/sysbox-runc-lite")" = 'old Sysbox lite runtime' ]
}

@test "host binary removal leaves existing subordinate ID files intact" {
  printf 'containers:100000:65536\n' > "$host_etc/subuid"
  printf 'containers:100000:65536\n' > "$host_etc/subgid"

  rm_sysrunc_from_host

  [ "$(cat "$host_etc/subuid")" = 'containers:100000:65536' ]
  [ "$(cat "$host_etc/subgid")" = 'containers:100000:65536' ]
}

@test "same-version rebuilt artifact triggers host update" {
  copy_sysrunc_to_host
  run is_sysrunc_artifact_changed
  [ "$status" -eq 1 ]

  printf 'rebuilt runtime\n' > "$test_root/artifacts/sysrunc"
  run is_sysrunc_artifact_changed
  [ "$status" -eq 0 ]
  [[ "$output" == *'artifact sysrunc changed'* ]]

  copy_sysrunc_to_host
  run is_sysrunc_artifact_changed
  [ "$status" -eq 1 ]
}

@test "仅更新 snapshotter 保留存活 Pod，更新 OCI adapter 仍刷新" {
  sysrunc_snapshotter_enabled=true
  printf 'old snapshotter\n' > "$test_root/artifacts/sysrunc-snapshotter"
  copy_sysrunc_to_host
  printf 'new snapshotter\n' > "$test_root/artifacts/sysrunc-snapshotter"
  is_sysrunc_artifact_changed
  [ "$sysrunc_artifact_needs_pod_refresh" = false ]
  printf 'new adapter\n' > "$test_root/artifacts/sysrunc-oci-runtime"
  is_sysrunc_artifact_changed
  [ "$sysrunc_artifact_needs_pod_refresh" = true ]
}

@test "FS-only binary update does not require Pod refresh" {
  copy_sysrunc_to_host
  printf 'rebuilt FS\n' > "$test_root/artifacts/sysrunc-fs"
  is_sysrunc_artifact_changed
  [ "$sysrunc_artifact_needs_pod_refresh" = false ]

  printf 'rebuilt OCI adapter\n' > "$test_root/artifacts/sysrunc-oci-runtime"
  is_sysrunc_artifact_changed
  [ "$sysrunc_artifact_needs_pod_refresh" = true ]
}

@test "same-version systemd unit changes trigger host update" {
  cp -a "$BATS_TEST_DIRNAME/../systemd" "$test_root/artifacts/systemd"
  sysrunc_artifacts="$test_root/artifacts"
  host_systemd="$test_root/systemd"
  mkdir -p "$host_systemd"
  cp "$sysrunc_artifacts"/systemd/sysrunc*.service "$host_systemd/"
  sysrunc_snapshotter_enabled=true

  run is_sysrunc_unit_changed
  [ "$status" -eq 1 ]

  printf 'old broker unit\n' > "$host_systemd/sysrunc-fd-broker.service"
  run is_sysrunc_unit_changed
  [ "$status" -eq 0 ]
  [[ "$output" == *'sysrunc-fd-broker.service changed'* ]]

  cp "$sysrunc_artifacts/systemd/sysrunc-fd-broker.service" "$host_systemd/"
  run is_sysrunc_unit_changed
  [ "$status" -eq 1 ]
}

@test "host install prevents needrestart from restarting the live FD broker" {
  cp -a "$BATS_TEST_DIRNAME/../systemd" "$test_root/artifacts/systemd"
  sysrunc_artifacts="$test_root/artifacts"
  host_systemd="$test_root/systemd"
  mkdir -p "$host_systemd"
  [ ! -e "$host_etc/needrestart/conf.d" ]
  systemctl() { :; }

  config_sysrunc_needrestart
  copy_sysrunc_config_to_host
  local override="$host_etc/needrestart/conf.d/sysrunc-fd-broker.conf"
  [ -f "$override" ]
  grep -Fq 'qr(^sysrunc-fd-broker\.service$)} = 0;' "$override"
  perl -c "$override"
  perl -e '
    our %nrconf;
    do $ARGV[0];
    die $@ if $@;
    my $rules = $nrconf{override_rc};
    die "missing needrestart override rules\n" unless ref($rules) eq "HASH";
    for my $service ("sysrunc-fd-broker.service", "sysrunc-fs.service", "other-sysrunc-fd-broker.service") {
      my @matches = grep { $service =~ /$_/ } keys %$rules;
      die "unexpected match for $service\n" unless @matches == ($service eq "sysrunc-fd-broker.service" ? 1 : 0);
      die "broker restart was not disabled\n" if @matches && $rules->{$matches[0]} != 0;
    }
  ' "$override"

  rm_systemd_units_from_host
  [ ! -e "$override" ]
}

@test "broker upgrade stores live listeners before restarting the broker" {
  printf '2\n2\n' > "$test_root/listener-counts"
  fs_fd_broker_listener_count() {
    head -1 "$test_root/listener-counts"
    sed -i '1d' "$test_root/listener-counts"
  }
  systemctl() {
    case "$*" in
      "is-active --quiet sysrunc-fd-broker.service") return 0 ;;
      "show sysrunc-fd-broker.service -p NFileDescriptorStore --value") printf '2\n' ;;
      *) printf '%s\n' "$*" >> "$test_root/systemctl-calls" ;;
    esac
  }

  migrate_running_broker_fdstore
  local expected
  expected=$(printf 'reload sysrunc-fd-broker.service\nrestart sysrunc-fd-broker.service\n')
  [ "$(cat "$test_root/systemctl-calls")" = "$expected" ]
  [ ! -s "$test_root/listener-counts" ]
}

@test "failed broker FD handoff never restarts its live listener owner" {
  fs_fd_broker_listener_count() { printf '2\n'; }
  systemctl() {
    case "$*" in
      "is-active --quiet sysrunc-fd-broker.service") return 0 ;;
      "reload sysrunc-fd-broker.service") return 1 ;;
      "restart sysrunc-fd-broker.service") printf 'unexpected restart\n' >> "$test_root/restarts" ;;
    esac
  }

  run migrate_running_broker_fdstore
  [ "$status" -ne 0 ]
  [[ "$output" == *"FD broker listener handoff failed"* ]]
  [ ! -e "$test_root/restarts" ]
}

@test "unit comparison accepts configured FS options without a false update" {
  cp -a "$BATS_TEST_DIRNAME/../systemd" "$test_root/artifacts/systemd"
  sysrunc_artifacts="$test_root/artifacts"
  host_systemd="$test_root/systemd"
  mkdir -p "$host_systemd"
  cp "$sysrunc_artifacts"/systemd/sysrunc*.service "$host_systemd/"
  SYSRUNC_FS_CONFIG="--example-option"
  sed -i 's@/usr/bin/sysrunc-fs --session-recovery@/usr/bin/sysrunc-fs --example-option --session-recovery@' "$host_systemd/sysrunc-fs.service"
  sysrunc_snapshotter_enabled=true

  run is_sysrunc_unit_changed
  [ "$status" -eq 1 ]
}

@test "unit-only update preserves sysrunc Pods while a binary update refreshes them" {
  NODE_NAME=server1
  runtime_precheck() { :; }
  systemctl() { return 0; }
  kubectl() { :; }
  is_kernel_upgraded() { return 1; }
  is_sysrunc_upgraded() { return 1; }
  is_sysrunc_config_changed() { return 1; }
  is_sysrunc_artifact_changed() { return 1; }
  is_sysrunc_unit_changed() { return 0; }

  install_precheck
  [ "$do_sysrunc_update" = true ]
  [ "$do_sysrunc_pod_refresh" = false ]

  do_sysrunc_update=false
  is_sysrunc_artifact_changed() { sysrunc_artifact_needs_pod_refresh=true; return 0; }
  install_precheck
  [ "$do_sysrunc_update" = true ]
  [ "$do_sysrunc_pod_refresh" = true ]

  do_sysrunc_update=false
  do_sysrunc_pod_refresh=false
  is_sysrunc_artifact_changed() { sysrunc_artifact_needs_pod_refresh=false; return 0; }
  install_precheck
  [ "$do_sysrunc_update" = true ]
  [ "$do_sysrunc_pod_refresh" = false ]
}

@test "version bump with FS-only binary change preserves sysrunc Pods" {
  NODE_NAME=server1
  runtime_precheck() { :; }
  systemctl() { return 0; }
  kubectl() { :; }
  is_kernel_upgraded() { return 1; }
  is_sysrunc_upgraded() { return 0; }
  is_sysrunc_config_changed() { return 1; }
  is_sysrunc_unit_changed() { return 1; }
  is_sysrunc_artifact_changed() { sysrunc_artifact_needs_pod_refresh=false; return 0; }

  install_precheck
  [ "$do_sysrunc_update" = true ]
  [ "$do_sysrunc_pod_refresh" = false ]

  do_sysrunc_update=false
  is_sysrunc_artifact_changed() { sysrunc_artifact_needs_pod_refresh=true; return 0; }
  install_precheck
  [ "$do_sysrunc_update" = true ]
  [ "$do_sysrunc_pod_refresh" = true ]
}

@test "K3s configuration preserves old handler and adds sysrunc only" {
  cat > "$host_k3s_containerd_conf_template" <<'EOF'
version = 3

[plugins.'io.containerd.cri.v1.runtime'.containerd.runtimes.sysrunc-runc]
  runtime_type = "io.containerd.runc.v2"

[plugins.'io.containerd.cri.v1.runtime'.containerd.runtimes.sysrunc-runc.options]
  BinaryName = "/usr/bin/sysbox-runc"

EOF
  config_k3s_containerd_for_sysrunc
  grep -q 'BinaryName = "/usr/bin/sysbox-runc"' "$host_k3s_containerd_conf_template"
  grep -q 'runtimes.sysrunc]' "$host_k3s_containerd_conf_template"
  unconfig_k3s_containerd_for_sysrunc
  grep -q 'BinaryName = "/usr/bin/sysbox-runc"' "$host_k3s_containerd_conf_template"
  ! grep -q 'runtimes.sysrunc]' "$host_k3s_containerd_conf_template"
}

@test "same K3s handler configuration does not restart shared K3s" {
  restart_k3s() { printf 'restart\n' >> "$test_root/restarts"; }
  cat > "$host_k3s_containerd_conf_template" <<'EOF'
version = 3

[plugins.'io.containerd.cri.v1.runtime'.containerd.runtimes.runc]
  runtime_type = "io.containerd.runc.v2"

EOF
  config_k3s_containerd_for_sysrunc
  [ "$(wc -l < "$test_root/restarts")" -eq 1 ]
  config_k3s_containerd_for_sysrunc
  [ "$(wc -l < "$test_root/restarts")" -eq 1 ]
}

@test "runtime refresh deletes only sysrunc Pods on the target node" {
  NODE_NAME=server1
  cat > "$test_root/pods.json" <<'EOF'
{"items":[
  {"metadata":{"name":"old","namespace":"business"},"spec":{"nodeName":"server1","runtimeClassName":"sysbox-runc"}},
  {"metadata":{"name":"new","namespace":"integration"},"spec":{"nodeName":"server1","runtimeClassName":"sysrunc"}},
  {"metadata":{"name":"other-node","namespace":"integration"},"spec":{"nodeName":"server2","runtimeClassName":"sysrunc"}}
]}
EOF
  kubectl() {
    if [ "$1" = get ]; then
      cat "$test_root/pods.json"
    else
      printf '%s\n' "$*" >> "$test_root/deleted"
    fi
  }
  delete_sysrunc_pods
  [ "$(cat "$test_root/deleted")" = 'delete pod/new -n integration --grace-period=1 --wait=false' ]
}

@test "FS upgrade drain check ignores legacy Sysbox Pods" {
  NODE_NAME=server1
  kubectl() {
    cat <<'EOF'
{"items":[{"metadata":{"name":"business","namespace":"business"},"spec":{"nodeName":"server1","runtimeClassName":"sysbox-runc"}}]}
EOF
  }
  precheck_fs_upgrade() { fs_mounts_present=false; }
  systemctl() { return 0; }
  verify_legacy_fs_drained
}

@test "FS migration refuses to touch Sysbox Pods when no host sysrunc Pod exists" {
  NODE_NAME=server1
  host_run="$test_root/run"
  mkdir -p "$host_run"
  kubectl() {
    if [ "$1" = get ]; then
      cat <<'EOF'
{"items":[{"metadata":{"name":"business","namespace":"business"},"spec":{"nodeName":"server1","runtimeClassName":"sysbox-runc"}}]}
EOF
    else
      printf '%s\n' "$*" >> "$test_root/mutations"
    fi
  }
  run migrate_legacy_fs_pods
  [ "$status" -ne 0 ]
  [[ "$output" == *'refusing automatic migration'* ]]
  [ ! -e "$test_root/mutations" ]
}

@test "empty FS checkpoint does not trigger Pod migration" {
  host_run="$test_root/run"
  mkdir -p "$host_run/sysrunc"
  printf '%s\n' '{"Version":1,"Clean":false,"Containers":null}' > "$host_run/sysrunc/fs-restart.json"
  nsenter() { printf 'absent\n'; }
  systemctl() {
    if [ "$1" = show ]; then printf '0\n'; fi
    return 0
  }
  precheck_fs_upgrade
  [ "$legacy_fs_migration_required" = false ]
}

@test "live FD broker permits FS upgrade with an empty systemd FD store" {
  host_run="$test_root/run"
  mkdir -p "$host_run"
  nsenter() {
    case "$*" in
      *" sh -c "*) printf 'present\n' ;;
      *"cat /proc/123/cmdline"*) printf '/usr/bin/sysrunc-fs\000--session-recovery\000' ;;
      *"cat /proc/123/environ"*) printf 'SYSRUNC_FD_BROKER_SOCKET=/run/sysrunc/fd-broker.sock\000' ;;
      *"test -r /proc/123/environ"*|*"test -S /run/sysrunc/fd-broker.sock"*) return 0 ;;
      *) return 1 ;;
    esac
  }
  systemctl() {
    case "$*" in
      *"-p MainPID"*) if [[ "$*" == *sysrunc-fd-broker* ]]; then printf '234\n'; else printf '123\n'; fi ;;
      *"-p FileDescriptorStoreMax"*) printf '65536\n' ;;
      *"-p FileDescriptorStorePreserve"*) printf 'yes\n' ;;
      *"-p NFileDescriptorStore"*) printf '0\n' ;;
      *) return 0 ;;
    esac
  }
  fs_fd_broker_listener_count() { printf '89\n'; }

  precheck_fs_upgrade
  [ "$fs_mounts_present" = true ]
  [ "$legacy_fs_migration_required" = false ]

  fs_fd_broker_listener_count() { printf '0\n'; }
  run precheck_fs_upgrade
  [ "$status" -ne 0 ]
  [[ "$output" == *'FD broker has no retained seccomp listeners'* ]]

  systemctl() {
    if [[ "$*" == *"is-active --quiet sysrunc-fd-broker.service"* ]]; then return 1; fi
    case "$*" in
      *"-p MainPID"*) printf '123\n' ;;
      *"-p FileDescriptorStoreMax"*) printf '65536\n' ;;
      *"-p FileDescriptorStorePreserve"*) printf 'yes\n' ;;
      *"-p NFileDescriptorStore"*) printf '0\n' ;;
      *) return 0 ;;
    esac
  }
  run precheck_fs_upgrade
  [ "$status" -ne 0 ]
  [[ "$output" == *'expects FD broker but broker is unavailable'* ]]
}

@test "old FS with retained systemd listeners can enter first broker installation" {
  host_run="$test_root/run"
  mkdir -p "$host_run"
  nsenter() {
    case "$*" in
      *" sh -c "*) printf 'present\n' ;;
      *"cat /proc/123/cmdline"*) printf '/usr/bin/sysrunc-fs\000--session-recovery\000' ;;
      *"cat /proc/123/environ"*) printf 'PATH=/usr/bin\000' ;;
      *"test -r /proc/123/environ"*) return 0 ;;
      *) return 1 ;;
    esac
  }
  systemctl() {
    case "$*" in
      *"-p MainPID"*) printf '123\n' ;;
      *"-p FileDescriptorStoreMax"*) printf '65536\n' ;;
      *"-p FileDescriptorStorePreserve"*) printf 'yes\n' ;;
      *"-p NFileDescriptorStore"*) printf '89\n' ;;
      *) return 0 ;;
    esac
  }

  precheck_fs_upgrade
  [ "$fs_mounts_present" = true ]
  [ "$legacy_fs_migration_required" = false ]
}

@test "installer rejects an active wrapper with a failed FS or FD broker" {
  sysrunc_snapshotter_enabled=false
  local failed
  for failed in sysrunc-fd-broker.service sysrunc-fs.service; do
    systemctl() {
      if [[ "$1" == is-active && "$3" == "$failed" ]]; then
        return 3
      fi
      return 0
    }
    run start_sysrunc
    [ "$status" -ne 0 ]
    [[ "$output" == *"did not start"* ]]
  done
}

@test "installer checks the enabled snapshotter after FS startup" {
  sysrunc_snapshotter_enabled=true
  systemctl() {
    if [[ "$1" == is-active && "$3" == sysrunc-snapshotter.service ]]; then
      return 3
    fi
    return 0
  }
  run start_sysrunc
  [ "$status" -ne 0 ]
  [[ "$output" == *"sysrunc snapshotter did not start"* ]]
}

@test "installer accepts healthy components and skips a disabled snapshotter" {
  sysrunc_snapshotter_enabled=false
  systemctl() {
    if [[ "$1" == is-active && "$3" == sysrunc-snapshotter.service ]]; then
      return 3
    fi
    return 0
  }
  start_sysrunc

  sysrunc_snapshotter_enabled=true
  systemctl() { return 0; }
  start_sysrunc
}
