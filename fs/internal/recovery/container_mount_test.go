package recovery

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestMountRejectsReusedPID(t *testing.T) {
	start, err := containerProcessStartTime(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	err = MountContainerResources(context.Background(), "", "reused", os.Getpid(), start+1, false, nil, "", false)
	if err == nil || !strings.Contains(err.Error(), "process start time changed") {
		t.Fatalf("wrong process identity returned %v", err)
	}
}

func TestContainerMountRetryAndRollback(t *testing.T) {
	if os.Getenv("SYSRUNC_TEST_MOUNT_HELPER_CHILD") == "1" {
		if err := RunContainerMountHelper(); err == nil || !strings.Contains(err.Error(), "invalid special mount plan") {
			t.Fatalf("helper fault injection returned %v", err)
		}
		return
	}
	if os.Getenv("SYSRUNC_TEST_MOUNT_RETRY_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestContainerMountRetryAndRollback$", "-test.v")
		cmd.Env = append(os.Environ(), "SYSRUNC_TEST_MOUNT_RETRY_CHILD=1")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("mount namespace test failed: %v\n%s", err, output)
		} else {
			t.Logf("mount namespace child:\n%s", output)
		}
		return
	}
	// Mount namespaces are per-thread. Keep every mount operation in this
	// re-exec process on the thread that unshares the namespace.
	runtime.LockOSThread()
	if err := unix.Unshare(unix.CLONE_NEWNS); err == unix.EPERM {
		t.Skip("mount namespace requires CAP_SYS_ADMIN")
	} else if err != nil {
		t.Fatal(err)
	}
	if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	for _, name := range []string{"source", "other", "target"} {
		if err := os.Mkdir(filepath.Join(base, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	open := func(path string) int {
		fd, err := unix.Open(path, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		return fd
	}
	rootfd := open(base)
	defer unix.Close(rootfd)
	clone := func(path string) int {
		fd, err := unix.OpenTree(unix.AT_FDCWD, filepath.Join(base, path), unix.OPEN_TREE_CLONE|unix.OPEN_TREE_CLOEXEC)
		if err != nil {
			t.Fatal(err)
		}
		return fd
	}
	target := open(filepath.Join(base, "target"))
	defer unix.Close(target)
	first := clone("source")
	mounted, err := moveContainerMountIfNeeded(rootfd, first, target, "/target")
	unix.Close(first)
	if err != nil || !mounted {
		t.Fatalf("first mount: mounted=%t, err=%v", mounted, err)
	}
	// The original target fd may still refer to the covered inode. Reopen it
	// just as the mount helper does for each request.
	unix.Close(target)
	target = open(filepath.Join(base, "target"))
	retry := clone("source")
	mounted, err = moveContainerMountIfNeeded(rootfd, retry, target, "/target")
	unix.Close(retry)
	if err != nil || mounted {
		t.Fatalf("identical retry: mounted=%t, err=%v", mounted, err)
	}
	foreign := clone("other")
	mounted, err = moveContainerMountIfNeeded(rootfd, foreign, target, "/target")
	unix.Close(foreign)
	if err == nil || mounted || !strings.Contains(err.Error(), "different mount") {
		t.Fatalf("foreign mount must be rejected: mounted=%t, err=%v", mounted, err)
	}
	if err := rollbackContainerMounts(rootfd, []installedContainerMount{{path: "/target"}}); err != nil {
		t.Fatal(err)
	}
	parentID, err := fuseDeviceMountID(rootfd)
	if err != nil {
		t.Fatal(err)
	}
	current := open(filepath.Join(base, "target"))
	defer unix.Close(current)
	currentID, err := fuseDeviceMountID(current)
	if err != nil || currentID != parentID {
		t.Fatalf("rollback left mount: current=%d parent=%d err=%v", currentID, parentID, err)
	}

	// Run the real re-exec helper with a valid first mount followed by an
	// invalid second entry. The error path must undo the first mount itself.
	nsfd, err := unix.Open("/proc/self/ns/mnt", unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	pidfd, err := unix.PidfdOpen(os.Getpid(), 0)
	if err != nil {
		unix.Close(nsfd)
		t.Fatal(err)
	}
	files := []*os.File{
		os.NewFile(uintptr(nsfd), "mount namespace"),
		os.NewFile(uintptr(rootfd), "container root"),
		os.NewFile(uintptr(pidfd), "parent pidfd"),
		os.NewFile(uintptr(clone("source")), "source mount"),
	}
	defer files[0].Close()
	defer files[2].Close()
	defer files[3].Close()
	data, err := json.Marshal(containerMountPlan{SpecialPaths: []string{"/target", "relative"}, SpecialStartFD: 6})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestContainerMountRetryAndRollback$", "-test.v")
	cmd.Env = append(os.Environ(), "SYSRUNC_TEST_MOUNT_HELPER_CHILD=1")
	cmd.ExtraFiles = files
	cmd.Stdin = bytes.NewReader(data)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("mount helper fault injection failed: %v\n%s", err, output)
	}
	after := open(filepath.Join(base, "target"))
	defer unix.Close(after)
	afterID, err := fuseDeviceMountID(after)
	if err != nil || afterID != parentID {
		t.Fatalf("helper left a partial mount: current=%d parent=%d err=%v", afterID, parentID, err)
	}
}

func TestSpecialMountPropagationKeepsRuntimeMountsOffPVC(t *testing.T) {
	for _, path := range builtinSpecialPaths {
		if got := specialMountPropagation(path); got != unix.MS_SLAVE {
			t.Errorf("%s special mount propagation = %d, want MS_SLAVE", path, got)
		}
	}
	if got := specialMountPropagation("/run/k3s"); got != unix.MS_SLAVE {
		t.Errorf("/run/k3s special mount propagation = %d, want MS_SLAVE", got)
	}
	if got := specialMountPropagation("/srv/custom"); got != unix.MS_SHARED {
		t.Errorf("custom special mount propagation = %d, want MS_SHARED", got)
	}
}

func TestPrepareContainerFuseDeviceRejectsSymlink(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "dev"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(root, "dev/fuse")); err != nil {
		t.Fatal(err)
	}
	rootfd, err := unix.Open(root, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(rootfd)
	if err := prepareContainerFuseDevice(rootfd, -1); err == nil {
		t.Fatal("a symlink must not be used as a FUSE mount target")
	}
	info, err := os.Lstat(filepath.Join(root, "dev/fuse"))
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("FUSE mount target changed: %v, %v", info, err)
	}
}

func TestFuseDeviceMounted(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "fuse")
	if err := os.WriteFile(target, nil, 0o666); err != nil {
		t.Fatal(err)
	}
	open := func(path string) int {
		fd, err := unix.Open(path, unix.O_PATH|unix.O_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		return fd
	}
	rootfd, targetfd := open(root), open(target)
	defer unix.Close(rootfd)
	defer unix.Close(targetfd)
	mounted, err := fuseDeviceMounted(rootfd, targetfd)
	if err != nil || mounted {
		t.Fatalf("ordinary file reported as mount: mounted=%t, err=%v", mounted, err)
	}

	parentfd, procfd := open("/"), open("/proc")
	defer unix.Close(parentfd)
	defer unix.Close(procfd)
	mounted, err = fuseDeviceMounted(parentfd, procfd)
	if err != nil || !mounted {
		t.Fatalf("/proc mount not detected: mounted=%t, err=%v", mounted, err)
	}
}

func TestFuseDeviceMountedWithoutProc(t *testing.T) {
	if os.Getenv("SYSRUNC_TEST_NO_PROC") == "1" {
		parentfd, err := unix.Open("/", unix.O_PATH|unix.O_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer unix.Close(parentfd)
		procfd, err := unix.Open("/proc", unix.O_PATH|unix.O_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer unix.Close(procfd)
		if err := unix.Chroot(os.Getenv("SYSRUNC_TEST_CHROOT")); err == unix.EPERM {
			t.Skip("chroot requires CAP_SYS_CHROOT")
		} else if err != nil {
			t.Fatal(err)
		}
		if err := unix.Chdir("/"); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat("/proc/self/fdinfo"); !os.IsNotExist(err) {
			t.Fatalf("test chroot unexpectedly has procfs: %v", err)
		}
		mounted, err := fuseDeviceMounted(parentfd, procfd)
		if err != nil || !mounted {
			t.Fatalf("mount ID lookup needs procfs: mounted=%t, err=%v", mounted, err)
		}
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestFuseDeviceMountedWithoutProc$")
	cmd.Env = append(os.Environ(), "SYSRUNC_TEST_NO_PROC=1", "SYSRUNC_TEST_CHROOT="+t.TempDir())
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("subprocess failed: %v\n%s", err, output)
	}
}

func TestKubeletSharedSlavePropagation(t *testing.T) {
	if os.Getenv("SYSRUNC_TEST_KUBELET_PROPAGATION_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestKubeletSharedSlavePropagation$", "-test.v")
		cmd.Env = append(os.Environ(), "SYSRUNC_TEST_KUBELET_PROPAGATION_CHILD=1")
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("propagation child: %v\n%s", err, output)
		}
		t.Logf("%s", output)
		return
	}
	runtime.LockOSThread()
	if err := unix.Unshare(unix.CLONE_NEWNS); err == unix.EPERM {
		t.Skip("mount namespace requires CAP_SYS_ADMIN")
	} else if err != nil {
		t.Fatal(err)
	}
	if err := unix.Mount("", "/", "", unix.MS_PRIVATE|unix.MS_REC, ""); err != nil {
		t.Fatal(err)
	}
	for _, specialPath := range []string{"/var/lib/kubelet", "/tmp/cert-manager-csi-driver"} {
		base := t.TempDir()
		host, target, peer := filepath.Join(base, "host"), filepath.Join(base, "target"), filepath.Join(base, "peer")
		for _, path := range []string{host, target, peer} {
			if err := os.MkdirAll(filepath.Join(path, "pods"), 0755); err != nil {
				t.Fatal(err)
			}
		}
		mount := func(source, target string, flags uintptr) {
			t.Helper()
			if err := unix.Mount(source, target, "", flags, ""); err != nil {
				t.Fatal(err)
			}
		}
		mount(host, host, unix.MS_BIND)
		mount("", host, unix.MS_SHARED)
		mount(host, target, unix.MS_BIND)
		fd, err := unix.Open(target, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer unix.Close(fd)
		// Repeat to exercise the mount helper retry path as well.
		for i := 0; i < 2; i++ {
			if err := setSpecialMountPropagation(fd, specialPath); err != nil {
				t.Fatal(err)
			}
		}
		info, err := os.ReadFile("/proc/self/mountinfo")
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, line := range strings.Split(string(info), "\n") {
			fields := strings.Fields(line)
			if len(fields) > 6 && fields[4] == target {
				found = strings.Contains(line, " shared:") && strings.Contains(line, " master:")
			}
		}
		if !found {
			t.Fatalf("%s must be shared-slave: %s", specialPath, info)
		}
		mount(target, peer, unix.MS_BIND)
		if err := unix.Mount("tmpfs", filepath.Join(target, "pods"), "tmpfs", 0, ""); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(target, "pods", "marker"), []byte("csi"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(peer, "pods", "marker")); err != nil {
			t.Fatalf("CSI peer did not receive mount: %v", err)
		}
		if _, err := os.Stat(filepath.Join(host, "pods", "marker")); !os.IsNotExist(err) {
			t.Fatalf("nested mount leaked onto host PVC: %v", err)
		}
		// Detach the private test tree before TempDir cleanup.
		for _, path := range []string{peer, target, host} {
			if err := unix.Unmount(path, unix.MNT_DETACH); err != nil {
				t.Fatal(err)
			}
		}
	}
}
