#!/bin/sh

# Experimental command-mode launcher for Sysrunc inside a non-systemd K3s pod.
set -eu

bin_dir="${SYSRUNC_INNER_BIN_DIR:-/opt/sysrunc/bin/generic}"
host_root="${SYSRUNC_INNER_HOST_ROOT:-/}"
mount_ns_pid="${SYSRUNC_INNER_MOUNT_NS_PID:-}"
enter_pid_ns="${SYSRUNC_INNER_ENTER_PID_NS:-false}"
config_template="${K3S_CONTAINERD_CONFIG_TEMPLATE:-/var/lib/rancher/k3s/agent/etc/containerd/config-v3.toml.tmpl}"
fs_mountpoint="${SYSRUNC_INNER_FS_MOUNTPOINT:-/var/lib/sysruncfs-inner}"
snapshotter_socket="${SYSRUNC_INNER_SNAPSHOTTER_SOCKET:-/run/sysrunc/sysrunc-snapshotter.sock}"
broker_socket="${SYSRUNC_INNER_FD_BROKER_SOCKET:-/run/sysrunc/fd-broker.sock}"
snapshotter_root="${SYSRUNC_INNER_SNAPSHOTTER_ROOT:-/var/lib/rancher/k3s/agent/containerd/io.containerd.snapshotter.v1.sysrunc}"
containerd_socket="${K3S_CONTAINERD_SOCKET:-/run/k3s/containerd/containerd.sock}"
pause_image="${K3S_PAUSE_IMAGE:-rancher/mirrored-pause:3.6}"
log_dir="${SYSRUNC_INNER_LOG_DIR:-/var/log}"
helper_dir="${SYSRUNC_HELPER_DIR:-/opt/sysrunc/bin/aux}"
daemon_cgroup="${SYSRUNC_INNER_DAEMON_CGROUP:-/sys/fs/cgroup/sysrunc-daemons}"
export PATH="$helper_dir:$bin_dir:$PATH"

# A nested-agent Pod has private mount and network namespaces, while the L2
# K3s/containerd process keeps the real /run sockets and Unix-socket namespace
# in PID 1. Join both before starting or checking daemons.
run_in_runtime_ns() {
	if [ -n "$mount_ns_pid" ]; then
		if [ "$enter_pid_ns" = "true" ]; then
			nsenter -m -n -p -r -t "$mount_ns_pid" -- "$@"
		else
			nsenter -m -n -t "$mount_ns_pid" -- "$@"
		fi
	else
		"$@"
	fi
}

runtime_shell() {
	if [ -n "$mount_ns_pid" ]; then
		program=$1
		shift
		if [ "$enter_pid_ns" = "true" ]; then
			nsenter -m -n -p -r -t "$mount_ns_pid" -- sh -ec "$program" sh "$@"
		else
			nsenter -m -n -t "$mount_ns_pid" -- sh -ec "$program" sh "$@"
		fi
	else
		program=$1
		shift
		sh -ec "$program" sh "$@"
	fi
}

# The installer agent is a DaemonSet Pod. Its image rollout must not kill the
# FUSE server holding existing workload mounts. Move each daemon before exec,
# so children inherit a cgroup outside the agent Pod's kill subtree.
start_runtime_daemon() {
	runtime_shell 'mkdir -p "$1" && test -w "$1/cgroup.procs"' "$daemon_cgroup" ||
		die "cannot prepare independent daemon cgroup $daemon_cgroup"
	if [ -n "$mount_ns_pid" ]; then
		if [ "$enter_pid_ns" = "true" ]; then
			exec nsenter -m -n -p -r -t "$mount_ns_pid" -- /bin/sh -ec '
				printf "%s\n" "$$" > "$1/cgroup.procs"
				shift
				exec "$@"
			' sh "$daemon_cgroup" "$@"
		else
			exec nsenter -m -n -t "$mount_ns_pid" -- /bin/sh -ec '
				printf "%s\n" "$$" > "$1/cgroup.procs"
				shift
				exec "$@"
			' sh "$daemon_cgroup" "$@"
		fi
	fi
	# Dash keeps the parent shell's $$ in a background function. Exec a fresh
	# shell so the PID written to cgroup.procs is the daemon's own process.
	exec /bin/sh -ec '
		printf "%s\n" "$$" > "$1/cgroup.procs"
		shift
		exec "$@"
	' sh "$daemon_cgroup" "$@"
}

die() {
	echo "ERROR: $*" >&2
	exit 1
}

socket_is_live() {
	runtime_shell '[ -S "$1" ] && awk -v socket="$1" '\''$4 == "00010000" && $8 == socket { found=1 } END { exit !found }'\'' /proc/net/unix' "$1"
}

daemon_is_live() {
	socket=$1
	pidfile=$2
	expected=$3
	runtime_shell '
		[ -S "$1" ] && [ -r "$2" ] || exit 1
		pid=$(cat "$2" 2>/dev/null || true)
		case "$pid" in ""|*[!0-9]*) exit 1 ;; esac
		[ -e "/proc/$pid/exe" ] || exit 1
		[ "$(basename "$(readlink "/proc/$pid/exe")" | sed "s/ (deleted)$//")" = "$3" ] || exit 1
		[ "$(readlink "/proc/$pid/ns/mnt")" = "$(readlink /proc/1/ns/mnt)" ] || exit 1
		[ "$(readlink "/proc/$pid/ns/net")" = "$(readlink /proc/1/ns/net)" ] || exit 1
		grep -Fq " $1" /proc/net/unix
	' "$socket" "$pidfile" "$expected"
}

# nsenter -p returns an outer (L1) PID to the launcher, while the daemon gets
# a different PID in the entered L2 PID namespace.  Find the actual daemon
# there instead of persisting the outer nsenter PID in a pidfile.
write_runtime_daemon_pid() {
	expected=$1
	pidfile=$2
	i=0
	while [ "$i" -lt 30 ]; do
		if runtime_shell '
			target_mnt=$(readlink /proc/1/ns/mnt)
			target_net=$(readlink /proc/1/ns/net)
			for proc in /proc/[0-9]*; do
				[ -e "$proc/exe" ] || continue
				[ "$(basename "$(readlink "$proc/exe" 2>/dev/null || true)" | sed "s/ (deleted)$//")" = "$1" ] || continue
				[ "$(readlink "$proc/ns/mnt" 2>/dev/null || true)" = "$target_mnt" ] || continue
				[ "$(readlink "$proc/ns/net" 2>/dev/null || true)" = "$target_net" ] || continue
				echo "${proc##*/}" >"$2"
				exit 0
			done
			exit 1
		' "$expected" "$pidfile"; then
			return 0
		fi
		i=$((i + 1))
		sleep 1
	done
	return 1
}

stop_daemon() {
	socket=$1
	pidfile=$2
	expected=$3
	runtime_shell '
		target_mnt=$(readlink /proc/1/ns/mnt)
		target_net=$(readlink /proc/1/ns/net)
		for proc in /proc/[0-9]*; do
			[ -e "$proc/exe" ] || continue
			[ "$(basename "$(readlink "$proc/exe" 2>/dev/null || true)" | sed "s/ (deleted)$//")" = "$3" ] || continue
			# The broker uses the same executable but must outlive an FS
			# manager replacement.
			if [ "$3" = sysrunc-fs ] && tr "\000" " " <"$proc/cmdline" | grep -Fq -- --fd-broker; then continue; fi
			[ "$(readlink "$proc/ns/mnt" 2>/dev/null || true)" = "$target_mnt" ] || continue
			[ "$(readlink "$proc/ns/net" 2>/dev/null || true)" = "$target_net" ] || continue
			kill "${proc##*/}" 2>/dev/null || true
		done
		rm -f "$1" "$2"
	' "$socket" "$pidfile" "$expected"
}

stop_broker() {
	runtime_shell '
		target_mnt=$(readlink /proc/1/ns/mnt)
		target_net=$(readlink /proc/1/ns/net)
		for proc in /proc/[0-9]*; do
			[ -e "$proc/exe" ] || continue
			[ "$(basename "$(readlink "$proc/exe" 2>/dev/null || true)" | sed "s/ (deleted)$//")" = sysrunc-fs ] || continue
			tr "\000" " " <"$proc/cmdline" | grep -Fq -- --fd-broker || continue
			[ "$(readlink "$proc/ns/mnt" 2>/dev/null || true)" = "$target_mnt" ] || continue
			[ "$(readlink "$proc/ns/net" 2>/dev/null || true)" = "$target_net" ] || continue
			kill "${proc##*/}" 2>/dev/null || true
		done
		rm -f "$1"
	' "$broker_socket"
}

if [ "${1:-}" = "--stop-daemons" ]; then
	stop_daemon /run/sysrunc/sysfs.sock /run/sysrunc/sysfs.pid sysrunc-fs
	stop_broker
	stop_daemon "$snapshotter_socket" /run/sysrunc/sysrunc-snapshotter.pid sysrunc-snapshotter
	runtime_shell '
		i=0
		while [ -d "$1" ] && grep -q . "$1/cgroup.procs" && [ "$i" -lt 30 ]; do
			i=$((i + 1))
			sleep 1
		done
		rmdir "$1" 2>/dev/null || true
	' "$daemon_cgroup"
	exit 0
fi

runtime_binary=$bin_dir/sysrunc
default_runtime_binary_line=
upstream_runtime=${SYSRUNC_OCI_UPSTREAM_RUNTIME:-}
if [ -n "$upstream_runtime" ]; then
	case "$upstream_runtime" in
		/*) ;;
		*) die "SYSRUNC_OCI_UPSTREAM_RUNTIME must be an absolute path" ;;
	esac
	[ -x "$upstream_runtime" ] || die "upstream OCI runtime is not executable: $upstream_runtime"
	[ "$(cat "$bin_dir/sysrunc-oci-runtime.runtime" 2>/dev/null)" = "$upstream_runtime" ] ||
		die "OCI adapter runtime selection is missing from release"
	runtime_binary=$bin_dir/sysrunc-oci-runtime
	# Privileged L1 sandboxes need the adapter's nested sysfs bind fallback.
	# They retain overlayfs and the unchanged upstream OCI runtime.
	default_runtime_binary_line="  BinaryName = \"$runtime_binary\""
fi

snapshotter_is_live() {
	# The socket and snapshotter RPC remain valid when the agent Pod is
	# recreated. A pidfile can be stale across K3s and agent restarts.
	socket_is_live "$snapshotter_socket" || return 1
	# An empty namespace returns this exact gRPC NotFound response; unlike a
	# transport failure it confirms the snapshotter is serving requests.
	reply=$(run_in_runtime_ns /proc/1/root/bin/ctr \
		--address "$snapshotter_socket" --timeout 3s snapshots ls 2>&1) ||
		printf '%s\n' "$reply" | grep -Fxq 'ctr: bucket does not exist: not found'
}

wait_for_socket() {
	pid=$1
	socket=$2
	log=$3
	i=0
	while [ "$i" -lt 30 ]; do
		socket_is_live "$socket" && return 0
		# When entering an L2 PID namespace, $pid is the outer nsenter
		# process and is not meaningful inside the target namespace.  The
		# socket probe remains authoritative until daemon_live validates the
		# daemon's real target-namespace PID.
		if [ "$enter_pid_ns" != "true" ]; then
			run_in_runtime_ns kill -0 "$pid" 2>/dev/null || die "Sysrunc daemon exited; see $log"
		fi
		i=$((i + 1))
		sleep 1
	done
	die "timed out waiting for $socket"
}

wait_for_snapshotter() {
	pid=$1
	log=$2
	i=0
	while [ "$i" -lt 30 ]; do
		snapshotter_is_live && return 0
		if [ "$enter_pid_ns" != "true" ]; then
			run_in_runtime_ns kill -0 "$pid" 2>/dev/null || die "Sysrunc snapshotter exited; see $log"
		fi
		i=$((i + 1))
		sleep 1
	done
	die "timed out waiting for $snapshotter_socket"
}

for binary in sysrunc sysrunc-fs sysrunc-snapshotter rsync fusermount3 fuse-overlayfs; do
	[ -x "$bin_dir/$binary" ] || die "inner K3s Sysrunc binary is missing: $bin_dir/$binary"
done
[ -c /dev/fuse ] || die "inner K3s Sysrunc requires a /dev/fuse device"

# The rancher/k3s image keeps its iptables and modprobe helpers under
# /bin/aux, outside PATH. CKM bootstrap images carry that directory under
# /opt/sysrunc/bin/aux; retain /bin/aux as a compatibility fallback. Copy
# resolved helpers into the shared inner bin so kube-proxy and sysrunc-fs see
# stable commands in the L1 rootfs.
mkdir -p "$host_root/usr/sbin" "$host_root/usr/bin"
if [ -e "$helper_dir/modprobe" ]; then
	install -m 0755 "$(readlink -f "$helper_dir/modprobe")" "$bin_dir/kmod"
	ln -sf "$bin_dir/kmod" "$host_root/usr/sbin/modprobe"
	ln -sf "$bin_dir/kmod" "$host_root/usr/bin/modprobe"
fi
if [ -e "$helper_dir/iptables-nft" ]; then
	# Do not copy k3s' iptables-detect.sh wrapper. It rewrites links in its
	# own directory and recursively invokes itself when relocated. Install the
	# real xtables multi-call binary under each command basename instead.
	iptables_backend="$(readlink -f "$helper_dir/iptables-nft")"
	for utility in \
		iptables ip6tables iptables-restore iptables-save ip6tables-restore ip6tables-save \
		iptables-nft iptables-nft-restore iptables-nft-save \
		ip6tables-nft ip6tables-nft-restore ip6tables-nft-save \
		iptables-legacy iptables-legacy-restore iptables-legacy-save \
		ip6tables-legacy ip6tables-legacy-restore ip6tables-legacy-save; do
		[ -e "$helper_dir/$utility" ] || continue
		install -m 0755 "$iptables_backend" "$bin_dir/$utility"
		ln -sf "$bin_dir/$utility" "$host_root/usr/sbin/$utility"
		ln -sf "$bin_dir/$utility" "$host_root/usr/bin/$utility"
	done
fi
# Tools the nested runtime invokes from inside the K3s rootfs: the FS process's
# preflight and containerd's fuse3 mount helper resolve them from the node
# root, not from this installer container.
for dependency in modprobe iptables; do
	if [ ! -e "$host_root/usr/bin/$dependency" ] && [ ! -e "$host_root/usr/sbin/$dependency" ]; then
		for src in "$bin_dir/$dependency" "$helper_dir/$dependency"; do
			if [ -x "$src" ]; then
				ln -sf "$src" "$host_root/usr/bin/$dependency"
				break
			fi
		done
	fi
	if [ ! -e "$host_root/usr/bin/$dependency" ] && [ ! -e "$host_root/usr/sbin/$dependency" ]; then
		die "inner K3s Sysrunc requires $dependency in the K3s rootfs"
	fi
done
# Always select the bundled static FUSE helpers. A stale dynamic helper in a
# persistent L1 rootfs can pass the executable check but fail at invocation
# because the minimal K3s image has no glibc loader.
ln -sf "$bin_dir/fusermount3" "$host_root/usr/bin/fusermount3"
ln -sf "$bin_dir/fuse-overlayfs" "$host_root/usr/bin/fuse-overlayfs"

# Minimal K3s images don't ship the generic mount helper used by containerd's
# fuse3 snapshot mounts. Translate its fixed mount-helper arguments to the
# fuse-overlayfs CLI already present in the K3s image.
if [ ! -x "$bin_dir/mount.fuse3" ]; then
	cat >"$bin_dir/mount.fuse3" <<'EOF'
#!/bin/sh
set -eu

[ "$#" -ge 2 ] || exit 1
target=$2
shift 2
options=
while [ "$#" -gt 0 ]; do
	case "$1" in
		-o)
			[ "$#" -ge 2 ] || exit 1
			if [ -n "$options" ]; then
				options="$options,$2"
			else
				options=$2
			fi
			shift 2
			;;
		-t)
			[ "$#" -ge 2 ] || exit 1
			shift 2
			;;
		*)
			exit 1
			;;
	esac
done
[ -n "$options" ] || exit 1
exec fuse-overlayfs -o "$options" "$target"
EOF
	chmod 0755 "$bin_dir/mount.fuse3"
fi
mkdir -p "$host_root/usr/local/bin"
ln -sf "$bin_dir/mount.fuse3" "$host_root/usr/local/bin/mount.fuse3"
ln -sf "$bin_dir/rsync" "$host_root/usr/local/bin/rsync"
# The minimal K3s rootfs does not carry kmod, but the FS preflight
# requires modprobe to be discoverable in the runtime mount namespace. Keep a
# copy in the shared inner bin directory and expose it through both standard
# lookup locations in the L2 root.
# Persistent rootfs layers may carry an opaque /usr/local directory from an
# earlier container incarnation. Keep the host dependency visible through the
# stable /usr/bin path used by the FS preflight check as well.
mkdir -p "$host_root/usr/bin"
ln -sf "$bin_dir/rsync" "$host_root/usr/bin/rsync"
ln -sf "$bin_dir/mount.fuse3" "$host_root/usr/bin/mount.fuse3"

run_in_runtime_ns mkdir -p /run/sysrunc "$fs_mountpoint" "$snapshotter_root" "$(dirname "$config_template")" "$log_dir"
# The outer PoC node can reserve a large fraction of its disk. Keep the inner
# kubelet's eviction threshold below the usable space so the nested runtime
# test is not evicted before runc is exercised.
mkdir -p /var/lib/rancher/k3s/agent/etc/kubelet.conf.d
cat >/var/lib/rancher/k3s/agent/etc/kubelet.conf.d/99-sysrunc-inner-eviction.conf <<EOF
apiVersion: kubelet.config.k8s.io/v1beta1
kind: KubeletConfiguration
evictionHard:
  nodefs.available: 1Gi
  imagefs.available: 1Gi
evictionMinimumReclaim:
  nodefs.available: 1Gi
  imagefs.available: 1Gi
EOF
# rancher/k3s images expose only PRETTY_NAME in /etc/os-release. Sysrunc needs
# an ID to select the generic kernel-header path.
if ! grep -q '^ID=' "$host_root/etc/os-release" 2>/dev/null; then
	mkdir -p "$host_root/usr/lib"
	echo 'ID=k3s' >"$host_root/usr/lib/os-release"
fi
rm -f "$bin_dir/sysrunc-nested" "$bin_dir/sysrunc.real"
cat >"$config_template" <<EOF
# Managed by Sysrunc nested runtime. Remove only after the L1 Sysrunc chart is uninstalled.
version = 3
imports = ["/var/lib/rancher/k3s/agent/etc/containerd/config-v3.toml.d/*.toml"]
root = "/var/lib/rancher/k3s/agent/containerd"
state = "/run/k3s/containerd"

[proxy_plugins."sysrunc"]
  type = "snapshot"
  address = "$snapshotter_socket"
  capabilities = ["remap-ids"]

[grpc]
  address = "/run/k3s/containerd/containerd.sock"

[plugins.'io.containerd.internal.v1.opt']
  path = "/var/lib/rancher/k3s/agent/containerd"

[plugins.'io.containerd.grpc.v1.cri']
  stream_server_address = "127.0.0.1"
  stream_server_port = "10010"

[plugins.'io.containerd.cri.v1.runtime']
  enable_selinux = false

{{- if or .NodeConfig.AgentConfig.CNIBinDir .NodeConfig.AgentConfig.CNIConfDir }}
[plugins.'io.containerd.cri.v1.runtime'.cni]
  {{ with .NodeConfig.AgentConfig.CNIBinDir }}bin_dirs = [{{ printf "%q" . }}]{{ end }}
  {{ with .NodeConfig.AgentConfig.CNIConfDir }}conf_dir = {{ printf "%q" . }}{{ end }}
{{ end }}

[plugins.'io.containerd.cri.v1.images']
  snapshotter = "overlayfs"
  sandbox_image = "$pause_image"
  disable_snapshot_annotations = false
  use_local_image_pull = true

# CRI uses this mapping to report the sysrunc snapshotter filesystem path in
# writable-layer stats. Without it, fresh K3s nodes return an empty mountpoint.
[plugins.'io.containerd.cri.v1.images'.runtime_platforms.sysrunc]
  snapshotter = "sysrunc"

[plugins.'io.containerd.cri.v1.images'.pinned_images]
  sandbox = "$pause_image"

[plugins.'io.containerd.cri.v1.runtime'.containerd.runtimes.runc]
  runtime_type = "io.containerd.runc.v2"
  snapshotter = "overlayfs"

[plugins.'io.containerd.cri.v1.runtime'.containerd.runtimes.runc.options]
  SystemdCgroup = false
$default_runtime_binary_line

[plugins.'io.containerd.cri.v1.runtime'.containerd.runtimes.sysrunc]
  runtime_type = "io.containerd.runc.v2"
  snapshotter = "sysrunc"
  pod_annotations = ["sysrunc.io/rootfs-rw-layer", "sysrunc.io/rootfs-specialmounts", "sysrunc.io/fs", "sysrunc.io/ticker"]

[plugins.'io.containerd.cri.v1.runtime'.containerd.runtimes.sysrunc.options]
  SystemdCgroup = false
  BinaryName = "$runtime_binary"

[plugins.'io.containerd.cri.v1.images'.registry]
  config_path = "/var/lib/rancher/k3s/agent/etc/containerd/certs.d"
EOF

# The Chart agent first prepares the filesystem and template, then restarts
# K3s. Until that restart, containerd cannot serve the new proxy snapshotter.
if [ "${SYSRUNC_INNER_CONFIG_ONLY:-false}" = "true" ]; then
	exit 0
fi

managed_pids=
managed_sockets=
start_full_daemons="${SYSRUNC_INNER_START_DAEMONS:-true}"
if [ "$start_full_daemons" = "true" ]; then
	if ! socket_is_live "$broker_socket"; then
		if daemon_is_live /run/sysrunc/sysfs.sock /run/sysrunc/sysfs.pid sysrunc-fs; then
			die "FD broker disappeared while FS is live; restart CKM K3s before replacing the broker"
		fi
		runtime_shell 'rm -f "$1"' "$broker_socket"
		start_runtime_daemon "$bin_dir/sysrunc-fs" --fd-broker "$broker_socket" >"$log_dir/sysrunc-fd-broker.log" 2>&1 &
		pid=$!
		managed_pids="$managed_pids $pid"
		managed_sockets="$managed_sockets $broker_socket"
		wait_for_socket "$pid" "$broker_socket" "$log_dir/sysrunc-fd-broker.log"
	fi
	if ! daemon_is_live /run/sysrunc/sysfs.sock /run/sysrunc/sysfs.pid sysrunc-fs; then
		stop_daemon /run/sysrunc/sysfs.sock /run/sysrunc/sysfs.pid sysrunc-fs
	fi
fi
if ! snapshotter_is_live; then
	stop_daemon "$snapshotter_socket" /run/sysrunc/sysrunc-snapshotter.pid sysrunc-snapshotter
fi
if ! daemon_is_live /run/sysrunc/sysfs.sock /run/sysrunc/sysfs.pid sysrunc-fs; then
	if [ "$start_full_daemons" != "true" ]; then
		:
	else
	SYSRUNC_FD_BROKER_SOCKET="$broker_socket" start_runtime_daemon "$bin_dir/sysrunc-fs" --session-recovery --mountpoint "$fs_mountpoint" >"$log_dir/sysrunc-fs.log" 2>&1 &
	pid=$!
	managed_pids="$managed_pids $pid"
	managed_sockets="$managed_sockets /run/sysrunc/sysfs.sock"
	wait_for_socket "$pid" /run/sysrunc/sysfs.sock "$log_dir/sysrunc-fs.log"
	fi
fi
if ! snapshotter_is_live; then
	start_snapshotter() {
		# Replace the launcher shell with the real process. This is important
		# when containerd is still booting: the pidfile is written before the
		# socket appears, so the PID must remain the snapshotter PID after the
		# wait rather than a short-lived helper shell.
		start_runtime_daemon "$bin_dir/sysrunc-snapshotter" --socket "$snapshotter_socket" \
			--root "$snapshotter_root" --containerd-socket "$containerd_socket"
	}
	# K3s creates its containerd socket only after this launcher returns. Start
	# the snapshotter in the background in that first-boot path; on subsequent
	# invocations (for example the standalone nested Chart agent) it starts
	# immediately and is checked before returning.
	if ! socket_is_live "$containerd_socket"; then
		(
			i=0
			while [ "$i" -lt 120 ] && ! socket_is_live "$containerd_socket"; do
				i=$((i + 1))
				sleep 1
			done
			socket_is_live "$containerd_socket" || exit 1
			start_snapshotter
		) >"$log_dir/sysrunc-snapshotter.log" 2>&1 &
	else
		start_snapshotter >"$log_dir/sysrunc-snapshotter.log" 2>&1 &
	fi
	pid=$!
	# The socket/RPC probe above is authoritative for snapshotter; do not write
	# the L1 nsenter PID into an L2 pidfile.
	write_runtime_daemon_pid sysrunc-snapshotter /run/sysrunc/sysrunc-snapshotter.pid || true
	managed_pids="$managed_pids $pid"
	managed_sockets="$managed_sockets $snapshotter_socket"
	if socket_is_live "$containerd_socket"; then
		wait_for_snapshotter "$pid" "$log_dir/sysrunc-snapshotter.log"
	fi
fi

if [ "${SYSRUNC_INNER_KEEPALIVE:-false}" = "true" ]; then
	cleanup() {
		status=$?
		trap - EXIT TERM INT
		for pid in $managed_pids; do
			kill "$pid" 2>/dev/null || true
		done
		wait 2>/dev/null || true
		for socket in $managed_sockets; do
			runtime_shell 'rm -f "$1"' "$socket"
		done
		runtime_shell 'rm -f "$1"' /run/sysrunc/sysrunc-snapshotter.pid
		exit "$status"
	}
	trap cleanup EXIT
	trap 'exit 0' TERM INT
	health_failures=0
	while :; do
		health_ok=true
		for pid in $managed_pids; do
			kill -0 "$pid" 2>/dev/null || health_ok=false
		done
		daemon_is_live /run/sysrunc/sysfs.sock /run/sysrunc/sysfs.pid sysrunc-fs || health_ok=false
		snapshotter_is_live || health_ok=false
		if [ "$health_ok" = true ]; then
			health_failures=0
		else
			health_failures=$((health_failures + 1))
			echo "WARN: nested Sysrunc daemon health check failed ($health_failures/6)" >&2
			[ "$health_failures" -lt 6 ] || die "nested Sysrunc daemon health check failed repeatedly"
		fi
		sleep 5 &
		wait $!
	done
fi
