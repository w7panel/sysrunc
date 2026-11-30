package seccomp

import (
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestProcSnapshotCacheIndependentOpensAndInvalidation(t *testing.T) {
	const path = "/proc/sys/user/max_user_namespaces"
	backing, err := makeReadOnlyProcFD("sysrunc-cache-test", []byte("123\n"))
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(backing)
	var cache procSnapshotCache
	cache.put("container", path, backing)
	first, ok := cache.open("container", path)
	if !ok {
		t.Fatal("first cached open failed")
	}
	defer unix.Close(first)
	second, ok := cache.open("container", path)
	if !ok {
		t.Fatal("second cached open failed")
	}
	defer unix.Close(second)
	buf := make([]byte, 2)
	if n, err := unix.Read(first, buf); err != nil || n != 2 || string(buf) != "12" {
		t.Fatalf("first read = %q, %v", buf[:n], err)
	}
	if n, err := unix.Read(second, buf); err != nil || n != 2 || string(buf) != "12" {
		t.Fatalf("second open shared offset: %q, %v", buf[:n], err)
	}
	if _, err := unix.Write(second, []byte("4")); err == nil {
		t.Fatal("cached descriptor accepted a write")
	}
	cache.invalidate(path)
	if fd, ok := cache.open("container", path); ok {
		unix.Close(fd)
		t.Fatal("invalidated snapshot was reused")
	}
	cache.put("container", path, backing)
	cache.remove("container", true)
	if fd, ok := cache.open("container", path); ok {
		unix.Close(fd)
		t.Fatal("disabled container reused snapshot")
	}
	cache.remove("container", false)
	if cache.putIf("container", path, backing, func() bool { return false }) {
		t.Fatal("unregistered container accepted a backing file")
	}
	cache.put("container", path, backing)
	cache.containers["container"].files[path] = procSnapshotFile{
		fd:      cache.containers["container"].files[path].fd,
		created: time.Now().Add(-procSnapshotLifetime),
	}
	if fd, ok := cache.open("container", path); ok {
		unix.Close(fd)
		t.Fatal("expired snapshot was reused")
	}
	cache.remove("container", false)
}
