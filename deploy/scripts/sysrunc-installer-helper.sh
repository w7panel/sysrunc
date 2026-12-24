#!/bin/bash

#
# Copyright 2019-2021 Nestybox, Inc.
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
# Helper script to install Sysrunc userspace dependencies on a Kubernetes host
#

set -o errexit
set -o pipefail
set -o nounset

# 仅补齐实际依赖；不修改 sysctl、proc 挂载或修复宿主包管理器。
[[ $(id -u) == 0 ]] || { echo "installer helper requires root" >&2; exit 1; }
missing=()
for tool in rsync fusermount3 fuse-overlayfs iptables; do
    command -v "$tool" >/dev/null 2>&1 || missing+=("$tool")
done
if (( ${#missing[@]} > 0 )); then
    packages=()
    for tool in "${missing[@]}"; do
        case "$tool" in
            fusermount3) packages+=(fuse3) ;;
            *) packages+=("$tool") ;;
        esac
    done
    if command -v apt-get >/dev/null 2>&1; then
        apt-get update
        DEBIAN_FRONTEND=noninteractive apt-get install -y "${packages[@]}"
    elif command -v dnf >/dev/null 2>&1; then
        dnf install -y "${packages[@]}"
    else
        echo "Install required host commands: ${missing[*]}" >&2
        exit 1
    fi
fi
for tool in rsync fusermount3 fuse-overlayfs iptables; do
    command -v "$tool" >/dev/null 2>&1 || { echo "Missing host dependency: $tool" >&2; exit 1; }
done
