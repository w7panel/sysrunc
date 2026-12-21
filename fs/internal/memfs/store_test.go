package memfs

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestStoreLifecycleAndIndependentOpens(t *testing.T) {
	const path = "/proc/sys/user/max_user_namespaces"
	backing, err := unix.MemfdCreate("memfs-test", unix.MFD_CLOEXEC)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(backing)
	if _, err := unix.Write(backing, []byte("123\n")); err != nil {
		t.Fatal(err)
	}
	var store Store
	if store.Put("container", path, backing, 0, nil) {
		t.Fatal("unregistered container accepted an FD")
	}
	store.Register("container")
	if !store.Put("container", path, backing, 0, nil) {
		t.Fatal("registered container rejected an FD")
	}
	first, ok := store.Open("container", path)
	if !ok {
		t.Fatal("first open failed")
	}
	defer unix.Close(first)
	second, ok := store.Open("container", path)
	if !ok {
		t.Fatal("second open failed")
	}
	defer unix.Close(second)
	for _, fd := range []int{first, second} {
		buf := make([]byte, 2)
		if n, err := unix.Read(fd, buf); err != nil || n != 2 || string(buf) != "12" {
			t.Fatalf("independent read = %q, %v", buf[:n], err)
		}
		if _, err := unix.Write(fd, []byte("4")); err == nil {
			t.Fatal("opened FD accepted a write")
		}
	}
	store.Invalidate(path)
	if fd, ok := store.Open("container", path); ok {
		unix.Close(fd)
		t.Fatal("invalidated file remained openable")
	}
	if !store.Put("container", path, backing, 0, nil) {
		t.Fatal("invalidation disabled container")
	}
	store.Remove("container", true)
	if store.Put("container", path, backing, 0, nil) {
		t.Fatal("disabled container accepted an FD")
	}
	store.Register("container")
	if store.Put("container", path, backing, 0, func() bool { return false }) {
		t.Fatal("invalid producer accepted an FD")
	}
	if !store.Put("container", path, backing, time.Nanosecond, nil) {
		t.Fatal("expiring file rejected")
	}
	if fd, ok := store.Open("container", path); ok {
		unix.Close(fd)
		t.Fatal("expired file remained openable")
	}
	store.Remove("container", false)
}

func TestOpenOrCreateCoalescesMisses(t *testing.T) {
	var store Store
	store.Register("container")
	defer store.Remove("container", false)
	var creations atomic.Int32
	start := make(chan struct{})
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			fd, ok := store.OpenOrCreate("container", "/proc/sys/test", time.Minute, func() (int, error) {
				creations.Add(1)
				return unix.MemfdCreate("memfs-concurrent", unix.MFD_CLOEXEC)
			}, nil)
			if !ok {
				t.Error("open or create failed")
				return
			}
			unix.Close(fd)
		}()
	}
	close(start)
	wg.Wait()
	if got := creations.Load(); got != 1 {
		t.Fatalf("created %d backing FDs, want one", got)
	}
}

func TestOpenOrCreateDiscardsInvalidatedCreation(t *testing.T) {
	var store Store
	store.Register("container")
	defer store.Remove("container", false)
	started := make(chan struct{})
	release := make(chan struct{})
	result := make(chan bool, 1)
	go func() {
		fd, ok := store.OpenOrCreate("container", "/proc/sys/test", time.Minute, func() (int, error) {
			close(started)
			<-release
			return unix.MemfdCreate("memfs-stale", unix.MFD_CLOEXEC)
		}, nil)
		if ok {
			unix.Close(fd)
		}
		result <- ok
	}()
	<-started
	store.Invalidate("/proc/sys/test")
	close(release)
	if <-result {
		t.Fatal("stored a snapshot created before invalidation")
	}
}
