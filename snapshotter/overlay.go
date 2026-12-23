//go:build linux

package sysruncsnapshotter

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/containerd/containerd/v2/core/mount"
	"github.com/containerd/containerd/v2/core/snapshots"
	"github.com/containerd/containerd/v2/core/snapshots/storage"
)

// overlayMounts 与 containerd 内置 overlayfs 使用相同的挂载和 ID 映射协议。
// 此路径不启动 fuse-overlayfs，也不将镜像内容复制到容器可写层。
func (o *snapshotter) overlayMounts(s storage.Snapshot, info snapshots.Info) []mount.Mount {
	var options []string
	if v := info.Labels[snapshots.LabelSnapshotUIDMapping]; v != "" {
		options = append(options, "uidmap="+v)
	}
	if v := info.Labels[snapshots.LabelSnapshotGIDMapping]; v != "" {
		options = append(options, "gidmap="+v)
	}
	if len(s.ParentIDs) == 0 {
		mode := "rw"
		if s.Kind == snapshots.KindView {
			mode = "ro"
		}
		return []mount.Mount{{Type: "bind", Source: o.upperPath(s.ID), Options: append(options, mode, "rbind")}}
	}
	if s.Kind == snapshots.KindActive {
		options = append(options, "workdir="+o.workPath(s.ID), "upperdir="+o.upperPath(s.ID))
	} else if len(s.ParentIDs) == 1 {
		return []mount.Mount{{Type: "bind", Source: o.upperPath(s.ParentIDs[0]), Options: append(options, "ro", "rbind")}}
	}
	parents := make([]string, len(s.ParentIDs))
	for i, id := range s.ParentIDs {
		parents[i] = o.upperPath(id)
	}
	options = append(options, "lowerdir="+strings.Join(parents, ":"))
	options = append(options, o.overlayOptions...)
	return []mount.Mount{{Type: "overlay", Source: "overlay", Options: options}}
}

// 映射格式由 containerd 定义：container:host:size，多段以逗号分隔。
func mappedRootID(mapping string) (int, error) {
	if mapping == "" {
		return 0, nil
	}
	root := -1
	for _, entry := range strings.Split(mapping, ",") {
		parts := strings.Split(entry, ":")
		if len(parts) != 3 {
			return -1, fmt.Errorf("invalid ID mapping %q", mapping)
		}
		values := [3]uint64{}
		for i, p := range parts {
			v, err := strconv.ParseUint(p, 10, 32)
			if err != nil {
				return -1, fmt.Errorf("invalid ID mapping %q: %w", mapping, err)
			}
			values[i] = v
		}
		if values[2] == 0 || values[0]+values[2] > 1<<32-1 || values[1]+values[2] > 1<<32-1 {
			return -1, fmt.Errorf("invalid ID mapping range %q", mapping)
		}
		if values[0] == 0 {
			if root != -1 {
				return -1, fmt.Errorf("ambiguous root ID mapping %q", mapping)
			}
			root = int(values[1])
		}
	}
	if root == -1 {
		return -1, fmt.Errorf("root missing from ID mapping %q", mapping)
	}
	return root, nil
}
