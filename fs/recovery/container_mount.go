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

// MountContainerResources attaches FUSE and persistent special-directory mounts to
// a paused container. The helper joins the container's mount namespace and, when
// applying sysctls, the namespaces that give those keys their values. The
// daemon never changes its own namespace.
func MountContainerResources(ctx context.Context, mountpoint, id string, pid int, readonly bool, sysctl map[string]string, special string, fuseEnabled bool) error {
	if id == "" || id == "." || id == ".." || id != filepath.Base(id) || strings.ContainsAny(id, "/\x00") || pid <= 0 {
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
func RunContainerMountHelper() error {
	var plan containerMountPlan
	if err := json.NewDecoder(os.Stdin).Decode(&plan); err != nil {
		return err
	}
	if (plan.FuseEnabled && len(plan.Paths) != len(containerFusePaths)) || (!plan.FuseEnabled && len(plan.Paths) != 0) {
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
	if !plan.Readonly && plan.FuseEnabled {
		if err := prepareContainerFuseDevice(4, 6); err != nil {
			return fmt.Errorf("prepare container FUSE device: %w", err)
		}
	}
	for i, path := range plan.SpecialPaths {
		if !validSpecialPath(path) || plan.SpecialStartFD < 6 {
			return fmt.Errorf("invalid special mount plan")
		}
		if err := processAlive(5); err != nil {
			return err
		}
		target, err := ensureContainerDirectory(4, path)
		if err != nil {
			return fmt.Errorf("open special destination %q: %w", path, err)
		}
		err = unix.MoveMount(plan.SpecialStartFD+i, "", target, "", unix.MOVE_MOUNT_F_EMPTY_PATH|unix.MOVE_MOUNT_T_EMPTY_PATH)
		unix.Close(target)
		if err == nil {
			target, err = openRootPath(4, path)
			if err == nil {
				err = unix.MountSetattr(target, "", unix.AT_EMPTY_PATH|unix.AT_RECURSIVE, &unix.MountAttr{Propagation: specialMountPropagation(path)})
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
	if len(plan.Sysctl) != 0 {
		if err := applyContainerSysctls(plan); err != nil {
			return err
		}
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
	if err == unix.EOVERFLOW {
		// A container /dev may be owned by a high host UID from its user
		// namespace. Host fsuid 0 is unmapped on that filesystem, so creating
		// the mount target fails with EOVERFLOW. Use /dev's mapped owner for
		// this one create, then restore the helper's filesystem credentials.
		oldGID, gidErr := unix.SetfsgidRetGid(int(devstat.Gid))
		if gidErr != nil {
			return fmt.Errorf("set container /dev fsgid: %w", gidErr)
		}
		oldUID, uidErr := unix.SetfsuidRetUid(int(devstat.Uid))
		if uidErr != nil {
			_ = unix.Setfsgid(oldGID)
			return fmt.Errorf("set container /dev fsuid: %w", uidErr)
		}
		fd, err = unix.Openat(devfd, "fuse", unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_WRONLY, 0o666)
		uidRestoreErr := unix.Setfsuid(oldUID)
		gidRestoreErr := unix.Setfsgid(oldGID)
		if uidRestoreErr != nil || gidRestoreErr != nil {
			if fd >= 0 {
				_ = unix.Close(fd)
			}
			return fmt.Errorf("restore FUSE helper filesystem credentials: uid: %v, gid: %v", uidRestoreErr, gidRestoreErr)
		}
	}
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
		mounted, err := fuseDeviceMounted(devfd, target)
		if err != nil {
			return fmt.Errorf("inspect container %s mount: %w", fuseDevicePath, err)
		}
		if mounted {
			return nil
		}
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFREG &&
		(stat.Mode&unix.S_IFMT != unix.S_IFCHR || unix.Major(uint64(stat.Rdev)) != 10 || unix.Minor(uint64(stat.Rdev)) != 229) {
		return fmt.Errorf("container %s is not a regular file or FUSE device", fuseDevicePath)
	}
	if err := unix.MoveMount(sourcefd, "", target, "", unix.MOVE_MOUNT_F_EMPTY_PATH|unix.MOVE_MOUNT_T_EMPTY_PATH); err != nil {
		return fmt.Errorf("mount container %s: %w", fuseDevicePath, err)
	}
	return nil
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
