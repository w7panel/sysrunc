package lifecycle

import (
	"errors"
	"os/exec"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/w7panel/sysrunc/fs/internal/domain"
	libpidfd "github.com/w7panel/sysrunc/pkg/pidfd"
	"golang.org/x/sys/unix"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type exitTestContainer struct {
	domain.ContainerIface
	pidfd    libpidfd.PidFd
	pid      int32
	identity domain.ResourceIdentity
}

func (c *exitTestContainer) ID() string                                { return "exit-test" }
func (c *exitTestContainer) InitPidFd() libpidfd.PidFd                 { return c.pidfd }
func (c *exitTestContainer) InitPid() uint32                           { return uint32(c.pid) }
func (c *exitTestContainer) ResourceIdentity() domain.ResourceIdentity { return c.identity }
func (c *exitTestContainer) SetResourceIdentity(identity domain.ResourceIdentity) {
	c.identity = identity
}

func TestUnregisterRejectsReusedProcessIdentity(t *testing.T) {
	container := &exitTestContainer{pid: 123, identity: domain.ResourceIdentity{InitStartTime: 456}}
	state := &exitTestState{container: container, unregistered: make(chan struct{}, 1)}
	service := &ipcService{css: state}
	if err := ContainerUnregister(service, &ContainerData{Id: container.ID(), InitPid: 123, InitStartTime: 457}); status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("stale unregister error = %v", err)
	}
	if state.ContainerLookupById(container.ID()) != container {
		t.Fatal("stale unregister removed the current container")
	}
}

type exitTestState struct {
	domain.ContainerStateServiceIface
	mu           sync.Mutex
	container    domain.ContainerIface
	unregistered chan struct{}
	failOnce     bool
	rejectLive   bool
}

func (s *exitTestState) ContainerLookupById(string) domain.ContainerIface {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.container
}

func (s *exitTestState) DuplicateInitPidFd(string) (domain.ContainerIface, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.container == nil {
		return nil, -1, status.Error(codes.NotFound, "container missing")
	}
	fd, err := unix.Dup(int(s.container.InitPidFd()))
	return s.container, fd, err
}

func (s *exitTestState) ContainerCreate(_ string, _ uint32, _ time.Time, _, _, _, _ uint32, _, _ []string, _ domain.ContainerStateServiceIface) domain.ContainerIface {
	return s.ContainerLookupById("exit-test")
}

func (s *exitTestState) ContainerRegister(domain.ContainerIface) error { return nil }

func (s *exitTestState) ContainerUnregister(c domain.ContainerIface) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.container != c {
		return status.Error(codes.NotFound, "stale container")
	}
	if s.failOnce {
		s.failOnce = false
		return status.Error(codes.Internal, "temporary teardown failure")
	}
	if s.rejectLive {
		fds := []unix.PollFd{{Fd: int32(c.InitPidFd()), Events: unix.POLLIN}}
		if _, err := unix.Poll(fds, 0); err != nil {
			return err
		}
		if fds[0].Revents == 0 {
			return status.Error(codes.FailedPrecondition, "init is alive")
		}
	}
	s.container = nil
	s.unregistered <- struct{}{}
	return nil
}

func exitTestProcess(t *testing.T) *exitTestContainer {
	t.Helper()
	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	fd, err := unix.PidfdOpen(cmd.Process.Pid, 0)
	if err != nil {
		cmd.Process.Kill()
		cmd.Wait()
		t.Skipf("pidfd unavailable: %v", err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
		unix.Close(fd)
	})
	return &exitTestContainer{pidfd: libpidfd.PidFd(fd), pid: int32(cmd.Process.Pid)}
}

func waitExitCleanup(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("FS did not unregister exited container")
	}
}

func TestContainerExitWatcherCleansUpAfterInitExit(t *testing.T) {
	container := exitTestProcess(t)
	state := &exitTestState{container: container, unregistered: make(chan struct{}, 1), failOnce: true}
	service := &ipcService{css: state}
	if err := service.WatchContainerExit(container.ID()); err != nil {
		t.Fatal(err)
	}
	// The first teardown fails; the watcher must retry without losing the pidfd.
	pidfd := int(container.pidfd)
	if err := unix.PidfdSendSignal(pidfd, unix.SIGKILL, nil, 0); err != nil {
		t.Fatal(err)
	}
	waitExitCleanup(t, state.unregistered)
	if got := state.ContainerLookupById(container.ID()); got != nil {
		t.Fatal("exited container remains registered")
	}
}

func TestRejectedLiveUnregisterStartsExitWatcher(t *testing.T) {
	container := exitTestProcess(t)
	state := &exitTestState{container: container, unregistered: make(chan struct{}, 1), rejectLive: true}
	var checkpoints atomic.Int32
	service := &ipcService{css: state, checkpoint: func() error { checkpoints.Add(1); return nil }}
	if code := status.Code(ContainerUnregister(service, &ContainerData{Id: container.ID()})); code != codes.FailedPrecondition {
		t.Fatalf("live unregister returned %v", code)
	}
	if state.ContainerLookupById(container.ID()) != container || checkpoints.Load() != 0 {
		t.Fatal("live unregister changed state or checkpoint")
	}
	if err := unix.PidfdSendSignal(int(container.pidfd), unix.SIGKILL, nil, 0); err != nil {
		t.Fatal(err)
	}
	waitExitCleanup(t, state.unregistered)
	deadline := time.Now().Add(time.Second)
	for checkpoints.Load() != 1 {
		if time.Now().After(deadline) {
			t.Fatal("exit cleanup did not checkpoint")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestContainerRegistrationStartsExitWatcher(t *testing.T) {
	container := exitTestProcess(t)
	state := &exitTestState{container: container, unregistered: make(chan struct{}, 1)}
	service := &ipcService{css: state}
	if err := ContainerRegister(service, &ContainerData{Id: container.ID(), InitPid: container.pid}); err != nil {
		t.Fatal(err)
	}
	if err := unix.PidfdSendSignal(int(container.pidfd), unix.SIGKILL, nil, 0); err != nil {
		t.Fatal(err)
	}
	waitExitCleanup(t, state.unregistered)
}

func TestContainerExitWatcherRetriesCheckpointAfterCleanup(t *testing.T) {
	container := exitTestProcess(t)
	state := &exitTestState{container: container, unregistered: make(chan struct{}, 1)}
	var checkpoints atomic.Int32
	service := &ipcService{css: state, checkpoint: func() error {
		if checkpoints.Add(1) == 1 {
			return errors.New("temporary checkpoint failure")
		}
		return nil
	}}
	if err := service.WatchContainerExit(container.ID()); err != nil {
		t.Fatal(err)
	}
	if err := unix.PidfdSendSignal(int(container.pidfd), unix.SIGKILL, nil, 0); err != nil {
		t.Fatal(err)
	}
	waitExitCleanup(t, state.unregistered)
	deadline := time.Now().Add(2 * time.Second)
	for checkpoints.Load() < 2 {
		if time.Now().After(deadline) {
			t.Fatal("FS did not retry failed cleanup checkpoint")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestContainerExitWatcherStopsAfterExplicitUnregister(t *testing.T) {
	container := exitTestProcess(t)
	state := &exitTestState{container: container, unregistered: make(chan struct{}, 2)}
	service := &ipcService{css: state}
	if err := service.WatchContainerExit(container.ID()); err != nil {
		t.Fatal(err)
	}
	if err := ContainerUnregister(service, &ContainerData{Id: container.ID()}); err != nil {
		t.Fatal(err)
	}
	waitExitCleanup(t, state.unregistered)
	if err := unix.PidfdSendSignal(int(container.pidfd), unix.SIGKILL, nil, 0); err != nil {
		t.Fatal(err)
	}
	select {
	case <-state.unregistered:
		t.Fatal("container unregistered twice")
	case <-time.After(50 * time.Millisecond):
	}
}

func TestStaleExitWatcherCannotUnregisterReusedID(t *testing.T) {
	old := exitTestProcess(t)
	state := &exitTestState{container: old, unregistered: make(chan struct{}, 1)}
	service := &ipcService{css: state}
	if err := service.WatchContainerExit(old.ID()); err != nil {
		t.Fatal(err)
	}
	newContainer := exitTestProcess(t)
	state.mu.Lock()
	state.container = newContainer
	state.mu.Unlock()
	if err := unix.PidfdSendSignal(int(old.pidfd), unix.SIGKILL, nil, 0); err != nil {
		t.Fatal(err)
	}
	select {
	case <-state.unregistered:
		t.Fatal("stale watcher unregistered the new container")
	case <-time.After(100 * time.Millisecond):
	}
	if got := state.ContainerLookupById(old.ID()); got != newContainer {
		t.Fatal("new container identity was lost")
	}
}
