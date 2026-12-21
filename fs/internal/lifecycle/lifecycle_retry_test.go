package ipc

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/w7panel/sysrunc/fs/internal/domain"
	"github.com/w7panel/sysrunc/fs/internal/mocks"
	"github.com/w7panel/sysrunc/fs/internal/state"
	grpc "github.com/w7panel/sysrunc/ipc/sysruncFsGrpc"
	"golang.org/x/sys/unix"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestLifecycleWaitHonorsCancellation(t *testing.T) {
	ips := &ipcService{}
	release, err := ips.lockContainerContext(context.Background(), "busy")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() {
		unlock, err := ips.lockContainerContext(ctx, "busy")
		if unlock != nil {
			unlock()
		}
		result <- err
	}()
	deadline := time.After(time.Second)
	for {
		ips.operationsMu.Lock()
		users := ips.operations["busy"].users
		ips.operationsMu.Unlock()
		if users == 2 {
			break
		}
		select {
		case <-deadline:
			t.Fatal("waiter did not reach lifecycle lock")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled waiter returned %v", err)
	}
	release()
	if len(ips.operations) != 0 {
		t.Fatalf("canceled waiter left operation state: %d", len(ips.operations))
	}
	retry, err := ips.lockContainerContext(context.Background(), "busy")
	if err != nil {
		t.Fatal(err)
	}
	retry()
}

type retryState struct {
	*mocks.ContainerStateServiceIface
	container domain.ContainerIface
}

func TestUnregisterRetryRequiresMatchingTombstone(t *testing.T) {
	base := state.NewContainerStateService()
	cntr := base.ContainerCreate("removed", 123, time.Now(), 0, 0, 0, 0, nil, nil, base)
	cntr.(domain.ResourceIdentityContainer).SetResourceIdentity(domain.ResourceIdentity{InitStartTime: 456})
	css := &mocks.ContainerStateServiceIface{}
	css.On("ContainerLookupById", "removed").Return(nil).Twice()
	ips := &ipcService{css: css}
	ips.rememberUnregister(cntr)
	if err := ContainerUnregister(ips, &grpc.ContainerData{Id: "removed", InitPid: 123, InitStartTime: 456}); err != nil {
		t.Fatalf("matching retry: %v", err)
	}
	if code := status.Code(ContainerUnregister(ips, &grpc.ContainerData{Id: "removed", InitPid: 123, InitStartTime: 457})); code != codes.NotFound {
		t.Fatalf("wrong process identity returned %v", code)
	}
	css.AssertExpectations(t)
}

func TestUnregisterCannotRemoveNewPreRegistration(t *testing.T) {
	base := state.NewContainerStateService()
	pending := base.ContainerCreate("reused", 0, time.Time{}, 0, 0, 0, 0, nil, nil, base)
	css := &mocks.ContainerStateServiceIface{}
	css.On("ContainerLookupById", "reused").Return(pending)
	ips := &ipcService{css: css}
	if code := status.Code(ContainerUnregister(ips, &grpc.ContainerData{Id: "reused", InitPid: 123, InitStartTime: 456})); code != codes.FailedPrecondition {
		t.Fatalf("unregister before process registration returned %v", code)
	}
	css.AssertExpectations(t)
}

func (s *retryState) DuplicateInitPidFd(string) (domain.ContainerIface, int, error) {
	fd, err := unix.PidfdOpen(os.Getpid(), 0)
	return s.container, fd, err
}

func TestRegisterRetryAfterCheckpointFailureDoesNotRecreateFuse(t *testing.T) {
	base := state.NewContainerStateService()
	cntr := base.ContainerCreate("retry", uint32(os.Getpid()), time.Now(), 0, 0, 0, 0, nil, nil, base)
	cntr.(domain.ResourceIdentityContainer).SetResourceIdentity(domain.ResourceIdentity{InitStartTime: 123})
	cntr.SetRegistrationCompleted()
	mock := &mocks.ContainerStateServiceIface{}
	css := &retryState{ContainerStateServiceIface: mock, container: cntr}
	mock.On("ContainerLookupById", "retry").Return(cntr).Twice()
	mock.On("ContainerCreate", "retry", uint32(os.Getpid()), cntr.Ctime(), uint32(0), uint32(0), uint32(0), uint32(0), []string(nil), []string(nil), css).Return(cntr).Twice()
	ips := &ipcService{css: css}
	checkpoints := 0
	ips.SetCheckpoint(func() error {
		checkpoints++
		if checkpoints == 1 {
			return errors.New("injected checkpoint failure")
		}
		return nil
	})
	data := &grpc.ContainerData{Id: "retry", InitPid: int32(os.Getpid()), InitStartTime: 123, Ctime: cntr.Ctime()}
	if err := ContainerRegister(ips, data); err == nil {
		t.Fatal("first registration should report checkpoint failure")
	}
	if err := ContainerRegister(ips, data); err != nil {
		t.Fatalf("registration retry: %v", err)
	}
	ips.stopWatching(cntr)
	if checkpoints != 2 {
		t.Fatalf("checkpoint calls = %d, want 2", checkpoints)
	}
	mock.AssertExpectations(t)
}
