package process

import (
	"errors"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"testing"
	"time"
)

func closeRootCache(c *usernsRootCache) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for key := range c.entries {
		c.remove(key)
	}
}
func TestRootIDsCacheMatchesMaps(t *testing.T) {
	ps := &processService{}
	t.Cleanup(func() { closeRootCache(&ps.rootIDs) })
	p := &process{pid: uint32(os.Getpid()), ps: ps}
	dir, err := os.Open("/proc/self")
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	wantUID, uidOK, err := readRootID(dir, "uid_map")
	if err != nil {
		t.Fatal(err)
	}
	wantGID, gidOK, err := readRootID(dir, "gid_map")
	if err != nil {
		t.Fatal(err)
	}
	if !uidOK || !gidOK {
		t.Skip("当前 user namespace 无 root 映射")
	}
	for i := 0; i < 3; i++ {
		uid, gid, err := p.UsernsRootUidGid()
		if err != nil || uid != wantUID || gid != wantGID {
			t.Fatalf("got %d:%d %v, want %d:%d", uid, gid, err, wantUID, wantGID)
		}
	}
	if len(ps.rootIDs.entries) != 1 {
		t.Fatalf("entries=%d", len(ps.rootIDs.entries))
	}
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			q := &process{pid: p.pid, ps: ps}
			for j := 0; j < 30; j++ {
				if _, _, err := q.UsernsRootUidGid(); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	wg.Wait()
}
func cacheTestFD(t *testing.T) *os.File {
	t.Helper()
	f, err := os.Open("/proc/self/ns/user")
	if err != nil {
		t.Fatal(err)
	}
	return f
}
func TestRootIDsCacheEvictionAndExpiry(t *testing.T) {
	c := &usernsRootCache{}
	t.Cleanup(func() { closeRootCache(c) })
	first := cacheTestFD(t)
	c.put(rootIDKey{}, first, cacheTestFD(t), 1000, 2000)
	for i := 1; i <= usernsRootCacheCapacity; i++ {
		c.put(rootIDKey{target: namespaceIdentity{ino: uint64(i)}}, cacheTestFD(t), cacheTestFD(t), uint32(i), uint32(i))
	}
	if len(c.entries) != usernsRootCacheCapacity {
		t.Fatal(len(c.entries))
	}
	if _, err := first.Stat(); err == nil {
		t.Fatal("evicted namespace FD remains open")
	}
	key := rootIDKey{target: namespaceIdentity{ino: 1}}
	e := c.entries[key]
	e.expires = time.Now().Add(-time.Second)
	if _, _, ok := c.get(key); ok {
		t.Fatal("expired hit")
	}
	if _, err := e.target.Stat(); err == nil {
		t.Fatal("expired namespace FD remains open")
	}
	if _, err := e.reader.Stat(); err == nil {
		t.Fatal("expired reader namespace FD remains open")
	}
}
func TestRootIDsCacheDuplicateClosesFDs(t *testing.T) {
	c := &usernsRootCache{}
	t.Cleanup(func() { closeRootCache(c) })
	key := rootIDKey{}
	c.put(key, cacheTestFD(t), cacheTestFD(t), 1, 2)
	target, reader := cacheTestFD(t), cacheTestFD(t)
	c.put(key, target, reader, 3, 4)
	if _, err := target.Stat(); err == nil {
		t.Fatal("duplicate FD open")
	}
	if _, err := reader.Stat(); err == nil {
		t.Fatal("duplicate FD open")
	}
	uid, gid, ok := c.get(key)
	if !ok || uid != 1 || gid != 2 {
		t.Fatalf("%d:%d %v", uid, gid, ok)
	}
}
func TestRootIDsUnavailableProcessFails(t *testing.T) {
	p := &process{pid: ^uint32(0), ps: &processService{}}
	if _, _, err := p.UsernsRootUidGid(); err == nil {
		t.Fatal("missing process returned IDs")
	}
	if len(p.ps.rootIDs.entries) != 0 {
		t.Fatal("cached failure")
	}
}
func TestProcDirectoryDoesNotFollowReplacement(t *testing.T) {
	root := t.TempDir()
	path := root + "/pid"
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+"/uid_map", []byte("0 1000 1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	dir, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if err := os.Rename(path, root+"/old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+"/uid_map", []byte("0 2000 1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	uid, ok, err := readRootID(dir, "uid_map")
	if err != nil || !ok || uid != 1000 {
		t.Fatalf("%d %v %v", uid, ok, err)
	}
	if err := os.Remove(root + "/old/uid_map"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readRootID(dir, "uid_map"); err == nil {
		t.Fatal("read replaced PID path")
	}
}
func BenchmarkUsernsRootIDs(b *testing.B) {
	ps := &processService{}
	defer closeRootCache(&ps.rootIDs)
	p := &process{pid: uint32(os.Getpid()), ps: ps}
	b.Run("cached", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if _, _, err := p.UsernsRootUidGid(); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("parseMaps", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if _, err := p.UidMap(); err != nil {
				b.Fatal(err)
			}
			if _, err := p.GidMap(); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func TestRootIDsCacheTimerReleasesIdleEntries(t *testing.T) {
	c := &usernsRootCache{}
	t.Cleanup(func() { closeRootCache(c) })
	key := rootIDKey{}
	target, reader := cacheTestFD(t), cacheTestFD(t)
	c.put(key, target, reader, 1, 2)
	c.mu.Lock()
	c.entries[key].timer.Reset(time.Millisecond)
	c.mu.Unlock()
	deadline := time.Now().Add(time.Second)
	for {
		c.mu.Lock()
		empty := len(c.entries) == 0
		c.mu.Unlock()
		if empty {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("idle entry not released by timer")
		}
		time.Sleep(time.Millisecond)
	}
	if _, err := target.Stat(); err == nil {
		t.Fatal("timer left target FD open")
	}
	if _, err := reader.Stat(); err == nil {
		t.Fatal("timer left reader FD open")
	}
}

func TestReadRootIDEmptyAndUnmapped(t *testing.T) {
	for _, data := range []string{"", "1 1000 1\n", "0 1000 0\n"} {
		path := t.TempDir()
		if err := os.WriteFile(path+"/uid_map", []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		dir, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		_, mapped, err := readRootID(dir, "uid_map")
		dir.Close()
		if err != nil || mapped {
			t.Fatalf("map %q: mapped=%v err=%v", data, mapped, err)
		}
	}
}

func TestRootIDsCacheSeparatesUserNamespaces(t *testing.T) {
	cmd := exec.Command("/bin/sleep", "30")
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:                 syscall.CLONE_NEWUSER,
		UidMappings:                []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Geteuid(), Size: 1}},
		GidMappings:                []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getegid(), Size: 1}},
		GidMappingsEnableSetgroups: false,
	}
	if err := cmd.Start(); err != nil {
		if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EINVAL) {
			t.Skipf("环境不允许创建 user namespace: %v", err)
		}
		t.Fatal(err)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	ps := &processService{}
	defer closeRootCache(&ps.rootIDs)
	p := &process{pid: uint32(os.Getpid()), ps: ps}
	if _, _, err := p.UsernsRootUidGid(); err != nil {
		t.Fatal(err)
	}
	p.pid = uint32(cmd.Process.Pid)
	uid, gid, err := p.UsernsRootUidGid()
	if err != nil || uid != uint32(os.Geteuid()) || gid != uint32(os.Getegid()) {
		t.Fatalf("%d:%d %v", uid, gid, err)
	}
	if len(ps.rootIDs.entries) != 2 {
		t.Fatalf("namespace cache entries=%d", len(ps.rootIDs.entries))
	}
}
