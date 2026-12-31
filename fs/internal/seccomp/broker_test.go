package seccomp

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestFDBrokerRetainsDescriptorAcrossClientClose(t *testing.T) {
	path := filepath.Join(t.TempDir(), "broker.sock")
	broker, err := NewFDBroker(path)
	if err != nil {
		t.Fatal(err)
	}
	defer broker.Close()
	done := make(chan error, 1)
	go func() { done <- broker.Serve() }()
	defer func() {
		broker.Close()
		if err := <-done; err != nil && !errors.Is(err, net.ErrClosed) {
			t.Errorf("broker serve: %v", err)
		}
	}()

	name, err := (listenerIdentity{container: "container", initPID: 11, initStart: 22, pid: 33, start: 44}).name()
	if err != nil {
		t.Fatal(err)
	}
	var pipe [2]int
	if err := unix.Pipe2(pipe[:], unix.O_CLOEXEC); err != nil {
		t.Fatal(err)
	}
	defer unix.Close(pipe[1])
	client := NewBrokerClient(path)
	if err := client.Add(pipe[0], name); err != nil {
		t.Fatal(err)
	}
	unix.Close(pipe[0])
	if names, err := client.List(); err != nil || len(names) != 1 || names[0] != name {
		t.Fatalf("stored names = %v, %v", names, err)
	}
	store, inherited, err := newBrokerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(inherited) != 1 || store.name(inherited[0]) != name {
		t.Fatalf("restored descriptors = %v, name = %q", inherited, store.name(inherited[0]))
	}
	fd := inherited[0]
	defer unix.Close(fd)
	if _, err := unix.Write(pipe[1], []byte("retained")); err != nil {
		t.Fatal(err)
	}
	data := make([]byte, 8)
	if n, err := unix.Read(fd, data); err != nil || n != len(data) || string(data) != "retained" {
		t.Fatalf("recovered fd read %q (%d): %v", data, n, err)
	}
	if err := store.remove(fd); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Get(name); err == nil {
		t.Fatal("removed descriptor remained available")
	}
}

func TestFDBrokerReclaimsStaleSocket(t *testing.T) {
	path := filepath.Join(t.TempDir(), "broker.sock")
	stale, err := net.ListenUnix("unixpacket", &net.UnixAddr{Name: path, Net: "unixpacket"})
	if err != nil {
		t.Fatal(err)
	}
	stale.SetUnlinkOnClose(false)
	if err := stale.Close(); err != nil {
		t.Fatal(err)
	}
	broker, err := NewFDBroker(path)
	if err != nil {
		t.Fatal(err)
	}
	defer broker.Close()
	if _, err := NewFDBroker(path); err == nil {
		t.Fatal("a second broker replaced the live broker")
	}
}

func TestFDBrokerPreservesNonSocketPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "broker.sock")
	if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewFDBroker(path); err == nil {
		t.Fatal("non-socket path was accepted")
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "keep" {
		t.Fatalf("non-socket path changed: %q, %v", data, err)
	}
}

func TestFDBrokerFDStoreRequiresSystemd(t *testing.T) {
	path := filepath.Join(t.TempDir(), "broker.sock")
	t.Setenv("SYSRUNC_FD_BROKER_FDSTORE", "1")
	t.Setenv("NOTIFY_SOCKET", "")
	if _, err := NewFDBroker(path); err == nil {
		t.Fatal("broker started without a systemd FD store")
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed broker left socket behind: %v", err)
	}
	t.Setenv("SYSRUNC_FD_BROKER_FDSTORE", "")
	broker, err := NewFDBroker(path)
	if err != nil {
		t.Fatalf("broker could not retry after failed FD store initialization: %v", err)
	}
	defer broker.Close()
}

func TestFDBrokerRequestDeadlinesCoverSystemdStore(t *testing.T) {
	if got := brokerRequestTimeout("add"); got <= fdStoreOperationTimeout+fdStoreConfirmationTimeout {
		t.Fatalf("add deadline %s does not cover FD store notification and confirmation %s", got, fdStoreOperationTimeout+fdStoreConfirmationTimeout)
	}
	if got := brokerRequestTimeout("remove"); got <= fdStoreOperationTimeout {
		t.Fatalf("remove deadline %s does not cover FD store notification %s", got, fdStoreOperationTimeout)
	}
	if got := brokerRequestTimeout("get"); got >= fdStoreOperationTimeout {
		t.Fatalf("read-only broker deadline %s is unexpectedly long", got)
	}
}

func TestFDBrokerReadsContinueWhileRegistrationWaits(t *testing.T) {
	path := filepath.Join(t.TempDir(), "broker.sock")
	broker, err := NewFDBroker(path)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- broker.Serve() }()
	defer func() {
		broker.Close()
		if err := <-done; err != nil && !errors.Is(err, net.ErrClosed) {
			t.Errorf("broker serve: %v", err)
		}
	}()
	client := NewBrokerClient(path)
	first, err := (listenerIdentity{container: "first", initPID: 11, initStart: 22}).name()
	if err != nil {
		t.Fatal(err)
	}
	second, err := (listenerIdentity{container: "second", initPID: 11, initStart: 22}).name()
	if err != nil {
		t.Fatal(err)
	}
	var firstPipe, secondPipe [2]int
	if err := unix.Pipe2(firstPipe[:], unix.O_CLOEXEC); err != nil {
		t.Fatal(err)
	}
	defer unix.Close(firstPipe[0])
	defer unix.Close(firstPipe[1])
	if err := unix.Pipe2(secondPipe[:], unix.O_CLOEXEC); err != nil {
		t.Fatal(err)
	}
	defer unix.Close(secondPipe[0])
	defer unix.Close(secondPipe[1])
	if err := client.Add(firstPipe[0], first); err != nil {
		t.Fatal(err)
	}

	broker.opMu.Lock()
	locked := true
	defer func() {
		if locked {
			broker.opMu.Unlock()
		}
	}()
	addDone := make(chan error, 1)
	go func() { addDone <- client.Add(secondPipe[0], second) }()
	select {
	case err := <-addDone:
		t.Fatalf("registration did not wait for the write lock: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	readDone := make(chan error, 1)
	go func() {
		names, err := client.List()
		if err != nil {
			readDone <- err
			return
		}
		if len(names) != 1 || names[0] != first {
			readDone <- fmt.Errorf("stored names during registration: %v", names)
			return
		}
		fd, err := client.Get(first)
		if err == nil {
			unix.Close(fd)
		}
		readDone <- err
	}()
	select {
	case err := <-readDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("existing listener queries blocked behind registration")
	}
	broker.opMu.Unlock()
	locked = false
	if err := <-addDone; err != nil {
		t.Fatal(err)
	}
}

type rejectingBrokerStore struct {
	mu       sync.Mutex
	fds      map[int]string
	addCount int
}

func (s *rejectingBrokerStore) add(fd int, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.addCount++
	if s.addCount == 2 {
		return fmt.Errorf("simulated systemd store failure")
	}
	s.fds[fd] = name
	return nil
}

func (s *rejectingBrokerStore) remove(fd int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.fds, fd)
	return nil
}

func (s *rejectingBrokerStore) entries() ([]storedFD, error) { return nil, nil }
func (s *rejectingBrokerStore) Close() error                 { return nil }

func (s *rejectingBrokerStore) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.fds)
}

func TestFDBrokerReplacementFailureRetainsPreviousListener(t *testing.T) {
	path := filepath.Join(t.TempDir(), "broker.sock")
	broker, err := NewFDBroker(path)
	if err != nil {
		t.Fatal(err)
	}
	store := &rejectingBrokerStore{fds: make(map[int]string)}
	broker.store = store
	done := make(chan error, 1)
	go func() { done <- broker.Serve() }()
	defer func() {
		broker.Close()
		if err := <-done; err != nil && !errors.Is(err, net.ErrClosed) {
			t.Errorf("broker serve: %v", err)
		}
	}()
	name, err := (listenerIdentity{container: "replace", initPID: 11, initStart: 22}).name()
	if err != nil {
		t.Fatal(err)
	}
	var first, second [2]int
	if err := unix.Pipe2(first[:], unix.O_CLOEXEC); err != nil {
		t.Fatal(err)
	}
	defer unix.Close(first[0])
	defer unix.Close(first[1])
	if err := unix.Pipe2(second[:], unix.O_CLOEXEC); err != nil {
		t.Fatal(err)
	}
	defer unix.Close(second[0])
	defer unix.Close(second[1])
	client := NewBrokerClient(path)
	if err := client.Add(first[0], name); err != nil {
		t.Fatal(err)
	}
	if err := client.Add(second[0], name); err == nil {
		t.Fatal("replacement unexpectedly succeeded")
	}
	fd, err := client.Get(name)
	if err != nil {
		t.Fatalf("previous listener disappeared after failed replacement: %v", err)
	}
	defer unix.Close(fd)
	if _, err := unix.Write(first[1], []byte("old")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 3)
	if n, err := unix.Read(fd, buf); err != nil || n != 3 || string(buf) != "old" {
		t.Fatalf("previous listener content = %q (%d): %v", buf, n, err)
	}
	if got := store.count(); got != 1 {
		t.Fatalf("stored listener count after rollback = %d, want 1", got)
	}
	if err := client.Add(second[0], name); err != nil {
		t.Fatalf("replacement did not succeed after store recovered: %v", err)
	}
	replaced, err := client.Get(name)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(replaced)
	if _, err := unix.Write(second[1], []byte("new")); err != nil {
		t.Fatal(err)
	}
	if n, err := unix.Read(replaced, buf); err != nil || n != 3 || string(buf) != "new" {
		t.Fatalf("replacement listener content = %q (%d): %v", buf, n, err)
	}
	if got := store.count(); got != 1 {
		t.Fatalf("stored listener count after replacement = %d, want 1", got)
	}
}
