package seccomp

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/w7panel/sysrunc/fs/internal/domain"
	"github.com/w7panel/sysrunc/fs/internal/handler/implementations"
	"golang.org/x/sys/unix"
)

// Small syscall results stay in memory; unlike a FUSE file, sysinfo has no file
// descriptor to hand to a reader. The TTL comes from the shared view policy.
const sysinfoSnapshotCapacity = 4096

var errSysinfoViewChanged = errors.New("sysinfo resource identity changed during collection")

type sysinfoMemoryKey struct {
	containerID string
	// Container implementations are pointers. Holding the registration itself
	// prevents reuse of its address from making an old snapshot valid again.
	registration domain.ContainerIface
	cgroup       string
	cgroupDev    uint64
	cgroupIno    uint64
	pidnsDev     uint64
	pidnsIno     uint64
}

func sysinfoViewKey(cntr domain.ContainerIface, pid uint32) (sysinfoMemoryKey, error) {
	cgroup, err := unifiedCgroupPath(pid)
	if err != nil {
		return sysinfoMemoryKey{}, err
	}
	var cg, ns unix.Stat_t
	if err := unix.Stat(filepath.Join("/sys/fs/cgroup", cgroup), &cg); err != nil {
		return sysinfoMemoryKey{}, err
	}
	if err := unix.Stat(fmt.Sprintf("/proc/%d/ns/pid", pid), &ns); err != nil {
		return sysinfoMemoryKey{}, err
	}
	return sysinfoMemoryKey{
		containerID: cntr.ID(), registration: cntr, cgroup: cgroup,
		cgroupDev: uint64(cg.Dev), cgroupIno: cg.Ino,
		pidnsDev: uint64(ns.Dev), pidnsIno: ns.Ino,
	}, nil
}

type sysinfoSnapshot struct {
	memory    implementations.SysinfoMemory
	expiresAt time.Time
}

// A pending read shares failures with its current waiters without retaining
// them in the cache. Retrying each waiter serially would multiply RPC timeouts.
type sysinfoPending struct {
	done   chan struct{}
	memory implementations.SysinfoMemory
	ok     bool
	err    error
}

type sysinfoMemoryCache struct {
	mu        sync.Mutex
	entries   map[sysinfoMemoryKey]sysinfoSnapshot
	loading   map[sysinfoMemoryKey]*sysinfoPending
	epoch     uint64
	nextPrune time.Time
	hits      atomic.Uint64
	misses    atomic.Uint64
	bypasses  atomic.Uint64
}

type SysinfoCacheMetrics struct {
	Hits, Misses, Bypasses uint64
	Entries                int
}

func (c *sysinfoMemoryCache) metrics() SysinfoCacheMetrics {
	c.mu.Lock()
	entries := len(c.entries)
	c.mu.Unlock()
	return SysinfoCacheMetrics{c.hits.Load(), c.misses.Load(), c.bypasses.Load(), entries}
}

func (c *sysinfoMemoryCache) get(key sysinfoMemoryKey, load func() (implementations.SysinfoMemory, bool, error)) (implementations.SysinfoMemory, bool, error) {
	ttl := implementations.ResourceSnapshotTTL()
	c.mu.Lock()
	if c.entries == nil {
		c.entries = make(map[sysinfoMemoryKey]sysinfoSnapshot)
		c.loading = make(map[sysinfoMemoryKey]*sysinfoPending)
	}
	epoch := c.epoch
	now := time.Now()
	if entry, exists := c.entries[key]; exists && now.Before(entry.expiresAt) {
		c.mu.Unlock()
		c.hits.Add(1)
		return entry.memory, true, nil
	}
	delete(c.entries, key)
	if pending := c.loading[key]; pending != nil {
		c.mu.Unlock()
		<-pending.done
		c.mu.Lock()
		valid := epoch == c.epoch
		c.mu.Unlock()
		if !valid {
			c.bypasses.Add(1)
			return implementations.SysinfoMemory{}, false, errSysinfoViewChanged
		}
		if pending.err == nil && pending.ok {
			c.hits.Add(1)
		} else {
			c.bypasses.Add(1)
		}
		return pending.memory, pending.ok, pending.err
	}
	if !now.Before(c.nextPrune) {
		for k, entry := range c.entries {
			if !now.Before(entry.expiresAt) {
				delete(c.entries, k)
			}
		}
		c.nextPrune = now.Add(time.Second)
	}
	pending := &sysinfoPending{done: make(chan struct{})}
	c.loading[key] = pending
	c.mu.Unlock()
	c.misses.Add(1)
	memory, ok, err := load()
	c.mu.Lock()
	// Never retain errors or a CONTINUE decision. Time spent in a slow
	// worker consumes the TTL, so an old collection is not made fresh.
	if err == nil && ok && epoch == c.epoch && time.Since(now) < ttl && len(c.entries) < sysinfoSnapshotCapacity {
		c.entries[key] = sysinfoSnapshot{memory: memory, expiresAt: now.Add(ttl)}
	} else {
		c.bypasses.Add(1)
	}
	pending.memory, pending.ok, pending.err = memory, ok, err
	delete(c.loading, key)
	close(pending.done)
	c.mu.Unlock()
	return memory, ok, err
}

func (c *sysinfoMemoryCache) release(containerID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.epoch++ // A pending read cannot repopulate a released registration.
	for key := range c.entries {
		if key.containerID == containerID {
			delete(c.entries, key)
		}
	}
}

func unifiedCgroupPath(pid uint32) (string, error) {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", pid))
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "0::/") {
			return strings.TrimPrefix(line, "0::"), nil
		}
	}
	return "", fmt.Errorf("process %d has no unified cgroup", pid)
}
