package fuse

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"bazil.org/fuse"
	"bazil.org/fuse/fs"
	"github.com/w7panel/sysrunc/fs/internal/domain"
	"github.com/w7panel/sysrunc/fs/internal/sysio"
)

func cacheTestFile(server *fuseServer, path string) *File {
	return NewFile(&domain.HandlerRequest{Name: path, Path: path, SkipIdRemap: true}, &fuse.Attr{}, server)
}

func TestNodeCacheBoundAndLRU(t *testing.T) {
	server := &fuseServer{}
	server.nodeDB.limit = 2
	a, b, c := cacheTestFile(server, "/a"), cacheTestFile(server, "/b"), cacheTestFile(server, "/c")
	server.nodeDB.insert(a.path, a, false)
	server.nodeDB.insert(b.path, b, false)
	server.nodeDB.get(a.path)
	server.nodeDB.insert(c.path, c, false)
	if _, ok := server.nodeDB.get(b.path); ok {
		t.Fatal("least recently used node retained")
	}
	if got, ok := server.nodeDB.get(a.path); !ok || got != a {
		t.Fatal("recently used node evicted")
	}
	for i := 0; i < 10000; i++ {
		path := fmt.Sprintf("/node/%d", i)
		server.nodeDB.insert(path, cacheTestFile(server, path), false)
	}
	if len(server.nodeDB.entries) != 2 || server.nodeDB.lru.Len() != 2 {
		t.Fatal("cache exceeded configured bound")
	}
}

func TestNodeCacheOldForgetKeepsReplacement(t *testing.T) {
	for _, directory := range []bool{false, true} {
		for _, evict := range []bool{false, true} {
			t.Run(fmt.Sprintf("directory=%v/evict=%v", directory, evict), func(t *testing.T) {
				server := &fuseServer{}
				server.nodeDB.limit = 1
				old := cacheTestFile(server, "/same")
				var oldNode fs.Node = old
				if directory {
					dir := NewDir(&domain.HandlerRequest{Path: "/same"}, &fuse.Attr{}, server)
					oldNode, old = dir, &dir.File
				}
				server.nodeDB.insert("/same", oldNode, false)
				if evict {
					server.nodeDB.insert("/other", cacheTestFile(server, "/other"), false)
				}
				replacement := cacheTestFile(server, "/same")
				server.nodeDB.insert("/same", replacement, true)
				old.Forget()
				if got, ok := server.nodeDB.get("/same"); !ok || got != replacement {
					t.Fatal("old Forget removed replacement")
				}
				replacement.Forget()
				if len(server.nodeDB.entries) != 0 || server.nodeDB.lru.Len() != 0 {
					t.Fatal("current Forget did not remove cache entry")
				}
			})
		}
	}
}

func TestNodeCacheConcurrentLookupAndForget(t *testing.T) {
	server := &fuseServer{}
	server.nodeDB.limit = 8
	first := cacheTestFile(server, "/shared")
	server.nodeDB.insert(first.path, first, false)
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 1000; j++ {
				candidate := cacheTestFile(server, "/shared")
				if got := server.nodeDB.insert(candidate.path, candidate, false); got != first {
					t.Error("concurrent lookup replaced shared node")
					return
				}
				candidate.Forget()
				server.nodeDB.get(first.path)
			}
		}()
	}
	wg.Wait()
}

func TestEvictedNodeReadAndQuiesce(t *testing.T) {
	service := NewFuseServerService()
	service.ios = sysio.NewIOService(domain.IOOsFileService)
	service.hds = &perfHandlers{handler: &perfHandler{}}
	server := &fuseServer{service: service, container: &retryContainer{id: "cache"}}
	server.nodeDB.limit = 1
	file := cacheTestFile(server, "/proc/meminfo")
	server.nodeDB.insert(file.path, file, false)
	server.nodeDB.insert("/other", cacheTestFile(server, "/other"), false)
	resp := &fuse.ReadResponse{Data: make([]byte, 4)}
	if err := file.Read(context.Background(), &fuse.ReadRequest{Size: 4}, resp); err != nil || string(resp.Data) != "test" {
		t.Fatalf("evicted node read: %q, %v", resp.Data, err)
	}
	service.Quiesce()
	if err := file.Read(context.Background(), &fuse.ReadRequest{Size: 4}, resp); err == nil {
		t.Fatal("evicted node bypassed Quiesce")
	}
	// Quiesce 后路径索引及属性仍可用于重启检查点。
	server.nodeDB.insert(file.path, file, false)
	dir := NewDir(&domain.HandlerRequest{Path: "/proc"}, &fuse.Attr{}, server)
	lookup := &fuse.LookupResponse{}
	if node, err := dir.Lookup(context.Background(), &fuse.LookupRequest{Name: "meminfo"}, lookup); err != nil || node != file {
		t.Fatalf("cached Lookup after Quiesce: %v, %v", node, err)
	}
	if lookup.EntryValid != time.Second {
		t.Fatalf("cached Lookup TTL = %v", lookup.EntryValid)
	}
	var attr fuse.Attr
	if err := file.Attr(context.Background(), &attr); err != nil || attr.Valid != 0 {
		t.Fatalf("pre-registration attr TTL = %v, err=%v", attr.Valid, err)
	}
	server.SetCntrRegComplete()
	if err := file.Attr(context.Background(), &attr); err != nil || attr.Valid != time.Second {
		t.Fatalf("registered attr TTL = %v, err=%v", attr.Valid, err)
	}
}

func TestNodeCacheConcurrentChurnBound(t *testing.T) {
	server := &fuseServer{}
	var wg sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < 2000; i++ {
				path := fmt.Sprintf("/%d/%d", worker, i)
				file := cacheTestFile(server, path)
				server.nodeDB.insert(path, file, true)
				server.nodeDB.get(path)
				if i%2 == 0 {
					file.Forget()
				}
			}
		}(worker)
	}
	wg.Wait()
	if len(server.nodeDB.entries) > defaultNodeCacheLimit || server.nodeDB.lru.Len() != len(server.nodeDB.entries) {
		t.Fatalf("cache invariant failed: entries=%d, lru=%d", len(server.nodeDB.entries), server.nodeDB.lru.Len())
	}
}
