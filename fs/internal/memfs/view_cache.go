package memfs

import (
	"os"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"
)

// ViewCache keeps generated read-only views in sealed memfds. Keys must include
// both the resource path and the caller's view identity; the owner is a
// registration lifetime and prevents data surviving a container replacement.
type ViewCache struct {
	mu       sync.Mutex
	entries  map[string]viewEntry
	loading  map[string]chan struct{}
	epoch    uint64
	maxFiles int
	hits     atomic.Uint64
	misses   atomic.Uint64
	bypasses atomic.Uint64
}

type ViewCacheStats struct {
	Hits, Misses, Bypasses uint64
	Entries                int
}

func (c *ViewCache) Stats() ViewCacheStats {
	c.mu.Lock()
	entries := len(c.entries)
	c.mu.Unlock()
	return ViewCacheStats{Hits: c.hits.Load(), Misses: c.misses.Load(), Bypasses: c.bypasses.Load(), Entries: entries}
}

type viewEntry struct {
	fd      int
	size    int
	owner   string
	created time.Time
	ttl     time.Duration
}

const defaultViewCacheFiles = 4096

func (c *ViewCache) init() {
	if c.entries == nil {
		c.entries = make(map[string]viewEntry)
		c.loading = make(map[string]chan struct{})
		if c.maxFiles == 0 {
			c.maxFiles = defaultViewCacheFiles
		}
	}
}

func (c *ViewCache) open(key string, continuation bool, now time.Time, ttl time.Duration) (int, int, bool) {
	entry, ok := c.entries[key]
	if !ok {
		return -1, 0, false
	}
	if !continuation && now.Sub(entry.created) >= ttl {
		unix.Close(entry.fd)
		delete(c.entries, key)
		return -1, 0, false
	}
	fd, err := unix.Dup(entry.fd)
	if err != nil {
		unix.Close(entry.fd)
		delete(c.entries, key)
		return -1, 0, false
	}
	return fd, entry.size, true
}

func readView(fd, size int) ([]byte, error) {
	defer unix.Close(fd)
	data := make([]byte, size)
	for offset := 0; offset < size; {
		n, err := unix.Pread(fd, data[offset:], int64(offset))
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, os.ErrInvalid
		}
		offset += n
	}
	return data, nil
}

// Get coalesces concurrent misses. On cache capacity or memfd failure the
// generated value is still returned; caching must never break a FUSE read.
func (c *ViewCache) Get(key, owner string, closed func() bool, continuation bool, now time.Time, ttl time.Duration, render func() ([]byte, error)) ([]byte, error) {
	for {
		if closed != nil && closed() {
			return nil, os.ErrNotExist
		}
		c.mu.Lock()
		c.init()
		if fd, size, ok := c.open(key, continuation, now, ttl); ok {
			c.mu.Unlock()
			data, err := readView(fd, size)
			if err == nil {
				c.hits.Add(1)
				return data, nil
			}
			c.drop(key)
			continue
		}
		if pending := c.loading[key]; pending != nil {
			c.mu.Unlock()
			<-pending
			continue
		}
		pending := make(chan struct{})
		c.loading[key] = pending
		c.misses.Add(1)
		epoch := c.epoch
		c.mu.Unlock()

		data, err := render()
		if closed != nil && closed() {
			err = os.ErrNotExist
		}
		fd := -1
		if err == nil {
			fd, _ = NewReadOnly("sysrunc-view", data, 0444)
		}
		c.mu.Lock()
		ownerValid := closed == nil || !closed()
		cacheValid := c.epoch == epoch
		valid := err == nil && ownerValid && cacheValid
		if len(c.entries) >= c.maxFiles {
			for staleKey, entry := range c.entries {
				if now.Sub(entry.created) >= entry.ttl {
					unix.Close(entry.fd)
					delete(c.entries, staleKey)
				}
			}
		}
		if valid && fd >= 0 && len(c.entries) < c.maxFiles {
			c.entries[key] = viewEntry{fd: fd, size: len(data), owner: owner, created: now, ttl: ttl}
			fd = -1
		} else if valid {
			c.bypasses.Add(1)
		}
		delete(c.loading, key)
		close(pending)
		c.mu.Unlock()
		if fd >= 0 {
			unix.Close(fd)
		}
		if err != nil {
			return nil, err
		}
		if !ownerValid {
			return nil, os.ErrNotExist
		}
		if !cacheValid {
			continue
		}
		return data, nil
	}
}

func (c *ViewCache) drop(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if entry, ok := c.entries[key]; ok {
		unix.Close(entry.fd)
		delete(c.entries, key)
		c.epoch++
	}
}

// Release invalidates completed and in-flight snapshots for one lifetime.
func (c *ViewCache) Release(owner string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.init()
	c.epoch++
	for key, entry := range c.entries {
		if entry.owner == owner {
			unix.Close(entry.fd)
			delete(c.entries, key)
		}
	}
}

// Invalidate removes a generated path after a write or view change.
func (c *ViewCache) Invalidate(path string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.init()
	c.epoch++
	for key, entry := range c.entries {
		if len(key) > len(path) && key[:len(path)] == path && key[len(path)] == 0 {
			unix.Close(entry.fd)
			delete(c.entries, key)
		}
	}
}
