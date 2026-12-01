package recovery

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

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
