package recovery

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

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
