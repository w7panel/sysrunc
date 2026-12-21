package fuse

import (
	"testing"

	"github.com/w7panel/sysrunc/fs/internal/domain"
)

type retryContainer struct {
	domain.ContainerIface
	id string
}

func (c *retryContainer) ID() string { return c.id }

func TestCreateFuseServerReusesRegisteredMountOnRetry(t *testing.T) {
	container := &retryContainer{id: "c1"}
	other := &retryContainer{id: "c1"}
	service := NewFuseServerService()
	service.serversMap["c1"] = &fuseServer{container: container}
	if err := service.CreateFuseServer(container, container); err != nil {
		t.Fatalf("registration retry failed: %v", err)
	}
	if err := service.CreateFuseServer(container, other); err == nil {
		t.Fatal("reused FUSE server with different shared state")
	}
}
