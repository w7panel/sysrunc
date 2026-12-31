package recovery

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/w7panel/sysrunc/fs/internal/nsenter"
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
	Paths          []string
	FuseEnabled    bool
	SpecialPaths   []string
	SpecialStartFD int
	Readonly       bool
	Sysctl         map[string]string
	KernelSysctlFD int
	NetNSFD        int
	IPCNSFD        int
	UTSNSFD        int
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

func containerProcessStartTime(pid int) (uint64, error) {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0, err
	}
	// comm is enclosed in parentheses and may itself contain spaces or ')'.
	end := bytes.LastIndexByte(data, ')')
	if end < 0 || end+2 > len(data) {
		return 0, fmt.Errorf("malformed process stat")
	}
	fields := strings.Fields(string(data[end+1:]))
	// The fields after comm start at field 3; starttime is field 22.
	if len(fields) <= 19 {
		return 0, fmt.Errorf("process stat has no start time")
	}
	value, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil || value == 0 {
		return 0, fmt.Errorf("invalid process start time %q: %v", fields[19], err)
	}
	return value, nil
}

// MountContainerResources attaches FUSE and persistent special-directory mounts to
// a paused container. The helper joins the container's mount namespace and, when
// applying sysctls, the namespaces that give those keys their values. The
// daemon never changes its own namespace.
func MountContainerResources(ctx context.Context, mountpoint, id string, pid int, startTime uint64, readonly bool, sysctl map[string]string, special string, fuseEnabled bool) error {
	if id == "" || id == "." || id == ".." || id != filepath.Base(id) || strings.ContainsAny(id, "/\x00") || pid <= 0 || startTime == 0 {
		return fmt.Errorf("invalid container mount identity")
	}
	if readonly && len(sysctl) != 0 {
		return fmt.Errorf("cannot apply sysctls while making FUSE mounts read-only")
	}
	openFile := func(path string, flags int) (*os.File, error) {
		fd, err := unix.Open(path, flags|unix.O_CLOEXEC, 0)
		if err != nil {
			return nil, err
		}
		return os.NewFile(uintptr(fd), path), nil
	}
	pidfd, err := unix.PidfdOpen(pid, 0)
	if err != nil {
		return err
	}
	pidFile := os.NewFile(uintptr(pidfd), "container pidfd")
	files := []*os.File{pidFile}
	defer func() {
		for _, f := range files {
			_ = f.Close()
		}
	}()
	actualStart, err := containerProcessStartTime(pid)
	if err != nil {
		return fmt.Errorf("read container process identity: %w", err)
	}
	if actualStart != startTime {
		return fmt.Errorf("container %q process start time changed: expected %d, got %d", id, startTime, actualStart)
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
	// ExtraFiles requires the mount namespace at descriptor 3 and root at 4.
	files = append(files[:0], ns, pidFile)
	root, err := openFile(fmt.Sprintf("/proc/%d/root", pid), unix.O_PATH|unix.O_DIRECTORY)
	if err != nil {
		return err
	}
	files = []*os.File{ns, root, pidFile}
	if err := processAlive(pidfd); err != nil {
		return fmt.Errorf("container %q exited while opening mount namespace: %w", id, err)
	}
	if !readonly && fuseEnabled {
		device, err := openFuseDeviceMount()
		if err != nil {
			return err
		}
		files = append(files, device)
	}
	var paths []string
	if fuseEnabled {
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
	}
	plan := containerMountPlan{Paths: paths, FuseEnabled: fuseEnabled, Readonly: readonly, Sysctl: sysctl}
	if special != "" {
		if readonly {
			return fmt.Errorf("cannot install special mounts in readonly phase")
		}
		mounts, err := prepareSpecialMounts(id, pid, special)
		if err != nil {
			return err
		}
		plan.SpecialStartFD = 3 + len(files)
		for _, mount := range mounts {
			plan.SpecialPaths = append(plan.SpecialPaths, mount.Path)
			files = append(files, mount.FD)
		}
	}
	if len(sysctl) != 0 {
		kernelSysctl, err := openFile("/proc/sys", unix.O_PATH|unix.O_DIRECTORY)
		if err != nil {
			return fmt.Errorf("open kernel sysctl directory: %w", err)
		}
		var statfs unix.Statfs_t
		if err := unix.Fstatfs(int(kernelSysctl.Fd()), &statfs); err != nil || statfs.Type != unix.PROC_SUPER_MAGIC {
			_ = kernelSysctl.Close()
			return fmt.Errorf("kernel sysctl directory is not procfs: %v", err)
		}
		plan.KernelSysctlFD = 3 + len(files)
		files = append(files, kernelSysctl)
		for _, item := range []struct {
			name string
			fd   *int
		}{{"net", &plan.NetNSFD}, {"ipc", &plan.IPCNSFD}, {"uts", &plan.UTSNSFD}} {
			ns, err := openFile(fmt.Sprintf("/proc/%d/ns/%s", pid, item.name), unix.O_RDONLY)
			if err != nil {
				return fmt.Errorf("open container %s namespace: %w", item.name, err)
			}
			*item.fd = 3 + len(files)
			files = append(files, ns)
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, exe, ContainerMountHelperArg)
	// Let the child unwind its own mounts on RPC cancellation. WaitDelay still
	// bounds a helper stuck in an uninterruptible kernel call.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 15 * time.Second
	cmd.ExtraFiles = files
	data, err := json.Marshal(plan)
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
		return fmt.Errorf("mount container resources: %w: %s", err, diagnostics.String())
	}
	return nil
}

// RunContainerMountHelper runs in a short-lived re-exec process.
func RunContainerMountHelper() (retErr error) {
	interrupt := make(chan os.Signal, 1)
	done := make(chan struct{})
	var cancelled atomic.Bool
	signal.Notify(interrupt, syscall.SIGTERM)
	defer signal.Stop(interrupt)
	defer close(done)
	go func() {
		select {
		case <-interrupt:
			cancelled.Store(true)
		case <-done:
		}
	}()
	check := func() error {
		if cancelled.Load() {
			return fmt.Errorf("container mount helper canceled")
		}
		return processAlive(5)
	}
	var plan containerMountPlan
	if err := json.NewDecoder(os.Stdin).Decode(&plan); err != nil {
		return err
	}
	if (plan.FuseEnabled && len(plan.Paths) != len(containerFusePaths)) || (!plan.FuseEnabled && len(plan.Paths) != 0) {
		return fmt.Errorf("invalid FUSE mount plan")
	}
	runtime.LockOSThread()
	if err := check(); err != nil {
		return err
	}
	if err := unix.Unshare(unix.CLONE_FS); err != nil {
		return err
	}
	if err := unix.Setns(3, unix.CLONE_NEWNS); err != nil {
		return fmt.Errorf("enter container mount namespace: %w", err)
	}
	// A retry may enter a namespace with some mounts from the previous attempt.
	// Roll back only mounts installed by this invocation, in reverse order.
	var installed []installedContainerMount
	defer func() {
		if retErr != nil {
			if err := rollbackContainerMounts(4, installed); err != nil {
				retErr = fmt.Errorf("%w; rollback: %v", retErr, err)
			}
		}
	}()
	if !plan.Readonly && plan.FuseEnabled {
		if err := check(); err != nil {
			return err
		}
		mounted, err := prepareContainerFuseDeviceMount(4, 6)
		if err != nil {
			return fmt.Errorf("prepare container FUSE device: %w", err)
		}
		if mounted {
			installed = append(installed, installedContainerMount{path: fuseDevicePath})
		}
	}
	for i, path := range plan.SpecialPaths {
		if !validSpecialPath(path) || plan.SpecialStartFD < 6 {
			return fmt.Errorf("invalid special mount plan")
		}
		if err := check(); err != nil {
			return err
		}
		target, err := ensureContainerDirectory(4, path)
		if err != nil {
			return fmt.Errorf("open special destination %q: %w", path, err)
		}
		var mounted bool
		mounted, err = moveContainerMountIfNeeded(4, plan.SpecialStartFD+i, target, path)
		unix.Close(target)
		if err == nil {
			if mounted {
				installed = append(installed, installedContainerMount{path: path})
			}
			target, err = openRootPath(4, path)
			if err == nil {
				err = setSpecialMountPropagation(target, path)
				unix.Close(target)
			}
		}
		if err != nil {
			return fmt.Errorf("mount special path %q: %w", path, err)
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
		err = check()
		if err == nil {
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
				var mounted bool
				mounted, err = moveContainerMountIfNeeded(4, 7+i, target, path)
				if mounted {
					installed = append(installed, installedContainerMount{path: path})
				}
			}
		}
		_ = unix.Close(target)
		if err != nil {
			return fmt.Errorf("mount FUSE at %q: %w", path, err)
		}
	}
	if len(plan.Sysctl) != 0 {
		if err := check(); err != nil {
			return err
		}
		if err := applyContainerSysctls(plan); err != nil {
			return err
		}
	}
	return check()
}

type installedContainerMount struct{ path string }

// Compare the root inode as well as the mount boundary. A cloned mount gets a
// new mount ID, but retains the source device and inode. An unrelated mount at
// the destination must never be covered by a retry.
func moveContainerMountIfNeeded(rootfd, sourcefd, targetfd int, path string) (bool, error) {
	parent, err := openRootPath(rootfd, filepath.Dir(path))
	if err != nil {
		return false, err
	}
	defer unix.Close(parent)
	parentID, err := fuseDeviceMountID(parent)
	if err != nil {
		return false, err
	}
	targetID, err := fuseDeviceMountID(targetfd)
	if err != nil {
		return false, err
	}
	if parentID != targetID {
		var source, target unix.Stat_t
		if err := unix.Fstat(sourcefd, &source); err != nil {
			return false, err
		}
		if err := unix.Fstat(targetfd, &target); err != nil {
			return false, err
		}
		if source.Dev == target.Dev && source.Ino == target.Ino {
			return false, nil
		}
		// OCI runtimes install a separate procfs bind mount at /proc/sys.
		// Replacing exactly that kernel mount is part of the FS setup; any
		// other occupied destination remains an error.
		if path == "/proc/sys" {
			var sourceFS, targetFS unix.Statfs_t
			if err := unix.Fstatfs(sourcefd, &sourceFS); err != nil {
				return false, err
			}
			if err := unix.Fstatfs(targetfd, &targetFS); err != nil {
				return false, err
			}
			if sourceFS.Type == unix.FUSE_SUPER_MAGIC && targetFS.Type == unix.PROC_SUPER_MAGIC {
				if err := unix.MoveMount(sourcefd, "", targetfd, "", unix.MOVE_MOUNT_F_EMPTY_PATH|unix.MOVE_MOUNT_T_EMPTY_PATH); err != nil {
					return false, err
				}
				return true, nil
			}
		}
		return false, fmt.Errorf("destination %q is occupied by a different mount", path)
	}
	if err := unix.MoveMount(sourcefd, "", targetfd, "", unix.MOVE_MOUNT_F_EMPTY_PATH|unix.MOVE_MOUNT_T_EMPTY_PATH); err != nil {
		return false, err
	}
	return true, nil
}

func rollbackContainerMounts(rootfd int, installed []installedContainerMount) error {
	if len(installed) == 0 {
		return nil
	}
	if err := unix.Fchdir(rootfd); err != nil {
		return err
	}
	var failures []string
	for i := len(installed) - 1; i >= 0; i-- {
		path := installed[i].path
		// All paths come from the validated mount plan. The container is paused
		// while the helper operates, so pathname resolution cannot be raced by it.
		if err := unix.Unmount(strings.TrimPrefix(path, "/"), unix.MNT_DETACH); err != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", path, err))
		}
	}
	if len(failures) != 0 {
		return fmt.Errorf("%s", strings.Join(failures, "; "))
	}
	return nil
}

func specialMountPropagation(path string) uint64 {
	switch path {
	case "/var/lib/docker", "/var/lib/kubelet", "/var/lib/k0s",
		"/var/lib/rancher/k3s", "/var/lib/rancher/rke2", "/var/lib/buildkit",
		"/var/lib/containerd/io.containerd.snapshotter.v1.overlayfs", "/run/k3s":
		// Runtime and kubelet submounts are live kernel state, not persistent
		// rootfs data. Keep child mounts off the host PVC so repeated nested
		// container starts cannot stack mounts in the host namespace.
		return unix.MS_SLAVE
	}
	return unix.MS_SHARED
}

func setSpecialMountPropagation(target int, path string) error {
	if err := unix.MountSetattr(target, "", unix.AT_EMPTY_PATH|unix.AT_RECURSIVE,
		&unix.MountAttr{Propagation: unix.MS_SLAVE}); err != nil {
		return err
	}
	if path == "/var/lib/kubelet" || specialMountPropagation(path) == unix.MS_SHARED {
		// Detach from the host PVC peer group before creating a container-local
		// shared group. CSI requires bidirectional propagation inside the nested
		// node, but its mounts must not propagate back onto the host PVC.
		return unix.MountSetattr(target, "", unix.AT_EMPTY_PATH|unix.AT_RECURSIVE,
			&unix.MountAttr{Propagation: unix.MS_SHARED})
	}
	return nil
}

func ensureContainerDirectory(rootfd int, path string) (int, error) {
	if !validSpecialPath(path) {
		return -1, fmt.Errorf("invalid special destination %q", path)
	}
	fd, err := unix.Dup(rootfd)
	if err != nil {
		return -1, err
	}
	for _, component := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		if err := unix.Mkdirat(fd, component, 0o755); err != nil && err != unix.EEXIST {
			unix.Close(fd)
			return -1, err
		}
		next, err := unix.Openat(fd, component, unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		unix.Close(fd)
		if err != nil {
			return -1, err
		}
		fd = next
	}
	return fd, nil
}

func applyContainerSysctls(plan containerMountPlan) error {
	if plan.KernelSysctlFD < 3 {
		return fmt.Errorf("missing kernel sysctl directory")
	}
	for _, ns := range []struct {
		fd   int
		kind int
	}{{plan.NetNSFD, unix.CLONE_NEWNET}, {plan.IPCNSFD, unix.CLONE_NEWIPC}, {plan.UTSNSFD, unix.CLONE_NEWUTS}} {
		if ns.fd < 3 {
			return fmt.Errorf("missing container sysctl namespace")
		}
		if err := unix.Setns(ns.fd, ns.kind); err != nil {
			return fmt.Errorf("enter container sysctl namespace: %w", err)
		}
	}
	for key, value := range plan.Sysctl {
		path := strings.ReplaceAll(key, ".", "/")
		if key == "" || strings.ContainsRune(key, 0) || filepath.Clean(path) != path || filepath.IsAbs(path) || path == "." {
			return fmt.Errorf("invalid sysctl key %q", key)
		}
		// The OCI runtime has already applied the sysctl before the FS mount.
		// Inside a user namespace, opening an unchanged sysctl for writing can
		// still be denied; a matching kernel value needs no second write.
		if kernelSysctlMatches(plan.KernelSysctlFD, path, value) {
			continue
		}
		// The parent opened procfs before this helper joined the container's
		// mount namespace. Resolve through that fd to bypass its FUSE view,
		// while the current net, IPC, and UTS namespaces select the values.
		fd, err := unix.Openat2(plan.KernelSysctlFD, path, &unix.OpenHow{
			Flags:   unix.O_WRONLY | unix.O_CLOEXEC,
			Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_MAGICLINKS,
		})
		if err != nil {
			return fmt.Errorf("open sysctl %q: %w", key, err)
		}
		n, writeErr := unix.Write(fd, []byte(value))
		closeErr := unix.Close(fd)
		if writeErr != nil {
			return fmt.Errorf("write sysctl %q: %w", key, writeErr)
		}
		if n != len(value) {
			return fmt.Errorf("short write to sysctl %q", key)
		}
		if closeErr != nil {
			return fmt.Errorf("close sysctl %q: %w", key, closeErr)
		}
	}
	return nil
}

func kernelSysctlMatches(rootfd int, path, expected string) bool {
	fd, err := unix.Openat2(rootfd, path, &unix.OpenHow{
		Flags:   unix.O_RDONLY | unix.O_CLOEXEC,
		Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_MAGICLINKS,
	})
	if err != nil {
		return false
	}
	defer unix.Close(fd)
	var data [4096]byte
	n, err := unix.Read(fd, data[:])
	return err == nil && n < len(data) && strings.TrimSpace(string(data[:n])) == strings.TrimSpace(expected)
}

// prepareContainerFuseDevice is the pre-mount stage. It creates only the
// missing mount target and avoids stacking a mount over an existing one.
func prepareContainerFuseDevice(rootfd, sourcefd int) error {
	_, err := prepareContainerFuseDeviceMount(rootfd, sourcefd)
	return err
}

func prepareContainerFuseDeviceMount(rootfd, sourcefd int) (bool, error) {
	devfd, err := openRootPath(rootfd, "/dev")
	if err != nil {
		return false, fmt.Errorf("open container /dev: %w", err)
	}
	defer unix.Close(devfd)
	var devstat unix.Stat_t
	if err := unix.Fstat(devfd, &devstat); err != nil {
		return false, err
	}
	if devstat.Mode&unix.S_IFMT != unix.S_IFDIR {
		return false, fmt.Errorf("container /dev is not a directory")
	}
	fd, err := unix.Openat(devfd, "fuse", unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_WRONLY, 0o666)
	if err == unix.EOVERFLOW {
		// A container /dev may be owned by a high host UID from its user
		// namespace. Host fsuid 0 is unmapped on that filesystem, so creating
		// the mount target fails with EOVERFLOW. Use /dev's mapped owner for
		// this one create, then restore the helper's filesystem credentials.
		oldGID, gidErr := unix.SetfsgidRetGid(int(devstat.Gid))
		if gidErr != nil {
			return false, fmt.Errorf("set container /dev fsgid: %w", gidErr)
		}
		oldUID, uidErr := unix.SetfsuidRetUid(int(devstat.Uid))
		if uidErr != nil {
			_ = unix.Setfsgid(oldGID)
			return false, fmt.Errorf("set container /dev fsuid: %w", uidErr)
		}
		fd, err = unix.Openat(devfd, "fuse", unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_WRONLY, 0o666)
		uidRestoreErr := unix.Setfsuid(oldUID)
		gidRestoreErr := unix.Setfsgid(oldGID)
		if uidRestoreErr != nil || gidRestoreErr != nil {
			if fd >= 0 {
				_ = unix.Close(fd)
			}
			return false, fmt.Errorf("restore FUSE helper filesystem credentials: uid: %v, gid: %v", uidRestoreErr, gidRestoreErr)
		}
	}
	if err == nil {
		_ = unix.Close(fd)
	} else if err != unix.EEXIST {
		return false, fmt.Errorf("create container %s: %w", fuseDevicePath, err)
	}
	target, err := openRootPath(rootfd, fuseDevicePath)
	if err != nil {
		return false, fmt.Errorf("open container %s: %w", fuseDevicePath, err)
	}
	defer unix.Close(target)
	var stat unix.Stat_t
	if err := unix.Fstat(target, &stat); err != nil {
		return false, err
	}
	if stat.Mode&unix.S_IFMT == unix.S_IFCHR && unix.Major(uint64(stat.Rdev)) == 10 && unix.Minor(uint64(stat.Rdev)) == 229 {
		mounted, err := fuseDeviceMounted(devfd, target)
		if err != nil {
			return false, fmt.Errorf("inspect container %s mount: %w", fuseDevicePath, err)
		}
		if mounted {
			return false, nil
		}
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFREG &&
		(stat.Mode&unix.S_IFMT != unix.S_IFCHR || unix.Major(uint64(stat.Rdev)) != 10 || unix.Minor(uint64(stat.Rdev)) != 229) {
		return false, fmt.Errorf("container %s is not a regular file or FUSE device", fuseDevicePath)
	}
	if err := unix.MoveMount(sourcefd, "", target, "", unix.MOVE_MOUNT_F_EMPTY_PATH|unix.MOVE_MOUNT_T_EMPTY_PATH); err != nil {
		return false, fmt.Errorf("mount container %s: %w", fuseDevicePath, err)
	}
	return true, nil
}

func fuseDeviceMounted(devfd, targetfd int) (bool, error) {
	devMount, err := fuseDeviceMountID(devfd)
	if err != nil {
		return false, err
	}
	targetMount, err := fuseDeviceMountID(targetfd)
	if err != nil {
		return false, err
	}
	return devMount != targetMount, nil
}

// The mount helper enters the container mount namespace before procfs exists.
// Read the mount ID from the already-open descriptor, not /proc/self/fdinfo.
func fuseDeviceMountID(fd int) (uint64, error) {
	var stat unix.Statx_t
	if err := unix.Statx(fd, "", unix.AT_EMPTY_PATH|unix.AT_STATX_SYNC_AS_STAT, unix.STATX_MNT_ID, &stat); err != nil {
		return 0, err
	}
	if stat.Mask&unix.STATX_MNT_ID == 0 {
		return 0, fmt.Errorf("statx did not return a mount ID")
	}
	return stat.Mnt_id, nil
}
