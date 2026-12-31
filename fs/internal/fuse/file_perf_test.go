package fuse

import (
	"context"
	"os"
	"sync"
	"testing"

	"bazil.org/fuse"
	"github.com/w7panel/sysrunc/fs/internal/domain"
	"github.com/w7panel/sysrunc/fs/internal/sysio"
)

type perfHandler struct {
	domain.HandlerIface
	id int
}

func (*perfHandler) Read(_ domain.IOnodeIface, req *domain.HandlerRequest) (int, error) {
	copy(req.Data, "test")
	return 4, nil
}

type perfHandlers struct {
	domain.HandlerServiceIface
	mu      sync.RWMutex
	handler domain.HandlerIface
}

func (h *perfHandlers) LookupHandler(node domain.IOnodeIface) (domain.HandlerIface, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.handler, node.Path() == "/proc/meminfo"
}

func (*perfHandlers) Version() uint64 { return 1 }

type perfUnversionedHandlers struct {
	domain.HandlerServiceIface
	db *perfHandlers
}

func (h *perfUnversionedHandlers) LookupHandler(node domain.IOnodeIface) (domain.HandlerIface, bool) {
	return h.db.LookupHandler(node)
}

func BenchmarkFileReadDispatch(b *testing.B) {
	db := &perfHandlers{handler: &perfHandler{}}
	for _, tc := range []struct {
		name string
		hds  domain.HandlerServiceIface
	}{{"uncached", &perfUnversionedHandlers{db: db}}, {"cached", db}} {
		b.Run(tc.name, func(b *testing.B) {
			service := NewFuseServerService()
			service.ios = sysio.NewIOService(domain.IOOsFileService)
			service.hds = tc.hds
			server := &fuseServer{service: service, container: &retryContainer{id: "benchmark"}}
			file := NewFile(&domain.HandlerRequest{Name: "meminfo", Path: "/proc/meminfo"}, &fuse.Attr{Mode: os.FileMode(0o444)}, server)
			req := &fuse.ReadRequest{Size: 4}
			resp := &fuse.ReadResponse{Data: make([]byte, 4)}
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				resp.Data = resp.Data[:4]
				if err := file.Read(context.Background(), req, resp); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
