package memfs

import (
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestViewCacheTTLContinuationAndIsolation(t *testing.T) {
	var cache ViewCache
	now := time.Now()
	var renders int
	get := func(key, owner string, continuation bool, at time.Time) string {
		data, err := cache.Get(key, owner, nil, continuation, at, time.Second, func() ([]byte, error) {
			renders++
			return []byte(key + "-" + string(rune('0'+renders))), nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	if a := get("/proc/meminfo\x00owner-a\x00cg-a", "owner-a", false, now); a != get("/proc/meminfo\x00owner-a\x00cg-a", "owner-a", false, now.Add(time.Second/2)) {
		t.Fatal("fresh view was not reused")
	}
	if renders != 1 {
		t.Fatal("cache hit rendered again")
	}
	get("/proc/meminfo\x00owner-a\x00cg-b", "owner-a", false, now)
	get("/proc/meminfo\x00owner-b\x00cg-a", "owner-b", false, now)
	if renders != 3 {
		t.Fatal("different owners or cgroups shared data")
	}
	get("/proc/meminfo\x00owner-a\x00cg-a", "owner-a", true, now.Add(2*time.Second))
	if renders != 3 {
		t.Fatal("continuation refreshed an expired snapshot")
	}
	get("/proc/meminfo\x00owner-a\x00cg-a", "owner-a", false, now.Add(2*time.Second))
	if renders != 4 {
		t.Fatal("expired snapshot was not refreshed")
	}
	cache.Release("owner-a")
	get("/proc/meminfo\x00owner-a\x00cg-a", "owner-a", false, now.Add(2*time.Second))
	if renders != 5 {
		t.Fatal("released owner retained a snapshot")
	}
	get("/proc/meminfo\x00owner-b\x00cg-a", "owner-b", false, now.Add(time.Second/2))
	if renders != 5 {
		t.Fatal("release evicted another owner")
	}
}

func TestViewCacheConcurrentMissAndInvalidation(t *testing.T) {
	var cache ViewCache
	entered, resume := make(chan struct{}), make(chan struct{})
	var renders atomic.Int32
	read := func() ([]byte, error) {
		if renders.Add(1) == 1 {
			close(entered)
			<-resume
		}
		return []byte("fresh"), nil
	}
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			data, err := cache.Get("/proc/stat\x00owner\x00cg", "owner", nil, false, time.Now(), time.Second, read)
			if err != nil || string(data) != "fresh" {
				t.Errorf("get = %q, %v", data, err)
			}
		}()
	}
	<-entered
	cache.Invalidate("/proc/stat")
	close(resume)
	wg.Wait()
	if renders.Load() != 2 {
		t.Fatalf("invalidated miss rendered %d times, want two", renders.Load())
	}
}

func TestViewCacheClosedOwnerAndRenderFailure(t *testing.T) {
	var cache ViewCache
	closed := false
	failed := errors.New("render failed")
	if _, err := cache.Get("/proc/uptime\x00owner", "owner", func() bool { return closed }, false, time.Now(), time.Second, func() ([]byte, error) { return nil, failed }); !errors.Is(err, failed) {
		t.Fatalf("render error = %v", err)
	}
	closed = true
	if _, err := cache.Get("/proc/uptime\x00owner", "owner", func() bool { return closed }, false, time.Now(), time.Second, func() ([]byte, error) { t.Fatal("closed owner rendered"); return nil, nil }); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("closed owner = %v", err)
	}
}

func TestViewCacheCapacityFallsBack(t *testing.T) {
	cache := ViewCache{maxFiles: 1}
	now := time.Now()
	for _, key := range []string{"/proc/a\x00owner", "/proc/b\x00owner"} {
		data, err := cache.Get(key, "owner", nil, false, now, time.Second, func() ([]byte, error) { return []byte(key), nil })
		if err != nil || string(data) != key {
			t.Fatalf("capacity fallback = %q, %v", data, err)
		}
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if len(cache.entries) != 1 {
		t.Fatalf("cache entries = %d, want bounded", len(cache.entries))
	}
}
