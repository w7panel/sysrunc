package fuse

import (
	"sync/atomic"
	"testing"

	"bazil.org/fuse"
	"github.com/w7panel/sysrunc/fs/internal/domain"
	"github.com/w7panel/sysrunc/fs/internal/sysio"
)

type changingHandlers struct {
	domain.HandlerServiceIface
	version atomic.Uint64
	lookups atomic.Int64
	handler domain.HandlerIface
}

func (h *changingHandlers) Version() uint64 { return h.version.Load() }

func (h *changingHandlers) LookupHandler(domain.IOnodeIface) (domain.HandlerIface, bool) {
	h.lookups.Add(1)
	return h.handler, h.handler != nil
}

func TestFileHandlerCacheInvalidatesOnRouteChange(t *testing.T) {
	first, second := &perfHandler{id: 1}, &perfHandler{id: 2}
	handlers := &changingHandlers{handler: first}
	handlers.version.Store(1)
	service := NewFuseServerService()
	service.hds = handlers
	service.ios = sysio.NewIOService(domain.IOOsFileService)
	file := NewFile(&domain.HandlerRequest{Name: "meminfo", Path: "/proc/meminfo"}, &fuse.Attr{}, &fuseServer{service: service})
	node := service.ios.NewIOnode(file.name, file.path, 0)
	for i := 0; i < 2; i++ {
		got, ok := file.lookupHandler(node)
		if !ok || got != first {
			t.Fatalf("first route lookup %d: got %T, ok=%v", i, got, ok)
		}
	}
	if got := handlers.lookups.Load(); got != 1 {
		t.Fatalf("initial route lookups = %d, want 1", got)
	}
	handlers.handler = second
	handlers.version.Add(1)
	got, ok := file.lookupHandler(node)
	if !ok || got != second || handlers.lookups.Load() != 2 {
		t.Fatalf("route was not refreshed: got %T, ok=%v, lookups=%d", got, ok, handlers.lookups.Load())
	}
	handlers.handler = nil
	handlers.version.Add(1)
	if _, ok := file.lookupHandler(node); ok {
		t.Fatal("removed handler was reused")
	}
}
