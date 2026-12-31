package state

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/w7panel/sysrunc/fs/internal/domain"
	"github.com/w7panel/sysrunc/fs/internal/mocks"
)

func TestPreRegisterDefersFuseMountUntilRegistration(t *testing.T) {
	servers := &mocks.FuseServerServiceIface{}
	css := &containerStateService{
		idTable: make(map[string]*container), netnsTable: make(map[domain.Inode][]*container),
		fss: servers,
	}
	if err := css.ContainerPreRegister("one", ""); err != nil {
		t.Fatal(err)
	}
	if css.idTable["one"] == nil {
		t.Fatal("pre-registration did not retain container state")
	}
	servers.AssertNotCalled(t, "CreateFuseServer", mock.Anything, mock.Anything)
}

func TestRegisterReportsFuseMountFailure(t *testing.T) {
	servers := &mocks.FuseServerServiceIface{}
	servers.On("CreateFuseServer", mock.Anything, mock.Anything).Return(errors.New("worker unavailable")).Once()
	css := &containerStateService{
		idTable: make(map[string]*container), netnsTable: make(map[domain.Inode][]*container),
		fss: servers,
	}
	if err := css.ContainerPreRegister("one", ""); err != nil {
		t.Fatal(err)
	}
	curr := css.idTable["one"]
	// Keep the same PID to exercise registration without opening a real pidfd.
	curr.initPid = 1001
	curr.netnsInode = 123
	css.netnsTable[123] = []*container{curr}
	incoming := &container{id: "one", initPid: 1001, service: css}
	if err := css.ContainerRegister(incoming); err == nil {
		t.Fatal("registration succeeded without a FUSE mount")
	}
	if curr.IsRegistrationCompleted() {
		t.Fatal("failed mount marked registration complete")
	}
	servers.AssertNotCalled(t, "FuseServerCntrRegComplete", mock.Anything)
	servers.AssertExpectations(t)
}
