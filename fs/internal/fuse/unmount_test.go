package fuse

import (
	"errors"
	"testing"

	"golang.org/x/sys/unix"
)

func TestUnmountFuseAlreadyDetached(t *testing.T) {
	path := t.TempDir()
	if err := unix.Unmount(path, unix.MNT_DETACH); errors.Is(err, unix.EPERM) {
		t.Skip("unmount requires CAP_SYS_ADMIN")
	} else if !errors.Is(err, unix.EINVAL) {
		t.Fatalf("unexpected unmount probe result: %v", err)
	}
	if err := unmountFuse(path); err != nil {
		t.Fatalf("already detached FUSE mount: %v", err)
	}
}
