package recovery

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/w7panel/sysrunc/fs/nsenter"
	"golang.org/x/sys/unix"
)

const ContainerMountHelperArg = "--container-mount-helper"

// The FS owns the correspondence between its FUSE entries and container paths.
// These are the bind mounts formerly inserted into the OCI spec by runc.
var containerFusePaths = []string{
	"proc/cpuinfo", "proc/diskstats", "proc/meminfo", "proc/stat",
	"proc/slabinfo", "proc/sys", "proc/swaps", "proc/uptime", "proc/loadavg",
	"sys/devices/system/cpu/online", "sys/devices/system/cpu/present",
	"sys/kernel", "sys/devices/virtual", "sys/module/nf_conntrack/parameters",
}

type containerMountPlan struct {
	Paths    []string
	Readonly bool
}

const fuseDevicePath = "/dev/fuse"

func openFuseDeviceMount() (*os.File, error) {
	var stat unix.Stat_t
	if err := unix.Stat(fuseDevicePath, &stat); err != nil {
		return nil, fmt.Errorf("inspect host %s: %w", fuseDevicePath, err)
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFCHR || unix.Major(uint64(stat.Rdev)) != 10 || unix.Minor(uint64(stat.Rdev)) != 229 {
		return nil, fmt.Errorf("host %s is not the FUSE character device", fuseDevicePath)
	}
	fd, err := unix.OpenTree(unix.AT_FDCWD, fuseDevicePath, unix.OPEN_TREE_CLONE|unix.OPEN_TREE_CLOEXEC)
	if err != nil {
		return nil, fmt.Errorf("clone host %s mount: %w", fuseDevicePath, err)
	}
	return os.NewFile(uintptr(fd), fuseDevicePath), nil
}

// MountContainerFuse attaches the already registered FUSE tree to a paused
// container. The helper joins only the container's mount namespace; the daemon
// never changes its own namespace.
func MountContainerFuse(ctx context.Context, mountpoint, id string, pid int, readonly bool) error {
	if id == "" || id == "." || id == ".." || id != filepath.Base(id) || strings.ContainsAny(id, "/\x00") || pid <= 0 {
		return fmt.Errorf("invalid container mount identity")
	}
	openFile := func(path string, flags int) (*os.File, error) {
		fd, err := unix.Open(path, flags|unix.O_CLOEXEC, 0)
		if err != nil {
			return nil, err
		}
		return os.NewFile(uintptr(fd), path), nil
	}
	ns, err := openFile(fmt.Sprintf("/proc/%d/ns/mnt", pid), unix.O_RDONLY)
	if err != nil {
		return err
	}
	selfNS, err := os.Stat("/proc/self/ns/mnt")
	if err != nil {
		_ = ns.Close()
		return err
	}
	targetNS, err := ns.Stat()
	if err != nil {
		_ = ns.Close()
		return err
	}
	if os.SameFile(selfNS, targetNS) {
		_ = ns.Close()
		return fmt.Errorf("container %q shares the FS mount namespace", id)
	}
	files := []*os.File{ns}
	defer func() {
		for _, f := range files {
			_ = f.Close()
		}
	}()
	root, err := openFile(fmt.Sprintf("/proc/%d/root", pid), unix.O_PATH|unix.O_DIRECTORY)
	if err != nil {
		return err
	}
	files = append(files, root)
	pidfd, err := unix.PidfdOpen(pid, 0)
	if err != nil {
		return err
	}
	files = append(files, os.NewFile(uintptr(pidfd), "container pidfd"))
	if !readonly {
		device, err := openFuseDeviceMount()
		if err != nil {
			return err
		}
		files = append(files, device)
	}
	var paths []string
	for _, path := range containerFusePaths {
		paths = append(paths, "/"+path)
		if readonly {
			continue
		}
		source := filepath.Join(mountpoint, id, path)
		fd, err := unix.OpenTree(unix.AT_FDCWD, source, unix.OPEN_TREE_CLONE|unix.OPEN_TREE_CLOEXEC)
		if err != nil {
			return fmt.Errorf("clone FUSE source %q: %w", source, err)
		}
		var stat unix.Statfs_t
		if err := unix.Fstatfs(fd, &stat); err != nil || stat.Type != unix.FUSE_SUPER_MAGIC {
			_ = unix.Close(fd)
			return fmt.Errorf("source %q is not a FUSE mount: %v", source, err)
		}
		files = append(files, os.NewFile(uintptr(fd), source))
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, exe, ContainerMountHelperArg)
	cmd.ExtraFiles = files
	data, err := json.Marshal(containerMountPlan{Paths: paths, Readonly: readonly})
	if err != nil {
		return err
	}
	cmd.Stdin = bytes.NewReader(data)
	var diagnostics bytes.Buffer
	cmd.Stderr = &diagnostics
	unlockReaper := nsenter.ProtectChildWait()
	err = cmd.Start()
	if err == nil {
		mountHelpers.Store(uint32(cmd.Process.Pid), struct{}{})
		err = cmd.Wait()
		mountHelpers.Delete(uint32(cmd.Process.Pid))
	}
	unlockReaper()
	if err != nil {
		return fmt.Errorf("mount container FUSE: %w: %s", err, diagnostics.String())
	}
	return nil
}

// RunContainerMountHelper runs in a short-lived re-exec process.
func RunContainerMountHelper() error {
	var plan containerMountPlan
	if err := json.NewDecoder(os.Stdin).Decode(&plan); err != nil {
		return err
	}
	if len(plan.Paths) != len(containerFusePaths) {
		return fmt.Errorf("invalid FUSE mount plan")
	}
	runtime.LockOSThread()
	if err := processAlive(5); err != nil {
		return err
	}
	if err := unix.Unshare(unix.CLONE_FS); err != nil {
		return err
	}
	if err := unix.Setns(3, unix.CLONE_NEWNS); err != nil {
		return fmt.Errorf("enter container mount namespace: %w", err)
	}
	if !plan.Readonly {
		if err := prepareContainerFuseDevice(4, 6); err != nil {
			return fmt.Errorf("prepare container FUSE device: %w", err)
		}
	}
	for i, path := range plan.Paths {
		if path != "/"+containerFusePaths[i] {
			return fmt.Errorf("invalid FUSE mount destination %q", path)
		}
		target, err := openRootPath(4, path)
		if err != nil {
			return fmt.Errorf("open FUSE destination %q: %w", path, err)
		}
		if err := processAlive(5); err == nil {
			if plan.Readonly {
				var stat unix.Statfs_t
				err = unix.Fstatfs(target, &stat)
				if err == nil && stat.Type != unix.FUSE_SUPER_MAGIC {
					err = fmt.Errorf("%q is not on FUSE", path)
				}
				if err == nil {
					err = unix.MountSetattr(target, "", unix.AT_EMPTY_PATH,
						&unix.MountAttr{Attr_set: unix.MOUNT_ATTR_RDONLY})
				}
			} else {
				err = unix.MoveMount(7+i, "", target, "", unix.MOVE_MOUNT_F_EMPTY_PATH|unix.MOVE_MOUNT_T_EMPTY_PATH)
			}
		}
		_ = unix.Close(target)
		if err != nil {
			return fmt.Errorf("mount FUSE at %q: %w", path, err)
		}
	}
	return nil
}

// prepareContainerFuseDevice is the pre-mount stage. It creates only the
// missing mount target; an existing FUSE device supplied by OCI is preserved.
func prepareContainerFuseDevice(rootfd, sourcefd int) error {
	devfd, err := openRootPath(rootfd, "/dev")
	if err != nil {
		return fmt.Errorf("open container /dev: %w", err)
	}
	defer unix.Close(devfd)
	var devstat unix.Stat_t
	if err := unix.Fstat(devfd, &devstat); err != nil {
		return err
	}
	if devstat.Mode&unix.S_IFMT != unix.S_IFDIR {
		return fmt.Errorf("container /dev is not a directory")
	}
	fd, err := unix.Openat(devfd, "fuse", unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_WRONLY, 0o666)
	if err == nil {
		_ = unix.Close(fd)
	} else if err != unix.EEXIST {
		return fmt.Errorf("create container %s: %w", fuseDevicePath, err)
	}
	target, err := openRootPath(rootfd, fuseDevicePath)
	if err != nil {
		return fmt.Errorf("open container %s: %w", fuseDevicePath, err)
	}
	defer unix.Close(target)
	var stat unix.Stat_t
	if err := unix.Fstat(target, &stat); err != nil {
		return err
	}
	if stat.Mode&unix.S_IFMT == unix.S_IFCHR && unix.Major(uint64(stat.Rdev)) == 10 && unix.Minor(uint64(stat.Rdev)) == 229 {
		return nil
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFREG {
		return fmt.Errorf("container %s is not a regular file or FUSE device", fuseDevicePath)
	}
	if err := unix.MoveMount(sourcefd, "", target, "", unix.MOVE_MOUNT_F_EMPTY_PATH|unix.MOVE_MOUNT_T_EMPTY_PATH); err != nil {
		return fmt.Errorf("mount container %s: %w", fuseDevicePath, err)
	}
	return nil
}
