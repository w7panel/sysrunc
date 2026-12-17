package seccomp

import (
	"context"
	"fmt"
	"net"
	"os"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"
)

// systemd owns a duplicate of each seccomp listener across daemon replacement.
// Confirm added descriptors through D-Bus before acknowledging runc. Removal
// is best effort after sending systemd the remove notification: waiting for a
// busy manager would block cleanup of other listeners.
type fdStore struct {
	mu      sync.Mutex
	notify  string
	bus     *dbus.Conn
	unit    dbus.BusObject
	names   map[int]string
	timeout time.Duration
}

func (s *fdStore) Close() error { return s.bus.Close() }

type storedFD struct {
	Name      string
	Mode      uint32
	DevMajor  uint32
	DevMinor  uint32
	Inode     uint64
	RdevMajor uint32
	RdevMinor uint32
	Path      string
	Flags     uint32
}

// systemd can take several seconds to service D-Bus and notify barriers on a
// busy host, particularly while the installer restarts K3s and Sysrunc.
const fdStoreOperationTimeout = 30 * time.Second
const fdStoreConfirmationTimeout = 90 * time.Second

func newFDStore() (*fdStore, error) {
	address := os.Getenv("NOTIFY_SOCKET")
	if address == "" {
		return nil, fmt.Errorf("session recovery requires systemd NOTIFY_SOCKET and fd store")
	}
	bus, err := dbus.SystemBusPrivate()
	if err != nil {
		return nil, err
	}
	if err := bus.Auth(nil); err != nil {
		bus.Close()
		return nil, err
	}
	if err := bus.Hello(); err != nil {
		bus.Close()
		return nil, err
	}
	var path dbus.ObjectPath
	ctx, cancel := context.WithTimeout(context.Background(), fdStoreOperationTimeout)
	defer cancel()
	err = bus.Object("org.freedesktop.systemd1", "/org/freedesktop/systemd1").CallWithContext(ctx, "org.freedesktop.systemd1.Manager.GetUnitByPID", 0, uint32(os.Getpid())).Store(&path)
	if err != nil {
		bus.Close()
		return nil, err
	}
	store := &fdStore{notify: address, bus: bus, unit: bus.Object("org.freedesktop.systemd1", path), names: make(map[int]string)}
	max, err := store.unit.GetProperty("org.freedesktop.systemd1.Service.FileDescriptorStoreMax")
	if err != nil {
		bus.Close()
		return nil, err
	}
	capacity, ok := max.Value().(uint32)
	if !ok || capacity == 0 {
		bus.Close()
		return nil, fmt.Errorf("session recovery requires FileDescriptorStoreMax>0")
	}
	preserve, err := store.unit.GetProperty("org.freedesktop.systemd1.Service.FileDescriptorStorePreserve")
	if err != nil {
		bus.Close()
		return nil, err
	}
	if preserve.Value() != "yes" {
		bus.Close()
		return nil, fmt.Errorf("session recovery requires FileDescriptorStorePreserve=yes")
	}
	if _, err := store.entries(); err != nil {
		bus.Close()
		return nil, fmt.Errorf("systemd fd store unavailable: %w", err)
	}
	return store, nil
}

func (s *fdStore) entries() ([]storedFD, error) {
	return s.entriesWithTimeout(fdStoreOperationTimeout)
}

func (s *fdStore) entriesWithTimeout(timeout time.Duration) ([]storedFD, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var entries []storedFD
	err := s.unit.CallWithContext(ctx, "org.freedesktop.systemd1.Service.DumpFileDescriptorStore", 0).Store(&entries)
	return entries, err
}

func notifyStore(address, message string, fd int) error {
	conn, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: address, Net: "unixgram"})
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := conn.SetWriteDeadline(time.Now().Add(fdStoreOperationTimeout)); err != nil {
		return err
	}
	raw, err := conn.SyscallConn()
	if err != nil {
		return err
	}
	var rights []byte
	if fd >= 0 {
		rights = unix.UnixRights(fd)
	}
	var sendErr error
	if err := raw.Write(func(socket uintptr) bool {
		_, sendErr = unix.SendmsgN(int(socket), []byte(message), rights, nil, 0)
		return sendErr != unix.EAGAIN && sendErr != unix.EWOULDBLOCK
	}); err != nil {
		return err
	}
	return sendErr
}

func (s *fdStore) waitForEntry(name string, fd int, present bool) error {
	var stat unix.Stat_t
	if present {
		if err := unix.Fstat(fd, &stat); err != nil {
			return err
		}
	}
	timeout := s.timeout
	if timeout == 0 {
		timeout = fdStoreConfirmationTimeout
	}
	deadline := time.Now().Add(timeout)
	var lastErr error
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			break
		}
		queryTimeout := fdStoreOperationTimeout
		if remaining < queryTimeout {
			queryTimeout = remaining
		}
		entries, err := s.entriesWithTimeout(queryTimeout)
		if err != nil {
			lastErr = err
		} else {
			found := false
			for _, entry := range entries {
				if entry.Name != name {
					continue
				}
				if !present || entry.Inode == stat.Ino && entry.DevMajor == unix.Major(uint64(stat.Dev)) && entry.DevMinor == unix.Minor(uint64(stat.Dev)) {
					found = true
					break
				}
			}
			if found == present {
				return nil
			}
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if lastErr != nil {
		return fmt.Errorf("systemd fd store did not confirm %s: %w", name, lastErr)
	}
	return fmt.Errorf("systemd fd store did not confirm %s (present=%t)", name, present)
}

func (s *fdStore) add(fd int, name string) error {
	s.mu.Lock()
	// Track even a failed/uncertain send so the rejected registration can
	// remove a descriptor the manager may already have accepted.
	s.names[fd] = name
	s.mu.Unlock()
	if err := notifyStore(s.notify, "FDSTORE=1\nFDPOLL=0\nFDNAME="+name, fd); err != nil {
		return err
	}
	return s.waitForEntry(name, fd, true)
}

func (s *fdStore) remove(fd int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	name, ok := s.names[fd]
	if !ok {
		return nil
	}
	if err := notifyStore(s.notify, "FDSTOREREMOVE=1\nFDNAME="+name, -1); err != nil {
		return err
	}
	delete(s.names, fd)
	return nil
}
