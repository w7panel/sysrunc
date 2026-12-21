package memfs

import (
	"fmt"
	"io"
	"os"

	"golang.org/x/sys/unix"
)

// NewReadOnly returns an independent, sealed memfd suitable for ADDFD.
// The caller owns the returned descriptor and must close it.
func NewReadOnly(name string, data []byte, mode os.FileMode) (int, error) {
	fd, err := unix.MemfdCreate(name, unix.MFD_CLOEXEC|unix.MFD_ALLOW_SEALING)
	if err != nil {
		return -1, err
	}
	defer unix.Close(fd)
	for len(data) != 0 {
		n, writeErr := unix.Write(fd, data)
		if writeErr == unix.EINTR {
			continue
		}
		if writeErr != nil {
			return -1, writeErr
		}
		if n == 0 {
			return -1, io.ErrShortWrite
		}
		data = data[n:]
	}
	if err := unix.Fchmod(fd, uint32(mode.Perm())); err != nil {
		return -1, err
	}
	seals := unix.F_SEAL_WRITE | unix.F_SEAL_GROW | unix.F_SEAL_SHRINK | unix.F_SEAL_SEAL
	if _, err := unix.FcntlInt(uintptr(fd), unix.F_ADD_SEALS, seals); err != nil {
		return -1, err
	}
	// Reopen instead of dup: ADDFD must not grant the tracee write access.
	return unix.Open(fmt.Sprintf("/proc/self/fd/%d", fd), unix.O_RDONLY|unix.O_CLOEXEC, 0)
}
