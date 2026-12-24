#!/bin/bash

#
# Copyright 2019-2023 Nestybox, Inc.
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#    https://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.
#

#
# Script to install or remove Sysrunc  on a Kubernetes node.
# The script assumes it will run inside the sysrunc deploy daemonset container,
# and that the host root is mounted at /host in the container. The script
# requires full root privileges on the host (e.g., CAP_SYS_ADMIN + write access
# to /proc) in order to install Sysrunc on it.
#
# Note: inspired by kata-deploy (github.com/kata-containers/packaging/tree/master/kata-deploy)
#

set -o errexit
set -o pipefail
set -o nounset

# 服务显示名称。
sysrunc_edition="Sysrunc"
# The Sysrunc version to install; append "-0" if it doesn't have a patch number.
sysrunc_version=$(echo "$SYSRUNC_VERSION" | sed '/-[0-9]/!s/.*/&-0/')

# Optional extra arguments for the Sysrunc systemd units.
SYSRUNC_FS_CONFIG="${SYSRUNC_FS_CONFIG:-}"
sysrunc_upstream_runtime="${SYSRUNC_OCI_UPSTREAM_RUNTIME:-}"
SYSRUNC_ADMISSION_NAMESPACE="${SYSRUNC_ADMISSION_NAMESPACE:-${POD_NAMESPACE:-kube-system}}"
SYSRUNC_ADMISSION_WEBHOOK_NAME="${SYSRUNC_ADMISSION_WEBHOOK_NAME:-sysrunc-webhook-mutator}"
SYSRUNC_ADMISSION_CA_SECRET_NAME="${SYSRUNC_ADMISSION_CA_SECRET_NAME:-sysrunc-admission-webhook-ca}"
SYSRUNC_ADMISSION_TLS_SECRET_NAME="${SYSRUNC_ADMISSION_TLS_SECRET_NAME:-sysrunc-admission-webhook-tls}"
SYSRUNC_ADMISSION_LEASE_NAME="${SYSRUNC_ADMISSION_LEASE_NAME:-sysrunc-admission-webhook-init}"

# The daemonset Dockerfile places sysrunc artifacts here
sysrunc_artifacts="/opt/sysrunc"

# The daemonset mounts the host root at /host.
host_systemd="/host/lib/systemd/system"
host_bin="/host/usr/bin"
host_local_bin="/host/usr/local/bin"
host_etc="/host/etc"
host_containerd_conf_file="${host_etc}/containerd/config.toml"
host_containerd_conf_file_backup="${host_containerd_conf_file}.orig"
host_run="/host/run"
host_var_lib="/host/var/lib"
host_k3s_containerd_conf_dir="${host_var_lib}/rancher/k3s/agent/etc/containerd"
host_k3s_containerd_conf_template="${host_k3s_containerd_conf_dir}/config-v3.toml.tmpl"
host_k3s_containerd_conf_template_backup="${host_k3s_containerd_conf_template}.orig"
host_k3s_containerd_conf_template_absent="${host_k3s_containerd_conf_template_backup}.absent"
host_var_lib_sysrunc_deploy_k8s="${host_var_lib}/sysrunc-deploy-k8s"
sysrunc_route_state="${host_var_lib_sysrunc_deploy_k8s}/runtime-routes.json"
sysrunc_route_pending="${host_var_lib_sysrunc_deploy_k8s}/runtime-routes.pending.json"

# Installation flags
do_sysrunc_install="true"
do_sysrunc_update="false"
do_sysrunc_pod_refresh="false"
sysrunc_artifact_needs_pod_refresh="false"
sysrunc_install_in_progress="false"
sysrunc_snapshotter_enabled="true"
fs_mounts_present="false"

#
# Sysrunc Installation Functions
#

function get_artifacts_dir() {
	printf '%s/bin/generic\n' "$sysrunc_artifacts"
}

function copy_sysrunc_to_host() {

	local artifacts_dir=$(get_artifacts_dir)
	local name
	validate_upstream_runtime

	# Replace binaries atomically. A direct cp can fail with ETXTBSY while the
	# current executable is mapped by a running Sysrunc service.
	install_host_binary "${artifacts_dir}/sysrunc-fs" "${host_bin}/sysrunc-fs"
	install_host_binary "${artifacts_dir}/sysrunc-fd-broker" "${host_bin}/sysrunc-fd-broker"
	install_host_binary "${artifacts_dir}/sysrunc" "${host_bin}/sysrunc"
	for name in sysrunc-runtime-config sysrunc-oci-runtime sysrunc-oci-prep sysrunc-oci-hook; do
		install_host_binary "${artifacts_dir}/${name}" "${host_bin}/${name}"
	done
	if [[ "$sysrunc_upstream_runtime" == "${host_bin#/host}/sysrunc" && -s "$sysrunc_route_pending" ]]; then
		nsenter -t 1 -m -p -r -- "$sysrunc_config_tool" --multi --config "$sysrunc_source_config" \
			--upstream "$sysrunc_upstream_runtime" --state "${sysrunc_route_state#/host}" \
			--format routes >"$sysrunc_route_pending.tmp" || die "cannot finalize packaged OCI runtime route"
		mv "$sysrunc_route_pending.tmp" "$sysrunc_route_pending"
	fi
	if [[ -s "$sysrunc_route_pending" ]]; then
		while IFS=$'\t' read -r wrapper upstream; do
			[[ "$wrapper" == "${host_bin#/host}/sysrunc-oci-runtime-"* && "$upstream" == /* ]] || die "invalid OCI handler route"
			install_host_binary "${artifacts_dir}/sysrunc-oci-runtime" "${host_etc%/etc}${wrapper}"
			printf '%s\n' "$upstream" >"${host_etc%/etc}${wrapper}.runtime"
		done < <(jq -r '.routes[] | [.wrapper, .upstream] | @tsv' "$sysrunc_route_pending")
	fi
	install_host_binary "${artifacts_dir}/sysrunc-admission" "${host_bin}/sysrunc-admission"
	if [[ "${sysrunc_snapshotter_enabled}" == "true" ]]; then
		install_host_binary "${artifacts_dir}/sysrunc-snapshotter" "${host_bin}/sysrunc-snapshotter"
	fi
	if [[ -n "${sysrunc_upstream_runtime}" ]]; then
		printf '%s\n' "${sysrunc_upstream_runtime}" >"${host_bin}/sysrunc-oci-runtime.runtime"
	else
		rm -f "${host_bin}/sysrunc-oci-runtime.runtime"
	fi

	# Keep track of the sysrunc version installed on the host (upgrade purposes).
	echo "${sysrunc_version}" >${host_var_lib_sysrunc_deploy_k8s}/sysrunc_installed_version
	echo "${sysrunc_snapshotter_enabled}" >${host_var_lib_sysrunc_deploy_k8s}/sysrunc_snapshotter_enabled
	printf '%s\n' "${sysrunc_upstream_runtime}" >"${host_var_lib_sysrunc_deploy_k8s}/sysrunc_oci_upstream_runtime"
	printf '%s\n' "${sysrunc_source_config:-}" >"${host_var_lib_sysrunc_deploy_k8s}/containerd_config_path"
}

function validate_upstream_runtime() {
	if [[ -n "${sysrunc_upstream_runtime}" ]]; then
		[[ "${sysrunc_upstream_runtime}" == /* && "${sysrunc_upstream_runtime}" != *$'\n'* && "${sysrunc_upstream_runtime}" != *$'\r'* ]] ||
			die "SYSRUNC_OCI_UPSTREAM_RUNTIME must be one absolute path"
		if [[ "${sysrunc_upstream_runtime}" == "${host_bin#/host}/sysrunc" ]]; then
			[[ -x "$(get_artifacts_dir)/sysrunc" ]] ||
				die "packaged upstream runc is not executable"
			return
		fi
		[[ -x "${host_etc%/etc}${sysrunc_upstream_runtime}" ]] ||
			die "upstream OCI runtime is not executable on host: ${sysrunc_upstream_runtime}"
	fi
}

function install_host_binary() {
	local source="$1"
	local destination="$2"
	local temporary="${destination}.new.$$"

	install -m 0755 "${source}" "${temporary}"
	mv -f "${temporary}" "${destination}"
}

function rm_sysrunc_from_host() {
	# Existing containerd shims can still invoke their original wrapper after
	# the CRI config is restored. Keep wrapper copies and their helpers until
	# those containers are gone; a future install can replace them atomically.
	local retain_oci_wrappers=false
	[[ ! -s "$sysrunc_route_state" ]] || retain_oci_wrappers=true
	rm -f "${host_bin}/sysrunc-fs"
	rm -f "${host_bin}/sysrunc-fd-broker"
	rm -f "${host_bin}/sysrunc"
	rm -f "${host_bin}/sysrunc-runtime-config"
	if [[ "$retain_oci_wrappers" == false ]]; then
		rm -f "${host_bin}/sysrunc-oci-runtime" "${host_bin}/sysrunc-oci-prep" "${host_bin}/sysrunc-oci-hook" "${host_bin}/sysrunc-oci-runtime.runtime"
	fi
	rm -f "${host_bin}/sysrunc-snapshotter"
	rm -f "${host_bin}/sysrunc-admission"

	rm -f "${host_var_lib_sysrunc_deploy_k8s}/sysrunc_installed_version"
	rm -f "${host_var_lib_sysrunc_deploy_k8s}/sysrunc_snapshotter_enabled"
	rm -f "${host_var_lib_sysrunc_deploy_k8s}/sysrunc_oci_upstream_runtime"
	rm -f "${host_var_lib_sysrunc_deploy_k8s}/sysrunc_default_runc_systemd"
	rm -f "${host_var_lib_sysrunc_deploy_k8s}/sysrunc_default_runc_rootfs"
}


# Update Sysrunc's systemd unit files with the received configMap configuration
# corresponding to the sysrunc-fs service.
function config_sysrunc() {
	if [[ "${sysrunc_snapshotter_enabled}" != "true" ]]; then
		sed -i 's/ sysrunc-snapshotter.service//g' ${sysrunc_artifacts}/systemd/sysrunc.service
		sed -i 's@ && /usr/bin/sysrunc-snapshotter --version@@' ${sysrunc_artifacts}/systemd/sysrunc.service
	fi

	if [ -n "$SYSRUNC_FS_CONFIG" ]; then
		sed -i "/^ExecStart=/ s|/usr/bin/sysrunc-fs|/usr/bin/sysrunc-fs ${SYSRUNC_FS_CONFIG}|" ${sysrunc_artifacts}/systemd/sysrunc-fs.service
	fi
}

function config_sysrunc_needrestart() {
	# needrestart can restart services during an unrelated apt transaction.
	# The broker owns live seccomp listener FDs, which cannot be recreated if
	# that process is restarted independently of its containers.
	mkdir -p "${host_etc}/needrestart/conf.d"
	cat > "${host_etc}/needrestart/conf.d/sysrunc-fd-broker.conf" <<'EOF'
# Preserve live seccomp listener FDs across unrelated package upgrades.
$nrconf{override_rc}->{qr(^sysrunc-fd-broker\.service$)} = 0;
EOF
}

function copy_sysrunc_config_to_host() {
	cp "${sysrunc_artifacts}/systemd/sysrunc.service" "${host_systemd}/sysrunc.service"
	cp "${sysrunc_artifacts}/systemd/sysrunc-fs.service" "${host_systemd}/sysrunc-fs.service"
	cp "${sysrunc_artifacts}/systemd/sysrunc-fd-broker.service" "${host_systemd}/sysrunc-fd-broker.service"
	if [[ "${sysrunc_snapshotter_enabled}" == "true" ]]; then
		cp "${sysrunc_artifacts}/systemd/sysrunc-snapshotter.service" "${host_systemd}/sysrunc-snapshotter.service"
	else
		rm -f "${host_systemd}/sysrunc-snapshotter.service"
	fi
	systemctl daemon-reload
	systemctl enable sysrunc.service || true
	systemctl enable sysrunc-fs.service || true
	systemctl enable sysrunc-fd-broker.service || true
	if [[ "${sysrunc_snapshotter_enabled}" == "true" ]]; then
		systemctl enable sysrunc-snapshotter.service || true
	fi
}

function rm_systemd_units_from_host() {
	systemctl stop sysrunc-fd-broker.service || true
	systemctl disable sysrunc-fd-broker.service || true
	rm -f "${host_etc}/needrestart/conf.d/sysrunc-fd-broker.conf"
	rm -f "${host_systemd}/sysrunc.service"
	rm -f "${host_systemd}/sysrunc-fs.service"
	rm -f "${host_systemd}/sysrunc-fd-broker.service"
	rm -f "${host_systemd}/sysrunc-snapshotter.service"
	systemctl daemon-reload
}

function start_sysrunc() {
	echo "Starting $sysrunc_edition ..."
	systemctl restart sysrunc
	systemctl is-active --quiet sysrunc || die "sysrunc wrapper did not start"
	# The wrapper can remain active when a wanted component fails. Do not
	# report an upgrade as successful or refresh Pods without a working FS.
	systemctl is-active --quiet sysrunc-fd-broker.service || die "sysrunc FD broker did not start"
	systemctl is-active --quiet sysrunc-fs.service || die "sysrunc-fs did not start"
	if [[ "${sysrunc_snapshotter_enabled}" == "true" ]]; then
		systemctl is-active --quiet sysrunc-snapshotter.service || die "sysrunc snapshotter did not start"
	fi
}

function stop_sysrunc() {
	if systemctl is-active --quiet sysrunc || systemctl is-enabled --quiet sysrunc; then
		echo "Stopping $sysrunc_edition ..."
		systemctl stop sysrunc
	fi
}

# Newer distributions confine fusermount3 separately from sysrunc-fs.
function config_sysrunc_apparmor() {
	local profile="${host_etc}/apparmor.d/fusermount3"
	local local_rules="${host_etc}/apparmor.d/local/fusermount3"
	if [[ ! -f "$profile" || -e "${host_etc}/apparmor.d/disable/fusermount3" ]]; then
		return
	fi
	if ! nsenter -t 1 -m -u -i -n -p --root -- sh -c 'test "$(cat /sys/module/apparmor/parameters/enabled 2>/dev/null)" = Y'; then
		return
	fi

	echo "Configuring fusermount3 AppArmor rules for Sysrunc ..."
	mkdir -p "$(dirname "$local_rules")"
	local rule
	while IFS= read -r rule; do
		if ! grep -qxF -- "$rule" "$local_rules" 2>/dev/null; then
			printf '\n%s\n' "$rule" >> "$local_rules"
		fi
	done <<'EOF'
mount fstype=fuse options=(rw,nosuid,nodev) sysruncfs -> /var/lib/sysruncfs/*/,
umount /var/lib/sysruncfs/*/,
EOF
	# Reload even on a retry after a previous parser failure.
	nsenter -t 1 -m -u -i -n -p --root -- apparmor_parser -r /etc/apparmor.d/fusermount3
}

function install_sysrunc() {
	validate_upstream_runtime
	# Sysrunc could potentially be already installed (during upgrades),
	# so stop it first to ensure that copy instructions below can
	# succeed.
	stop_sysrunc

	echo "Installing $sysrunc_edition on host ..."
	config_sysrunc
	copy_sysrunc_config_to_host
	copy_sysrunc_to_host
	migrate_running_broker_fdstore
	start_sysrunc
}

function active_fs_fd_broker() {
	local broker_pid
	systemctl is-active --quiet sysrunc-fd-broker.service || return 1
	broker_pid=$(systemctl show sysrunc-fd-broker.service -p MainPID --value) || return 1
	[[ "$broker_pid" =~ ^[1-9][0-9]*$ ]] || return 1
	nsenter -t 1 -m -p -r -- test -S /run/sysrunc/fd-broker.sock
}

function fs_fd_broker_listener_count() {
	local broker_pid
	broker_pid=$(systemctl show sysrunc-fd-broker.service -p MainPID --value) || return 1
	[[ "$broker_pid" =~ ^[1-9][0-9]*$ ]] || return 1
	nsenter -t 1 -m -p -r -- sh -c '
		count=0
		for fd in "/proc/$1"/fd/*; do
			if [ "$(readlink "$fd" 2>/dev/null)" = "anon_inode:seccomp notify" ]; then
				count=$((count + 1))
			fi
		done
		printf "%s\n" "$count"
	' sh "$broker_pid"
}

function migrate_running_broker_fdstore() {
	# The old broker remains active while the wrapper and FS are stopped.
	# Copy its live listeners into the newly configured systemd FD store
	# before restarting it with the new binary. Do not restart on a failed
	# handoff: the old process still owns the listeners.
	if ! systemctl is-active --quiet sysrunc-fd-broker.service; then
		return
	fi
	local before after stored
	before=$(fs_fd_broker_listener_count) || die "cannot count live FD broker listeners"
	[[ "$before" =~ ^[0-9]+$ ]] || die "invalid FD broker listener count"
	if (( before > 0 )); then
		systemctl reload sysrunc-fd-broker.service || die "FD broker listener handoff failed"
		stored=$(systemctl show sysrunc-fd-broker.service -p NFileDescriptorStore --value) ||
			die "cannot inspect FD broker systemd store"
		[[ "$stored" =~ ^[0-9]+$ ]] && (( stored >= before )) ||
			die "FD broker systemd store retained ${stored} of ${before} listeners"
	fi
	systemctl restart sysrunc-fd-broker.service || die "FD broker restart failed"
	systemctl is-active --quiet sysrunc-fd-broker.service || die "FD broker did not restart"
	after=$(fs_fd_broker_listener_count) || die "cannot count restored FD broker listeners"
	[[ "$after" == "$before" ]] ||
		die "FD broker restored ${after} of ${before} listeners"
}

function precheck_fs_upgrade() {
	local mounts pid args store preserve stored_fds broker_listeners checkpoint_pending=false checkpoint broker_enabled=false
	checkpoint="${host_run}/sysrunc/fs-restart.json"
	if [[ -e "$checkpoint" ]]; then
		stored_fds=$(systemctl show sysrunc-fs -p NFileDescriptorStore --value 2>/dev/null) ||
			die "cannot inspect sysrunc-fs FD store"
		if ! jq -e '(.Containers // []) | length == 0' "$checkpoint" >/dev/null 2>&1 ||
			[[ "$stored_fds" != 0 ]]; then
			checkpoint_pending=true
		fi
	fi
	mounts=$(nsenter -t 1 -m -u -i -n -p -- sh -c '
		[ -r /proc/1/mountinfo ] || exit 1
		for file in /proc/[0-9]*/mountinfo; do
			grep -qF " - fuse sysruncfs " "$file" 2>/dev/null
			case $? in
				0) echo present; exit 0 ;;
				1) ;;
				# A zombie or a task whose mount namespace has already gone
				# cannot retain a FUSE mount. Keep rejecting other read errors.
				*) [ ! -e "$file" ] ||
					grep -q '^State:[[:space:]]*Z' "${file%/mountinfo}/status" 2>/dev/null ||
					{ [ -L "${file%/mountinfo}/ns/mnt" ] &&
						[ ! -e "${file%/mountinfo}/ns/mnt" ] &&
						[ ! -e "${file%/mountinfo}/root" ]; } || exit 1 ;;
			esac
		done
		echo absent
	') || die "cannot inspect host mounts before Sysrunc upgrade"
	fs_mounts_present="false"
	[[ "$mounts" == absent ]] || fs_mounts_present="true"
	if ! systemctl is-active --quiet sysrunc-fs; then
		if [[ "$mounts" == present ]] || [[ "$checkpoint_pending" == true ]]; then
			die "inactive sysrunc-fs has FUSE mounts or a checkpoint; preserve them and recover manually"
		fi
		return
	fi
	if [[ "$mounts" == absent && "$checkpoint_pending" == false ]]; then
		return
	fi
	pid=$(systemctl show sysrunc-fs -p MainPID --value) || die "cannot inspect running sysrunc-fs"
	[[ "$pid" =~ ^[1-9][0-9]*$ ]] || die "running sysrunc-fs has no valid MainPID"
	args=$(nsenter -t 1 -m -u -i -n -p -- cat "/proc/${pid}/cmdline" | tr '\0' ' ') ||
		die "cannot inspect running sysrunc-fs arguments"
	store=$(systemctl show sysrunc-fs -p FileDescriptorStoreMax --value) || die "cannot inspect sysrunc-fs FD store"
	preserve=$(systemctl show sysrunc-fs -p FileDescriptorStorePreserve --value) || die "cannot inspect sysrunc-fs FD store"
	stored_fds=$(systemctl show sysrunc-fs -p NFileDescriptorStore --value) || die "cannot inspect sysrunc-fs FD store"
	nsenter -t 1 -m -p -r -- test -r "/proc/${pid}/environ" ||
		die "cannot inspect running sysrunc-fs environment"
	if nsenter -t 1 -m -p -r -- cat "/proc/${pid}/environ" |
		tr '\0' '\n' | grep -qxF 'SYSRUNC_FD_BROKER_SOCKET=/run/sysrunc/fd-broker.sock'; then
		active_fs_fd_broker ||
			die "running sysrunc-fs expects FD broker but broker is unavailable; preserve existing Pods and mounts"
		broker_enabled=true
		if [[ "$stored_fds" == 0 ]]; then
			broker_listeners=$(fs_fd_broker_listener_count) ||
				die "cannot inspect FD broker listeners before FS upgrade"
			[[ "$broker_listeners" =~ ^[1-9][0-9]*$ ]] ||
				die "FD broker has no retained seccomp listeners; preserve existing Pods and mounts"
		fi
	fi
	if [[ " $args" == *" --session-recovery "* && "$store" =~ ^[1-9][0-9]*$ &&
		"$preserve" == yes ]] &&
		{ [[ "$stored_fds" =~ ^[1-9][0-9]*$ ]] || [[ "$broker_enabled" == true ]]; }; then
		return
	fi
	die "running sysrunc-fs cannot preserve active sessions; recover or drain its workloads before upgrading"
}

function remove_sysrunc() {
	echo "Removing $sysrunc_edition from host ..."
	stop_sysrunc
	rm_systemd_units_from_host
	rm_sysrunc_from_host
}

function deploy_sysrunc_installer_helper() {
	echo "Deploying $sysrunc_edition installer helper on the host ..."
	cp ${sysrunc_artifacts}/scripts/sysrunc-installer-helper.sh ${host_local_bin}/sysrunc-installer-helper.sh
	cp ${sysrunc_artifacts}/systemd/sysrunc-installer-helper.service ${host_systemd}/sysrunc-installer-helper.service
	systemctl daemon-reload
	echo "Running $sysrunc_edition installer helper on the host (may take several seconds) ..."
	systemctl restart sysrunc-installer-helper.service
}

function remove_sysrunc_installer_helper() {
	echo "Stopping the $sysrunc_edition installer helper on the host ..."
	systemctl stop sysrunc-installer-helper.service || true
	systemctl disable sysrunc-installer-helper.service || true
	echo "Removing $sysrunc_edition installer helper from the host ..."
	rm -f ${host_local_bin}/sysrunc-installer-helper.sh
	rm -f ${host_systemd}/sysrunc-installer-helper.service
	systemctl daemon-reload
}

function install_sysrunc_deps() {
	# Kubernetes user namespaces remove the shiftfs and subid allocator dependency.
	deploy_sysrunc_installer_helper
	remove_sysrunc_installer_helper
}

#
# Containerd Configuration Functions
#

function prepare_source_runtime() {
	runtime_precheck
	mkdir -p "$host_var_lib_sysrunc_deploy_k8s"
	local tool="$host_var_lib_sysrunc_deploy_k8s/sysrunc-runtime-config"
	install_host_binary "$(get_artifacts_dir)/sysrunc-runtime-config" "$tool"
	sysrunc_config_tool="${tool#/host}"
	local config=""
	if is_k3s_runtime; then
		config="${host_k3s_containerd_conf_dir#/host}/config.toml"
	fi
	sysrunc_source_config=$(nsenter -t 1 -m -p -r -- "$sysrunc_config_tool" --config "$config" --format path) || die "cannot identify target containerd"
	if ! is_k3s_runtime; then
		host_containerd_conf_file="${host_etc%/etc}$sysrunc_source_config"
		host_containerd_conf_file_backup="$host_containerd_conf_file.orig"
	fi
	local requested_upstream="$sysrunc_upstream_runtime"
	# 显式选择随包 runc 的首次安装：先验证暂存文件，正式复制仍走安装流程。
	if [[ "$requested_upstream" == "${host_bin#/host}/sysrunc" && ! -e "$host_bin/sysrunc" ]]; then
		install_host_binary "$(get_artifacts_dir)/sysrunc" "$host_var_lib_sysrunc_deploy_k8s/sysrunc"
		sysrunc_upstream_runtime="${host_var_lib_sysrunc_deploy_k8s#/host}/sysrunc"
	fi
	nsenter -t 1 -m -p -r -- "$sysrunc_config_tool" --multi --config "$sysrunc_source_config" \
		--upstream "$sysrunc_upstream_runtime" --state "${sysrunc_route_state#/host}" \
		--format routes >"$sysrunc_route_pending" || die "cannot resolve OCI handlers"
	sysrunc_upstream_runtime=$(jq -er '.defaultHandler as $default | .routes[] | select(.handler == $default) | .upstream' "$sysrunc_route_pending") || die "default OCI handler unavailable"
	if [[ "$requested_upstream" == "${host_bin#/host}/sysrunc" ]]; then
		sysrunc_upstream_runtime="$requested_upstream"
	fi
}

function render_runtime_config() {
	local socket=""
	[[ "$sysrunc_snapshotter_enabled" != true ]] || socket=/run/sysrunc-snapshotter.sock
	nsenter -t 1 -m -p -r -- "$sysrunc_config_tool" --config "$sysrunc_source_config" \
		--multi --upstream "$sysrunc_upstream_runtime" --state "${sysrunc_route_pending#/host}" \
		--wrapper "${host_bin#/host}/sysrunc-oci-runtime" \
		--snapshotter-socket "$socket" "$@"
}

function config_containerd_for_sysrunc() {
	[[ -f "$host_containerd_conf_file_backup" ]] || cp "$host_containerd_conf_file" "$host_containerd_conf_file_backup"
	render_runtime_config --format config >"$host_containerd_conf_file.tmp" || die "cannot render containerd config"
	chmod --reference="$host_containerd_conf_file" "$host_containerd_conf_file.tmp"
	mv "$host_containerd_conf_file.tmp" "$host_containerd_conf_file"
	mv "$sysrunc_route_pending" "$sysrunc_route_state"
	systemctl restart containerd
}

function unconfig_containerd_for_sysrunc() {
	if [[ -s "$sysrunc_route_state" ]]; then
		local tool="${host_var_lib_sysrunc_deploy_k8s#/host}/sysrunc-runtime-config"
		local config="$(cat "$host_var_lib_sysrunc_deploy_k8s/containerd_config_path")"
		[[ "$config" == /* ]] || die "invalid saved containerd config path"
		host_containerd_conf_file="${host_etc%/etc}${config}"
		nsenter -t 1 -m -p -r -- "$tool" --multi --config "$config" --state "${sysrunc_route_state#/host}" \
			--format restore >"$host_containerd_conf_file.tmp" || die "cannot restore OCI handlers"
		chmod --reference="$host_containerd_conf_file" "$host_containerd_conf_file.tmp"
		mv "$host_containerd_conf_file.tmp" "$host_containerd_conf_file"
		systemctl restart containerd
		return
	fi
	die "OCI route state is missing; refusing to guess containerd cleanup"
}

#
# K3s Containerd Configuration Functions
#

function is_k3s_runtime() {
	[[ "${k8s_runtime:-}" == "k3s" ]] || [[ "${k8s_runtime:-}" == "k3s-agent" ]]
}

function get_k3s_service_name() {
	if systemctl is-active --quiet k3s-agent; then
		echo "k3s-agent"
	else
		echo "k3s"
	fi
}

function restart_k3s() {
	local service_name=$(get_k3s_service_name)

	echo "Restarting K3s service ${service_name} to apply containerd config ..."
	systemctl restart "${service_name}"
}

function config_k3s_containerd_for_sysrunc() {
	echo "Adding Sysrunc to K3s containerd config ..."
	mkdir -p "${host_k3s_containerd_conf_dir}"
	local config_before=""
	if [[ -f "${host_k3s_containerd_conf_template}" ]]; then
		config_before=$(sed '/^[[:space:]]*$/d' "${host_k3s_containerd_conf_template}" | sha256sum | cut -c1-64)
	fi
	local staged_template
	staged_template=$(mktemp "${host_k3s_containerd_conf_template}.XXXXXX") || die "cannot stage K3s containerd template"
	if ! (
		render_runtime_config --format config >"${staged_template}" || exit 1
	); then
		rm -f "${staged_template}"
		die "K3s containerd template validation failed"
	fi
	if [[ -n "${config_before}" ]] && [[ "${config_before}" == "$(sed '/^[[:space:]]*$/d' "${staged_template}" | sha256sum | cut -c1-64)" ]]; then
		rm -f "${staged_template}"
		mv "$sysrunc_route_pending" "$sysrunc_route_state"
		echo "K3s containerd config unchanged; no K3s restart needed."
		return 0
	fi
	if [ -f "${host_k3s_containerd_conf_template}" ] && [ ! -f "${host_k3s_containerd_conf_template_backup}" ]; then
		cp "${host_k3s_containerd_conf_template}" "${host_k3s_containerd_conf_template_backup}"
	elif [ ! -f "${host_k3s_containerd_conf_template}" ]; then
		: >"${host_k3s_containerd_conf_template_absent}"
	fi
	if [ -f "${host_k3s_containerd_conf_template}" ]; then
		chmod --reference="${host_k3s_containerd_conf_template}" "${staged_template}"
	else
		chmod 0644 "${staged_template}"
	fi
	mv "${staged_template}" "${host_k3s_containerd_conf_template}"
	mv "$sysrunc_route_pending" "$sysrunc_route_state"
	if [[ "$config_before" != "$(sed '/^[[:space:]]*$/d' "${host_k3s_containerd_conf_template}" | sha256sum | cut -c1-64)" ]]; then
		restart_k3s
	else
		echo "K3s containerd config unchanged; no K3s restart needed."
	fi
}

function unconfig_k3s_containerd_for_sysrunc() {
	if [[ -s "$sysrunc_route_state" ]]; then
		if [[ -f "$host_k3s_containerd_conf_template_backup" ]]; then
			cp -p "$host_k3s_containerd_conf_template_backup" "$host_k3s_containerd_conf_template"
		elif [[ -f "$host_k3s_containerd_conf_template_absent" ]]; then
			rm -f "$host_k3s_containerd_conf_template"
		else
			die "original K3s containerd template state missing"
		fi
		restart_k3s
		rm -f "$host_k3s_containerd_conf_template_backup" "$host_k3s_containerd_conf_template_absent"
		return
	fi
	local config_before=""
	if [[ -f "${host_k3s_containerd_conf_template}" ]]; then
		config_before=$(sed '/^[[:space:]]*$/d' "${host_k3s_containerd_conf_template}" | sha256sum | cut -c1-64)
	fi
	echo "Removing Sysrunc from K3s containerd config ..."
	if [ -f "${host_k3s_containerd_conf_template}" ] && grep -q "runtimes.sysrunc]" "${host_k3s_containerd_conf_template}"; then
		sed -i '/runtimes.sysrunc.options]/,/^$/d; /runtimes.sysrunc]/,/^$/d; /^\[proxy_plugins\."sysrunc"\]/,/^$/d; /^\[proxy_plugins\.sysrunc\]/,/^$/d; /runtime_platforms.sysrunc]/,/^$/d' "${host_k3s_containerd_conf_template}"
	fi
	if [[ -f "${host_k3s_containerd_conf_template}" ]] && [[ "$config_before" != "$(sed '/^[[:space:]]*$/d' "${host_k3s_containerd_conf_template}" | sha256sum | cut -c1-64)" ]]; then
		restart_k3s
	fi
}

#
# General Helper Functions
#

function die() {
	msg="$*"
	echo "ERROR: $msg" >&2
	exit 1
}

function print_usage() {
	echo "Usage: $0 [install|cleanup] [--snapshotter-enabled=true|false]"
}

function parse_bool_arg() {
	case "$2" in
	true|false)
		printf '%s\n' "$2"
		;;
	*)
		print_usage
		die "invalid $1 value: $2"
		;;
	esac
}

function get_container_runtime() {
	local runtime=$(kubectl get node $NODE_NAME -o jsonpath='{.status.nodeInfo.containerRuntimeVersion}')

	if [ "$?" -ne 0 ]; then
		die "invalid node name"
	fi
	if echo "$runtime" | grep -qE 'containerd.*-k3s'; then
		if systemctl is-active --quiet k3s-agent; then
			echo "k3s-agent"
		else
			echo "k3s"
		fi
	else
		echo "$runtime" | awk -F '[:]' '{print $1}'
	fi
}

function is_sysrunc_upgraded() {
	# If Sysrunc hasn't been installed yet, then there's no upgrade needed.
	if [ ! -f ${host_var_lib_sysrunc_deploy_k8s}/sysrunc_installed ]; then
		false
		return
	fi

	# If the sysrunc version file does not exist, then we must be dealing with an
	# old Sysrunc version (<v0.6.3-0), which did not have this file. In this case
	# proceed with the upgrade.
	if [ ! -f ${host_var_lib_sysrunc_deploy_k8s}/sysrunc_installed_version ]; then
		echo "No previous Sysrunc version records found, proceed to upgrade to Sysrunc ${sysrunc_version} release."
		true
		return
	fi

	# Upgrade if Sysrunc's new and current versions don't match.
	local sysrunc_installed_version=$(cat ${host_var_lib_sysrunc_deploy_k8s}/sysrunc_installed_version)
	if [[ "${sysrunc_version}" != "${sysrunc_installed_version}" ]]; then
		echo "Mismatch found between the existing (${sysrunc_installed_version}) and the new (${sysrunc_version} Sysrunc versions. Upgrade to the new one."
		true
		return
	fi

	false
}

# A same-version image can contain a rebuilt runtime. Compare the packaged
# artifacts with the binaries actually installed on this node.
function is_sysrunc_artifact_changed() {
	local artifacts_dir name source installed source_hash installed_hash changed=false
	sysrunc_artifact_needs_pod_refresh="false"
	artifacts_dir=$(get_artifacts_dir)
	local names=(sysrunc-runtime-config sysrunc sysrunc-fs sysrunc-fd-broker sysrunc-admission sysrunc-oci-runtime sysrunc-oci-prep sysrunc-oci-hook)
	if [[ "${sysrunc_snapshotter_enabled}" == "true" ]]; then
		names+=(sysrunc-snapshotter)
	fi
	for name in "${names[@]}"; do
		source="${artifacts_dir}/${name}"
		installed="${host_bin}/${name}"
		[[ -f "$source" ]] || die "missing Sysrunc artifact: $source"
		if [[ ! -f "$installed" ]]; then
			echo "Sysrunc artifact $name is not installed; updating."
			changed=true
		else
			source_hash=$(sha256sum "$source" | cut -c1-64)
			installed_hash=$(sha256sum "$installed" | cut -c1-64)
			if [[ "$source_hash" != "$installed_hash" ]]; then
				echo "Sysrunc artifact $name changed; updating."
				changed=true
			else
				continue
			fi
		fi
		# FS 可恢复既有挂载；snapshotter 更新仅影响后续挂载请求，无需删除存活 Pod。
		# 配置工具不参与存活容器执行；实际运行时配置变化由配置检查处理。
		# OCI 运行时等其他二进制变化仍执行原有刷新流程。
		if [[ "$name" != sysrunc-fs && "$name" != sysrunc-fd-broker && "$name" != sysrunc-snapshotter && "$name" != sysrunc-runtime-config ]]; then
			sysrunc_artifact_needs_pod_refresh="true"
		fi
	done
	[[ "$changed" == true ]]
}

# A same-version image can also change only its systemd units. Compare the
# rendered files, since the installed FS and parent units contain settings
# applied by config_sysrunc.
function is_sysrunc_unit_changed() {
	local render_dir name source_hash installed_hash changed=false
	local -a names=(sysrunc.service sysrunc-fs.service sysrunc-fd-broker.service)
	render_dir=$(mktemp -d) || die "cannot prepare Sysrunc unit comparison"
	mkdir -p "$render_dir/systemd" || die "cannot prepare Sysrunc unit comparison"
	for name in "${names[@]}" sysrunc-snapshotter.service; do
		cp "${sysrunc_artifacts}/systemd/${name}" "$render_dir/systemd/${name}" ||
			die "cannot render Sysrunc unit ${name}"
	done
	local sysrunc_artifacts="$render_dir"
	config_sysrunc || die "cannot render Sysrunc units"
	if [[ "${sysrunc_snapshotter_enabled}" == "true" ]]; then
		names+=(sysrunc-snapshotter.service)
	elif [[ -e "${host_systemd}/sysrunc-snapshotter.service" ]]; then
		changed=true
	fi
	for name in "${names[@]}"; do
		if [[ ! -f "${host_systemd}/$name" ]]; then
			echo "Sysrunc unit $name is not installed; updating."
			changed=true
			continue
		fi
		source_hash=$(sha256sum "$render_dir/systemd/$name" | cut -c1-64) ||
			die "cannot hash packaged Sysrunc unit $name"
		installed_hash=$(sha256sum "${host_systemd}/$name" | cut -c1-64) ||
			die "cannot hash installed Sysrunc unit $name"
		if [[ "$source_hash" != "$installed_hash" ]]; then
			echo "Sysrunc unit $name changed; updating."
			changed=true
		fi
	done
	rm -rf -- "$render_dir"
	[[ "$changed" == true ]]
}

# Check if the sysrunc operational config has changed.
function is_sysrunc_config_changed() {
	if [[ ! -s "$sysrunc_route_state" ]] ||
		[[ "$(sha256sum "$sysrunc_route_state" | cut -c1-64)" != "$(sha256sum "$sysrunc_route_pending" | cut -c1-64)" ]]; then
		echo "Sysrunc OCI handler routes changed"
		return 0
	fi
	local wrapper upstream
	while IFS=$'\t' read -r wrapper upstream; do
		if [[ ! -x "${host_etc%/etc}${wrapper}" ]] || [[ "$(cat "${host_etc%/etc}${wrapper}.runtime" 2>/dev/null)" != "$upstream" ]]; then
			echo "Sysrunc OCI handler wrapper changed: $wrapper"
			return 0
		fi
	done < <(jq -r '.routes[] | [.wrapper, .upstream] | @tsv' "$sysrunc_route_state")
	local sysrunc_fs_config=""
	local sysrunc_snapshotter_config="true"
	local sysrunc_upstream_runtime_config=""

	# Check if there are sysrunc config changes.

	if [ -f ${host_var_lib_sysrunc_deploy_k8s}/sysrunc_fs_config ]; then
		sysrunc_fs_config=$(cat ${host_var_lib_sysrunc_deploy_k8s}/sysrunc_fs_config)
	fi
	if [ -f ${host_var_lib_sysrunc_deploy_k8s}/sysrunc_snapshotter_enabled ]; then
		sysrunc_snapshotter_config=$(cat ${host_var_lib_sysrunc_deploy_k8s}/sysrunc_snapshotter_enabled)
	fi
	if [ -f ${host_var_lib_sysrunc_deploy_k8s}/sysrunc_oci_upstream_runtime ]; then
		sysrunc_upstream_runtime_config=$(cat ${host_var_lib_sysrunc_deploy_k8s}/sysrunc_oci_upstream_runtime)
	fi


	if [ "$sysrunc_fs_config" != "$SYSRUNC_FS_CONFIG" ] || \
		[ "$sysrunc_snapshotter_config" != "$sysrunc_snapshotter_enabled" ] || \
		[ "$sysrunc_upstream_runtime_config" != "$sysrunc_upstream_runtime" ]; then
		echo "Sysrunc operational settings have changed -- sysrunc-fs: ${SYSRUNC_FS_CONFIG}, snapshotter-enabled: ${sysrunc_snapshotter_enabled}, upstream-runtime: ${sysrunc_upstream_runtime}"
		return 0
	fi
	if [[ -n "${sysrunc_upstream_runtime}" ]]; then
		if [[ ! -f "${host_bin}/sysrunc-oci-runtime.runtime" ]] ||
			[[ "$(cat "${host_bin}/sysrunc-oci-runtime.runtime")" != "${sysrunc_upstream_runtime}" ]]; then
			echo "Sysrunc OCI runtime selection file changed"
			return 0
		fi
	elif [[ -e "${host_bin}/sysrunc-oci-runtime.runtime" ]]; then
		echo "Sysrunc OCI runtime selection file remains after switching to the bundled runtime"
		return 0
	fi

	return 1
}

function add_label_to_node() {
	local label=$1
	echo "Adding K8s label \"$label\" to node ..."
	kubectl label node "$NODE_NAME" --overwrite "${label}"
}

function rm_label_from_node() {
	local label=$1
	echo "Removing K8s label \"$label\" from node ..."
	kubectl label node "$NODE_NAME" "${label}-"
}

function clear_adapter_node_labels() {
	local label labels
	labels=$(kubectl get node "$NODE_NAME" -o json | jq -r '(.metadata.labels // {}) | keys[] | select(startswith("sysrunc.io/adapter-"))') || die "cannot list adapter node labels"
	while IFS= read -r label; do
		[[ -z "$label" ]] || kubectl label node "$NODE_NAME" "${label}-"
	done <<< "$labels"
}

function publish_adapter_node_labels() {
	[[ -s "$sysrunc_route_state" ]] || die "OCI route state missing"
	local handler wrapper suffix routes label existing default_handler
	local -A desired=()
	local -a changes=()
	default_handler=$(jq -r '.defaultHandler' "$sysrunc_route_state") || die "cannot read default OCI handler"
	routes=$(jq -r '.routes[] | [.handler, .wrapper] | @tsv' "$sysrunc_route_state") || die "cannot read OCI handler routes"
	while IFS=$'\t' read -r handler wrapper; do
		[[ -n "$handler" ]] || continue
		suffix=$(printf '%s' "$handler" | sha256sum | cut -c1-12)
		[[ "$suffix" =~ ^[0-9a-f]{12}$ ]] || die "invalid OCI handler route suffix"
		desired["sysrunc.io/adapter-${suffix}"]=ready
		if [[ "$handler" == "$default_handler" ]]; then
			desired[sysrunc.io/adapter-default]=ready
		fi
	done <<< "$routes"
	existing=$(kubectl get node "$NODE_NAME" -o json | jq -r '(.metadata.labels // {}) | keys[] | select(startswith("sysrunc.io/adapter-"))') || die "cannot list adapter node labels"
	for label in "${!desired[@]}"; do
		changes+=("${label}=ready")
	done
	while IFS= read -r label; do
		[[ -z "$label" || -n "${desired[$label]:-}" ]] || changes+=("${label}-")
	done <<< "$existing"
	# 保留有效能力标签，并在同一次节点更新中移除失效路由。
	# 先清空再发布会让重启后的 kubelet 以 NodeAffinity 拒绝已有 Pod。
	if (( ${#changes[@]} > 0 )); then
		kubectl label node "$NODE_NAME" --overwrite "${changes[@]}" || die "cannot publish adapter node labels"
	fi
}

function runtime_precheck() {
	case "$k8s_runtime" in
		containerd|k3s|k3s-agent) ;;
		*) die "unsupported node runtime: $k8s_runtime; containerd or K3s is required" ;;
	esac
}

function install_precheck() {

	# Validate the existing runtime without replacing it.
	runtime_precheck
	# Install this guard even when the runtime binaries and units are unchanged.
	config_sysrunc_needrestart

	if systemctl is-active --quiet sysrunc; then
		do_sysrunc_install="false"
	fi

	if kubectl get node $NODE_NAME -o jsonpath='{.metadata.labels.sysrunc-runtime}' | grep -q "installing"; then
		sysrunc_install_in_progress="true"
	fi

	# Classify every change before deciding whether to refresh Pods. A version
	# bump alone does not change the running OCI runtime; an FS-only binary or
	# unit update can recover existing mounts in place.
	if is_sysrunc_config_changed; then
		do_sysrunc_update="true"
		do_sysrunc_pod_refresh="true"
	fi
	if is_sysrunc_artifact_changed; then
		do_sysrunc_update="true"
		if [[ "$sysrunc_artifact_needs_pod_refresh" == true ]]; then
			do_sysrunc_pod_refresh="true"
		fi
	fi
	if is_sysrunc_unit_changed; then
		do_sysrunc_update="true"
	fi
	if is_sysrunc_upgraded; then
		do_sysrunc_update="true"
	fi
}


# Delete Sysrunc-annotated pods on the node to ensure that the newly installed/updated runtime
# is used. This is needed because the sysrunc pods are not automatically restarted when the sysrunc
# runtime is updated, and these may not work correctly otherwise. Similarly, this routine is also
# needed after sysrunc removal to ensure that the sysrunc pods are not left running.
function delete_sysrunc_pods() {

	# Turn off errexit in these steps as we don't want to interrupt the installation/update
	# process if any of the pods fail to be deleted for any reason.
	set +e

	echo "Deleting preexisting Sysrunc-annotated pods on the node..."
	kubectl get pod -A -o json | jq -r --arg node "$NODE_NAME" '.items[] |
		select(.spec.nodeName==$node and ([ (.metadata.annotations // {}) | keys[] | select(startswith("sysrunc.io/")) ] | length > 0)) | "\(.metadata.name) \(.metadata.namespace)"' | \
        while read name namespace; do \
                echo "Deleting sysrunc pod ${name} from namespace ${namespace}..."; \
				kubectl delete pod/${name} -n ${namespace} --grace-period=1 --wait=false; \
        done

	set -e
}

function cleanup_sysrunc_admission_resources() {
	echo "Cleaning up sysrunc-admission runtime-owned Kubernetes resources..."
	kubectl delete mutatingwebhookconfiguration "${SYSRUNC_ADMISSION_WEBHOOK_NAME}" --ignore-not-found
	kubectl delete validatingwebhookconfiguration "${SYSRUNC_ADMISSION_WEBHOOK_NAME}-security" --ignore-not-found
	kubectl delete secret -n "${SYSRUNC_ADMISSION_NAMESPACE}" "${SYSRUNC_ADMISSION_CA_SECRET_NAME}" "${SYSRUNC_ADMISSION_TLS_SECRET_NAME}" --ignore-not-found
	kubectl delete lease.coordination.k8s.io -n "${SYSRUNC_ADMISSION_NAMESPACE}" "${SYSRUNC_ADMISSION_LEASE_NAME}" --ignore-not-found
}

#
# Main Function
#

function main() {
	[[ $(id -u) == 0 ]] || die "This script must run as root"
	# 始终操作宿主 PID 1 的 systemd。
	systemctl() {
		nsenter -t 1 -m -u -i -n -p -- /proc/1/root/usr/bin/systemctl "$@"
	}
	local action=${1:-}
	case "$action" in install|cleanup) ;; *) print_usage; die "invalid action: $action" ;; esac
	shift
	while [[ $# -gt 0 ]]; do
		case "$1" in
			--snapshotter-enabled=*) sysrunc_snapshotter_enabled=$(parse_bool_arg "--snapshotter-enabled" "${1#*=}") ;;
			*) print_usage; die "invalid argument: $1" ;;
		esac
		shift
	done
	k8s_runtime=$(get_container_runtime)
	runtime_precheck
	mkdir -p "$host_var_lib_sysrunc_deploy_k8s" "$host_bin" "$host_local_bin" "$host_systemd"
	case "$action" in
	install)
		prepare_source_runtime
		install_precheck
		if [[ "$do_sysrunc_install" == true || "$do_sysrunc_update" == true ]]; then
			precheck_fs_upgrade
			add_label_to_node "sysrunc-runtime=installing"
			install_sysrunc_deps
		fi
		config_sysrunc_apparmor
		if [[ "$do_sysrunc_install" == true || "$do_sysrunc_update" == true ]]; then
			install_sysrunc
			if is_k3s_runtime; then
				config_k3s_containerd_for_sysrunc
			else
				config_containerd_for_sysrunc
			fi
			echo yes >"$host_var_lib_sysrunc_deploy_k8s/sysrunc_installed"
		fi
		if [[ "$do_sysrunc_install" == true || "$do_sysrunc_pod_refresh" == true || "$sysrunc_install_in_progress" == true ]]; then
			delete_sysrunc_pods
		fi
		publish_adapter_node_labels
		add_label_to_node "sysrunc-runtime=running"
		;;
	cleanup)
		if [[ -s "$sysrunc_route_state" ]]; then
			local active_pods
			active_pods=$(kubectl get pods -A --field-selector "spec.nodeName=$NODE_NAME" -o json) || die "cannot list node Pods before cleanup"
			printf '%s\n' "$active_pods" |
				jq -e '[.items[] | select(.status.phase != "Succeeded" and .status.phase != "Failed") | (.metadata.annotations // {}) | keys[] | select(startswith("sysrunc.io/"))] | length == 0' >/dev/null ||
				die "active Sysrunc-annotated Pods must be removed before cleanup"
			if [[ "$(cat "$host_var_lib_sysrunc_deploy_k8s/sysrunc_snapshotter_enabled" 2>/dev/null)" == true ]]; then
				printf '%s\n' "$active_pods" |
					jq -e '[.items[] | select(.status.phase != "Succeeded" and .status.phase != "Failed") | select(.metadata.labels["app.kubernetes.io/component"] != "installer")] | length == 0' >/dev/null ||
					die "drain node Pods before removing the shared Sysrunc snapshotter"
			fi
		fi
		if [[ "${SYSRUNC_ADMISSION_ENABLED:-false}" == "true" ]]; then
			cleanup_sysrunc_admission_resources
		fi

		if [[ -f "$host_var_lib_sysrunc_deploy_k8s/sysrunc_installed" ]]; then
			add_label_to_node "sysrunc-runtime=removing"
			clear_adapter_node_labels
			if is_k3s_runtime; then
				unconfig_k3s_containerd_for_sysrunc
			else
				unconfig_containerd_for_sysrunc
			fi
			remove_sysrunc
			rm_label_from_node "sysrunc-runtime"
		fi
		rm -rf "$host_var_lib_sysrunc_deploy_k8s"
		;;
	esac
	echo "Done."
	if [[ "$action" == cleanup ]]; then
		touch /tmp/sysrunc-cleanup-complete
	else
		touch /tmp/sysrunc-install-complete
	fi
	sleep infinity
}

main "$@"
