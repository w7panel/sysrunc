package seccomp

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	systemd "github.com/coreos/go-systemd/daemon"
	"github.com/opencontainers/runc/libcontainer/system"
	libseccomp "github.com/seccomp/libseccomp-golang"
	unixIpc "github.com/w7panel/sysrunc/pkg/ipc/unix"
	"golang.org/x/sys/unix"
)

// Run the compiled test binary as a dedicated systemd unit with
// SYSRUNC_BROKER_FDSTORE_TEST_DIR set, Restart=on-failure, KillMode=process,
// NotifyAccess=main, FileDescriptorStoreMax>0 and
// FileDescriptorStorePreserve=yes. It must not share the installed broker unit.
func TestFDBrokerSystemdRestart(t *testing.T) {
	dir := os.Getenv("SYSRUNC_BROKER_FDSTORE_TEST_DIR")
	if dir == "" {
		t.Skip("requires an isolated systemd service")
	}
	runFDBrokerSystemdTest(t, dir, false)
}

// An isolated unit starts without broker FD store, reloads through
// TestFDBrokerSystemdHandoffHelper, then restarts with stored listeners.
func TestFDBrokerSystemdHandoff(t *testing.T) {
	dir := os.Getenv("SYSRUNC_BROKER_HANDOFF_TEST_DIR")
	if dir == "" {
		t.Skip("requires an isolated systemd service")
	}
	runFDBrokerSystemdTest(t, dir, true)
}

func TestFDBrokerSystemdHandoffHelper(t *testing.T) {
	dir := os.Getenv("SYSRUNC_BROKER_HANDOFF_TEST_DIR")
	if dir == "" {
		t.Skip("requires an isolated systemd service")
	}
	if err := HandoffFDBrokerToSystemd(filepath.Join(dir, "broker.sock")); err != nil {
		t.Fatal(err)
	}
}

func runFDBrokerSystemdTest(t *testing.T, dir string, legacyHandoff bool) {
	if !legacyHandoff {
		t.Setenv("SYSRUNC_FD_BROKER_FDSTORE", "1")
	} else if _, err := os.Stat(filepath.Join(dir, "pending")); errors.Is(err, os.ErrNotExist) {
		t.Setenv("SYSRUNC_FD_BROKER_FDSTORE", "")
	} else {
		t.Setenv("SYSRUNC_FD_BROKER_FDSTORE", "1")
	}
	path := filepath.Join(dir, "broker.sock")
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
	if _, err := systemd.SdNotify(false, systemd.SdNotifyReady); err != nil {
		t.Fatal(err)
	}

	client := NewBrokerClient(path)
	phase := filepath.Join(dir, "pending")
	if _, err := os.Stat(phase); errors.Is(err, os.ErrNotExist) {
		socket := filepath.Join(dir, "tracee.sock")
		server, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
		if err != nil {
			t.Fatal(err)
		}
		defer server.Close()
		server.SetDeadline(time.Now().Add(10 * time.Second))
		binary, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		worker := exec.Command(binary, "-test.run=^TestSystemdFDStoreTracee$", "-test.v")
		worker.Env = append(os.Environ(), "SYSBOX_FDSTORE_TEST_DIR="+dir)
		worker.Stdout, worker.Stderr = os.Stdout, os.Stderr
		if err := worker.Start(); err != nil {
			t.Fatal(err)
		}
		conn, err := server.AcceptUnix()
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		pid, _, fd, err := unixIpc.RecvSeccompInitMsg(conn)
		if err != nil {
			t.Fatal(err)
		}
		stat, err := system.Stat(int(pid))
		if err != nil {
			t.Fatal(err)
		}
		name, err := (listenerIdentity{"broker-probe", uint32(pid), stat.StartTime, uint32(pid), stat.StartTime}).name()
		if err != nil {
			t.Fatal(err)
		}
		if err := client.Add(int(fd), name); err != nil {
			t.Fatal(err)
		}
		unix.Close(int(fd))
		if err := unixIpc.SendSeccompInitAckMsg(conn); err != nil {
			t.Fatal(err)
		}
		held, err := client.Get(name)
		if err != nil {
			t.Fatal(err)
		}
		poll := []unix.PollFd{{Fd: int32(held), Events: unix.POLLIN}}
		if _, err := unix.Poll(poll, 10000); err != nil || poll[0].Revents&unix.POLLIN == 0 {
			t.Fatalf("no pending seccomp request: %v %v", poll, err)
		}
		unix.Close(held)
		if err := os.WriteFile(phase, []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
		if legacyHandoff {
			fmt.Println("legacy broker owns listener; waiting for handoff and restart")
			select {}
		}
		fmt.Println("broker stored listener; crashing with syscall pending")
		os.Exit(23)
	}
	name, err := os.ReadFile(phase)
	if err != nil {
		t.Fatal(err)
	}
	names, err := client.List()
	if err != nil || len(names) != 1 || names[0] != string(name) {
		t.Fatalf("restored broker listeners = %v: %v", names, err)
	}
	fd, err := client.Get(string(name))
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	request, err := libseccomp.NotifReceive(libseccomp.ScmpFd(fd))
	if err != nil {
		t.Fatal(err)
	}
	if err := libseccomp.NotifRespond(libseccomp.ScmpFd(fd), &libseccomp.ScmpNotifResp{ID: request.ID, Val: 424242}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		result, err := os.ReadFile(filepath.Join(dir, "result"))
		if err == nil {
			if string(result) != "424242" {
				t.Fatalf("tracee result %s", result)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("tracee did not resume after broker restart")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := client.Remove(string(name)); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(10 * time.Second)
	for {
		entries, err := broker.store.entries()
		if err == nil && len(entries) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("broker FD store not empty after removal: %v %v", entries, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := os.WriteFile(filepath.Join(dir, "passed"), []byte("pending syscall survived broker restart; store cleaned\n"), 0600); err != nil {
		t.Fatal(err)
	}
}

type uncertainSystemdBrokerStore struct {
	*fdStore
	adds int
}

func (s *uncertainSystemdBrokerStore) add(fd int, name string) error {
	if err := s.fdStore.add(fd, name); err != nil {
		return err
	}
	s.adds++
	if s.adds == 2 {
		return fmt.Errorf("simulated lost systemd add acknowledgement")
	}
	return nil
}

// Run only in a dedicated transient systemd unit. The second add succeeds
// in the real FD Store but reports an uncertain result to the broker, forcing
// removal of that new copy and restoration of the old one.
func TestFDBrokerSystemdReplacementRollback(t *testing.T) {
	dir := os.Getenv("SYSRUNC_BROKER_ROLLBACK_TEST_DIR")
	if dir == "" {
		t.Skip("requires an isolated systemd service")
	}
	t.Setenv("SYSRUNC_FD_BROKER_FDSTORE", "1")
	broker, err := NewFDBroker(filepath.Join(dir, "broker.sock"))
	if err != nil {
		t.Fatal(err)
	}
	store := &uncertainSystemdBrokerStore{fdStore: broker.store.(*fdStore)}
	broker.store = store
	done := make(chan error, 1)
	go func() { done <- broker.Serve() }()
	defer func() {
		broker.Close()
		if err := <-done; err != nil && !errors.Is(err, net.ErrClosed) {
			t.Errorf("broker serve: %v", err)
		}
	}()
	if _, err := systemd.SdNotify(false, systemd.SdNotifyReady); err != nil {
		t.Fatal(err)
	}
	name, err := (listenerIdentity{"rollback-probe", uint32(os.Getpid()), 1, 0, 0}).name()
	if err != nil {
		t.Fatal(err)
	}
	var oldPipe, newPipe [2]int
	if err := unix.Pipe2(oldPipe[:], unix.O_CLOEXEC); err != nil {
		t.Fatal(err)
	}
	defer unix.Close(oldPipe[0])
	defer unix.Close(oldPipe[1])
	if err := unix.Pipe2(newPipe[:], unix.O_CLOEXEC); err != nil {
		t.Fatal(err)
	}
	defer unix.Close(newPipe[0])
	defer unix.Close(newPipe[1])
	client := NewBrokerClient(filepath.Join(dir, "broker.sock"))
	if err := client.Add(oldPipe[0], name); err != nil {
		t.Fatal(err)
	}
	if err := client.Add(newPipe[0], name); err == nil {
		t.Fatal("uncertain replacement unexpectedly succeeded")
	}
	checkStored := func(want int) {
		t.Helper()
		var stat unix.Stat_t
		if err := unix.Fstat(want, &stat); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(10 * time.Second)
		for {
			entries, err := store.entries()
			if err == nil && len(entries) == 1 && entries[0].Name == name && entries[0].Inode == stat.Ino {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("systemd FD Store did not settle on expected listener: %v %v", entries, err)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	checkStored(oldPipe[0])
	checkBrokerFD := func(writer int, content string) {
		t.Helper()
		fd, err := client.Get(name)
		if err != nil {
			t.Fatal(err)
		}
		defer unix.Close(fd)
		if _, err := unix.Write(writer, []byte(content)); err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, len(content))
		if n, err := unix.Read(fd, buf); err != nil || n != len(content) || string(buf) != content {
			t.Fatalf("broker listener content %q (%d): %v", buf, n, err)
		}
	}
	checkBrokerFD(oldPipe[1], "old")
	if err := client.Add(newPipe[0], name); err != nil {
		t.Fatalf("replacement after recovery: %v", err)
	}
	checkStored(newPipe[0])
	checkBrokerFD(newPipe[1], "new")
	if err := client.Remove(name); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		entries, err := store.entries()
		if err == nil && len(entries) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("systemd FD Store not empty after removal: %v %v", entries, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := os.WriteFile(filepath.Join(dir, "passed"), []byte("real systemd FD Store rollback and replacement passed\n"), 0600); err != nil {
		t.Fatal(err)
	}
}
