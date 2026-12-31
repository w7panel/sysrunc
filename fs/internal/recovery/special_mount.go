package recovery

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

const specialHandoffDir = "/run/sysrunc/rootfs-pvc-handoff"

var builtinSpecialPaths = []string{
	"/var/lib/docker", "/var/lib/kubelet", "/var/lib/k0s",
	"/var/lib/rancher/k3s", "/var/lib/rancher/rke2", "/var/lib/buildkit",
	"/var/lib/containerd/io.containerd.snapshotter.v1.overlayfs",
}

type specialMountConfig struct {
	ContainerName string   `json:"containerName"`
	VolumeName    string   `json:"volumeName"`
	LayerPath     string   `json:"layerPath"`
	ImageRoot     string   `json:"imageRoot"`
	PodUID        string   `json:"podUID"`
	Paths         []string `json:"paths"`
}

type specialHandoff struct {
	Version       int    `json:"version"`
	SnapshotKey   string `json:"snapshotKey"`
	PodUID        string `json:"podUID"`
	ContainerName string `json:"containerName"`
	VolumeName    string `json:"volumeName"`
	PVCMountPath  string `json:"pvcMountPath"`
}

type specialMount struct {
	Path string
	FD   *os.File
}

func prepareSpecialMounts(id string, pid int, raw string) ([]specialMount, error) {
	var config specialMountConfig
	if err := json.Unmarshal([]byte(raw), &config); err != nil {
		return nil, fmt.Errorf("decode persistent special configuration: %w", err)
	}
	if config.ContainerName == "" || config.VolumeName == "" || config.PodUID == "" ||
		!filepath.IsAbs(config.ImageRoot) || !validLayerPath(config.LayerPath) ||
		len(config.Paths) < len(builtinSpecialPaths) {
		return nil, fmt.Errorf("invalid persistent special configuration")
	}
	for i, path := range builtinSpecialPaths {
		if config.Paths[i] != path {
			return nil, fmt.Errorf("missing built-in special path %q", path)
		}
	}
	seen := append([]string(nil), config.Paths[:len(builtinSpecialPaths)]...)
	for _, path := range config.Paths[len(builtinSpecialPaths):] {
		if !validSpecialPath(path) {
			return nil, fmt.Errorf("invalid special path %q", path)
		}
		for _, old := range seen {
			if path == old || strings.HasPrefix(path, old+"/") || strings.HasPrefix(old, path+"/") {
				return nil, fmt.Errorf("overlapping special paths %q and %q", path, old)
			}
		}
		seen = append(seen, path)
	}
	sum := sha256.Sum256([]byte(id))
	f, err := os.Open(filepath.Join(specialHandoffDir, hex.EncodeToString(sum[:])+".json"))
	if err != nil {
		return nil, fmt.Errorf("open persistent special handoff: %w", err)
	}
	defer f.Close()
	var handoff specialHandoff
	if err := json.NewDecoder(f).Decode(&handoff); err != nil {
		return nil, err
	}
	if handoff.Version != 1 || handoff.SnapshotKey != id || handoff.PodUID != config.PodUID ||
		handoff.ContainerName != config.ContainerName || handoff.VolumeName != config.VolumeName ||
		!filepath.IsAbs(handoff.PVCMountPath) {
		return nil, fmt.Errorf("persistent special handoff does not match container")
	}
	root, err := safeSpecialDir(handoff.PVCMountPath, filepath.Join(config.LayerPath, "special"))
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, err
	}
	lockFD, err := unix.Open(filepath.Join(root, ".sysrunc-special.lock"), unix.O_CREAT|unix.O_RDWR|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	defer unix.Close(lockFD)
	if err := unix.Flock(lockFD, unix.LOCK_EX); err != nil {
		return nil, err
	}
	defer unix.Flock(lockFD, unix.LOCK_UN)
	uidMap, gidMap, idmapped, err := specialIDMaps(pid)
	if err != nil {
		return nil, err
	}
	var userNS int
	if idmapped {
		userNS, err = unix.Open(fmt.Sprintf("/proc/%d/ns/user", pid), unix.O_RDONLY|unix.O_CLOEXEC, 0)
		if err != nil {
			return nil, err
		}
		defer unix.Close(userNS)
	}
	var mounts []specialMount
	defer func() {
		if err != nil {
			for _, mount := range mounts {
				mount.FD.Close()
			}
		}
	}()
	for _, path := range config.Paths {
		rel := strings.TrimPrefix(path, "/")
		source, e := safeSpecialDir(root, rel)
		if e != nil {
			err = e
			return nil, err
		}
		image, e := safeSpecialDir(config.ImageRoot, rel)
		if e != nil {
			err = e
			return nil, err
		}
		if e = seedSpecialDirectory(image, source, uidMap, gidMap); e != nil {
			err = fmt.Errorf("seed special path %q: %w", path, e)
			return nil, err
		}
		fd, e := unix.OpenTree(unix.AT_FDCWD, source, unix.OPEN_TREE_CLONE|unix.OPEN_TREE_CLOEXEC|unix.AT_RECURSIVE)
		if e != nil {
			err = fmt.Errorf("clone special path %q: %w", path, e)
			return nil, err
		}
		if idmapped {
			e = unix.MountSetattr(fd, "", unix.AT_EMPTY_PATH|unix.AT_RECURSIVE, &unix.MountAttr{Attr_set: unix.MOUNT_ATTR_IDMAP, Userns_fd: uint64(userNS)})
			if errors.Is(e, unix.EINVAL) {
				// A restarted system container can leave submounts under a
				// persistent special directory. Some of those mounts cannot be
				// idmapped again. The directory's own mount still needs the
				// container mapping; retain each submount's existing mapping.
				e = unix.MountSetattr(fd, "", unix.AT_EMPTY_PATH, &unix.MountAttr{Attr_set: unix.MOUNT_ATTR_IDMAP, Userns_fd: uint64(userNS)})
			}
			if e != nil {
				unix.Close(fd)
				err = fmt.Errorf("idmap special path %q: %w", path, e)
				return nil, err
			}
		}
		mounts = append(mounts, specialMount{Path: path, FD: os.NewFile(uintptr(fd), source)})
	}
	return mounts, nil
}

func validLayerPath(path string) bool {
	return !filepath.IsAbs(path) && path != ".." && !strings.HasPrefix(path, "../") && !strings.Contains("/"+path+"/", "/../")
}

func validSpecialPath(path string) bool {
	return filepath.IsAbs(path) && path != "/" && filepath.Clean(path) == path
}

func safeSpecialDir(root, relative string) (string, error) {
	if !filepath.IsAbs(root) {
		return "", fmt.Errorf("special root %q is not absolute", root)
	}
	info, err := os.Lstat(root)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("special root %q is not a real directory", root)
	}
	if filepath.IsAbs(relative) || relative == ".." || strings.HasPrefix(relative, "../") {
		return "", fmt.Errorf("unsafe special path %q", relative)
	}
	path := root
	for _, component := range strings.Split(filepath.Clean(relative), "/") {
		if component == "." {
			continue
		}
		path = filepath.Join(path, component)
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			return filepath.Join(root, relative), nil
		}
		if err != nil {
			return "", err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("special path component %q is not a real directory", path)
		}
	}
	return path, nil
}

type specialIDMap struct{ Container, Host, Size uint32 }

func specialIDMaps(pid int) ([]specialIDMap, []specialIDMap, bool, error) {
	read := func(kind string) ([]specialIDMap, error) {
		data, err := os.ReadFile(fmt.Sprintf("/proc/%d/%s_map", pid, kind))
		if err != nil {
			return nil, err
		}
		var maps []specialIDMap
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			var m specialIDMap
			if _, err := fmt.Sscan(line, &m.Container, &m.Host, &m.Size); err != nil {
				return nil, err
			}
			maps = append(maps, m)
		}
		return maps, nil
	}
	uids, err := read("uid")
	if err != nil {
		return nil, nil, false, err
	}
	gids, err := read("gid")
	if err != nil {
		return nil, nil, false, err
	}
	self, err := os.Stat("/proc/self/ns/user")
	if err != nil {
		return nil, nil, false, err
	}
	child, err := os.Stat(fmt.Sprintf("/proc/%d/ns/user", pid))
	if err != nil {
		return nil, nil, false, err
	}
	return uids, gids, !os.SameFile(self, child), nil
}

func seedSpecialDirectory(image, destination string, uids, gids []specialIDMap) error {
	info, err := os.Lstat(destination)
	if err == nil {
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("special destination %q is not a real directory", destination)
		}
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(filepath.Dir(destination), "."+filepath.Base(destination)+".seed-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	info, err = os.Lstat(image)
	if err == nil {
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("image special path %q is not a real directory", image)
		}
		if err := copySpecialDirectory(image, stage, uids, gids); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Rename(stage, destination)
}

func copySpecialDirectory(source, destination string, uids, gids []specialIDMap) error {
	uidMap, gidMap, err := specialRsyncMaps(source, uids, gids)
	if err != nil {
		return err
	}
	args := []string{"-aHAX", "--numeric-ids", "--one-file-system", "--exclude=/lost+found", "--exclude=/.sysrunc-volume-init-incomplete"}
	if uidMap != "" {
		args = append(args, "--usermap="+uidMap)
	}
	if gidMap != "" {
		args = append(args, "--groupmap="+gidMap)
	}
	args = append(args, source+"/", destination+"/")
	output, err := exec.Command("rsync", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("copy %q to %q: %w: %s", source, destination, err, strings.TrimSpace(string(output)))
	}
	return nil
}

func specialRsyncMaps(root string, uids, gids []specialIDMap) (string, string, error) {
	uidSet, gidSet := map[uint32]struct{}{}, map[uint32]struct{}{}
	if err := filepath.Walk(root, func(path string, _ os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		var stat unix.Stat_t
		if err := unix.Lstat(path, &stat); err != nil {
			return err
		}
		uidSet[stat.Uid], gidSet[stat.Gid] = struct{}{}, struct{}{}
		return nil
	}); err != nil {
		return "", "", err
	}
	uidMap, err := specialRsyncMap(uidSet, uids)
	if err != nil {
		return "", "", err
	}
	gidMap, err := specialRsyncMap(gidSet, gids)
	return uidMap, gidMap, err
}

func specialRsyncMap(ids map[uint32]struct{}, maps []specialIDMap) (string, error) {
	var sorted []uint32
	for id := range ids {
		sorted = append(sorted, id)
	}
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	var pairs []string
	for _, id := range sorted {
		for _, m := range maps {
			if m.Size == 0 || uint64(m.Host)+uint64(m.Size) > 1<<32 || uint64(m.Container)+uint64(m.Size) > 1<<32 {
				return "", fmt.Errorf("invalid UID/GID mapping")
			}
			if id >= m.Host && uint64(id) < uint64(m.Host)+uint64(m.Size) {
				mapped := m.Container + id - m.Host
				if mapped != id {
					pairs = append(pairs, strconv.FormatUint(uint64(id), 10)+":"+strconv.FormatUint(uint64(mapped), 10))
				}
				break
			}
		}
	}
	return strings.Join(pairs, ","), nil
}
