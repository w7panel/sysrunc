package memfs

import (
	"fmt"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// Store owns read-only, sealed backing files for a registered container.
// Paths map to persistent backing descriptors; each tracee open gets a new
// file description so reads in different processes have independent offsets.
type Store struct {
	mu         sync.Mutex
	containers map[string]*container
}

type container struct {
	disabled bool
	files    map[string]file
	loading  map[string]chan struct{}
	version  map[string]uint64
}

type file struct {
	fd       int
	created  time.Time
	lifetime time.Duration // zero means the backing value is immutable
}

const maxFilesPerContainer = 128

// Register creates the container's path table before any seccomp notification
// can populate it. Re-registration releases the old backing files first.
func (c *Store) Register(id string) {
	c.Remove(id, false)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.containers == nil {
		c.containers = make(map[string]*container)
	}
	c.containers[id] = &container{
		files: make(map[string]file), loading: make(map[string]chan struct{}),
		version: make(map[string]uint64),
	}
}

// Open returns a new read-only file description; the caller must close it.
func (c *Store) Open(id, path string) (int, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry := c.containers[id]
	if entry == nil || entry.disabled {
		return -1, false
	}
	return openFile(entry, path)
}

func openFile(entry *container, path string) (int, bool) {
	file, ok := entry.files[path]
	if !ok {
		return -1, false
	}
	// FUSE writes invalidate immediately. Refresh periodically as a bound on
	// changes made outside this container's FUSE mount.
	if file.lifetime > 0 && time.Since(file.created) >= file.lifetime {
		unix.Close(file.fd)
		delete(entry.files, path)
		return -1, false
	}
	fd, err := unix.Open(fmt.Sprintf("/proc/self/fd/%d", file.fd), unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		unix.Close(file.fd)
		delete(entry.files, path)
		return -1, false
	}
	return fd, true
}

// OpenOrCreate coalesces concurrent cache misses for one container and path.
// create transfers ownership of its returned FD to the store. The callback
// runs without the store lock; invalidation during creation discards its FD.
func (c *Store) OpenOrCreate(id, path string, lifetime time.Duration, create func() (int, error), valid func() bool) (int, bool) {
	for {
		c.mu.Lock()
		entry := c.containers[id]
		if entry == nil || entry.disabled {
			c.mu.Unlock()
			return -1, false
		}
		if fd, ok := openFile(entry, path); ok {
			c.mu.Unlock()
			return fd, true
		}
		if pending := entry.loading[path]; pending != nil {
			c.mu.Unlock()
			<-pending
			continue
		}
		if len(entry.files) >= maxFilesPerContainer {
			c.mu.Unlock()
			return -1, false
		}
		pending := make(chan struct{})
		entry.loading[path] = pending
		version := entry.version[path]
		c.mu.Unlock()

		backing, err := create()
		stillValid := valid == nil || valid()
		c.mu.Lock()
		delete(entry.loading, path)
		close(pending)
		usable := err == nil && backing >= 0 && stillValid && c.containers[id] == entry &&
			!entry.disabled && entry.version[path] == version
		if usable {
			entry.files[path] = file{fd: backing, created: time.Now(), lifetime: lifetime}
			fd, ok := openFile(entry, path)
			c.mu.Unlock()
			return fd, ok
		}
		c.mu.Unlock()
		if backing >= 0 {
			unix.Close(backing)
		}
		return -1, false
	}
}

// Put stores a backing FD until its lifetime expires. A zero lifetime means
// immutable content. The caller retains ownership of fd.
func (c *Store) Put(id, path string, fd int, lifetime time.Duration, valid func() bool) bool {
	if valid != nil && !valid() {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	container := c.containers[id]
	if container == nil || container.disabled {
		return false
	}
	if _, ok := container.files[path]; !ok && len(container.files) >= maxFilesPerContainer {
		return false
	}
	owned, err := unix.Dup(fd)
	if err != nil {
		return false
	}
	if existing, ok := container.files[path]; ok {
		unix.Close(existing.fd)
	}
	container.version[path]++
	container.files[path] = file{fd: owned, created: time.Now(), lifetime: lifetime}
	return true
}

func (c *Store) Invalidate(path string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, container := range c.containers {
		if container.version != nil {
			container.version[path]++
		}
		if file, ok := container.files[path]; ok {
			unix.Close(file.fd)
			delete(container.files, path)
		}
	}
}

// Remove closes every backing FD. When disable is true, later Put calls stay
// disabled until the next Register (for example after a mount view change).
func (c *Store) Remove(id string, disable bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry := c.containers[id]
	if entry == nil {
		if disable {
			if c.containers == nil {
				c.containers = make(map[string]*container)
			}
			c.containers[id] = &container{disabled: true}
		}
		return
	}
	for _, file := range entry.files {
		unix.Close(file.fd)
	}
	if disable {
		c.containers[id] = &container{disabled: true}
	} else {
		delete(c.containers, id)
	}
}
