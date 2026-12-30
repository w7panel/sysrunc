package main

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	specs "github.com/opencontainers/runtime-spec/specs-go"
	"github.com/w7panel/sysrunc/fs/internal/shimproxy"
	"golang.org/x/sys/unix"
)

const (
	innerReleaseRoot = "var/lib/rancher/k3s/sysrunc-inner/releases/"
	shimName         = "containerd-shim-runc-v2"
	nativeShim       = "/bin/containerd-shim-runc-v2"
)

// The OCI prestart hook runs after runc has mounted the container root but
// before K3s can start containerd. This repairs the persisted inner shim entry
// even when the old installer cannot start a Pod to repair itself.
func recoverInnerShim(_ *specs.Spec, pid int) error {
	root, err := unix.Open("/proc/"+strconv.Itoa(pid)+"/root", unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(root)
	return recoverInnerShimAt(root, pid)
}

func recoverInnerShimAt(root, pid int) error {
	if err := requireSocketAt(root); err != nil {
		return fmt.Errorf("outer shim proxy socket: %w", err)
	}
	current, err := readRootFile(root, "var/lib/rancher/k3s/sysrunc-inner/current", 128)
	if os.IsNotExist(err) {
		return nil // The inner installer has never been installed.
	}
	if err != nil {
		return fmt.Errorf("inner release marker: %w", err)
	}
	release := strings.TrimSpace(string(current))
	if len(release) != 64 || strings.Trim(release, "0123456789abcdef") != "" {
		return fmt.Errorf("invalid inner release marker")
	}
	target := "/" + innerReleaseRoot + release + "/bin/generic/sysrunc-oci-shim"
	if err := requireExecutableAt(root, strings.TrimPrefix(target, "/")); os.IsNotExist(err) {
		// Pre-proxy releases do not carry the launcher. The native shim lets
		// the upgrade Job start; the new installer then selects its launcher.
		target = nativeShim
	} else if err != nil {
		return fmt.Errorf("inner shim launcher: %w", err)
	}
	if err := requireExecutableAt(root, strings.TrimPrefix(target, "/")); err != nil {
		return fmt.Errorf("selected inner shim: %w", err)
	}
	bin, err := openRootDir(root, true, "usr", "local", "bin")
	if err != nil {
		return fmt.Errorf("open inner shim directory: %w", err)
	}
	defer unix.Close(bin)
	var stat unix.Stat_t
	err = unix.Fstatat(bin, shimName, &stat, unix.AT_SYMLINK_NOFOLLOW)
	if err != nil && err != unix.ENOENT {
		return err
	}
	if err == nil {
		if stat.Mode&unix.S_IFMT != unix.S_IFLNK {
			return fmt.Errorf("refusing to replace non-symlink inner shim entry")
		}
		old, err := readlinkAt(bin, shimName)
		if err != nil {
			return err
		}
		if old == target {
			return nil
		}
		if old != nativeShim && !managedShimTarget(old) {
			return fmt.Errorf("refusing to replace unrelated inner shim link %q", old)
		}
	}
	tmp := ".sysrunc-oci-shim-recovery-" + strconv.Itoa(pid)
	if err := unix.Symlinkat(target, bin, tmp); err != nil {
		return err
	}
	defer unix.Unlinkat(bin, tmp, 0)
	if err := unix.Renameat(bin, tmp, bin, shimName); err != nil {
		return err
	}
	return nil
}

func managedShimTarget(target string) bool {
	const prefix = "/" + innerReleaseRoot
	if !strings.HasPrefix(target, prefix) || !strings.HasSuffix(target, "/bin/generic/sysrunc-oci-shim") {
		return false
	}
	release := strings.TrimSuffix(strings.TrimPrefix(target, prefix), "/bin/generic/sysrunc-oci-shim")
	return len(release) == 64 && strings.Trim(release, "0123456789abcdef") == ""
}

func openRootDir(root int, create bool, parts ...string) (int, error) {
	fd, err := unix.Dup(root)
	if err != nil {
		return -1, err
	}
	for _, part := range parts {
		if create {
			if err := unix.Mkdirat(fd, part, 0o755); err != nil && err != unix.EEXIST {
				unix.Close(fd)
				return -1, err
			}
		}
		next, err := unix.Openat(fd, part, unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		unix.Close(fd)
		if err != nil {
			return -1, err
		}
		fd = next
	}
	return fd, nil
}

func openRootFile(root int, path string) (int, error) {
	return unix.Openat2(root, path, &unix.OpenHow{
		Flags:   unix.O_RDONLY | unix.O_CLOEXEC,
		Resolve: unix.RESOLVE_IN_ROOT | unix.RESOLVE_NO_MAGICLINKS,
	})
}

func readRootFile(root int, path string, limit int64) ([]byte, error) {
	fd, err := openRootFile(root, path)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), path)
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if len(data) > int(limit) {
		return nil, fmt.Errorf("file exceeds %d bytes", limit)
	}
	return data, err
}

func requireExecutableAt(root int, path string) error {
	fd, err := openRootFile(root, path)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		return err
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFREG || stat.Mode&0o111 == 0 {
		return fmt.Errorf("%s is not an executable regular file", path)
	}
	return nil
}

func requireSocketAt(root int) error {
	dir, err := openRootDir(root, false, "run", "sysrunc", "shim-proxy")
	if err != nil {
		return err
	}
	defer unix.Close(dir)
	var stat unix.Stat_t
	if err := unix.Fstatat(dir, "proxy.sock", &stat, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFSOCK {
		return fmt.Errorf("%s is not a socket", shimproxy.SocketPath)
	}
	return nil
}

func readlinkAt(dir int, name string) (string, error) {
	buffer := make([]byte, 4096)
	n, err := unix.Readlinkat(dir, name, buffer)
	if err != nil {
		return "", err
	}
	if n == len(buffer) {
		return "", fmt.Errorf("inner shim link target is too long")
	}
	return string(buffer[:n]), nil
}
