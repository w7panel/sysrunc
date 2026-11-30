package seccomp

import (
	"fmt"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// procSnapshotCache owns sealed backing files for a container. Each open
// reopens the backing file, rather than duplicating its open file description:
// ADDFD must give separate opens independent read offsets.
type procSnapshotCache struct {
	mu         sync.Mutex
	containers map[string]*procSnapshotContainer
}

type procSnapshotContainer struct {
	disabled bool
	files    map[string]procSnapshotFile
}

type procSnapshotFile struct {
	fd      int
	created time.Time
}

const maxCachedProcSnapshots = 128
const procSnapshotLifetime = 5 * time.Second

var prewarmProcSnapshots = []string{
	"/proc/sys/user/max_user_namespaces",
	"/proc/sys/kernel/threads-max",
}

func (c *procSnapshotCache) open(id, path string) (int, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	container := c.containers[id]
	if container == nil || container.disabled {
		return -1, false
	}
	file, ok := container.files[path]
	if !ok {
		return -1, false
	}
	// FUSE writes invalidate immediately. Refresh periodically as a bound on
	// changes made outside this container's FUSE mount.
	if time.Since(file.created) >= procSnapshotLifetime {
		unix.Close(file.fd)
		delete(container.files, path)
		return -1, false
	}
	fd, err := unix.Open(fmt.Sprintf("/proc/self/fd/%d", file.fd), unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		unix.Close(file.fd)
		delete(container.files, path)
		return -1, false
	}
	return fd, true
}

func (c *procSnapshotCache) put(id, path string, fd int) {
	c.putIf(id, path, fd, nil)
}

func (c *procSnapshotCache) putIf(id, path string, fd int, valid func() bool) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if valid != nil && !valid() {
		return false
	}
	if c.containers == nil {
		c.containers = make(map[string]*procSnapshotContainer)
	}
	container := c.containers[id]
	if container == nil {
		container = &procSnapshotContainer{files: make(map[string]procSnapshotFile)}
		c.containers[id] = container
	}
	if container.disabled {
		return false
	}
	if _, ok := container.files[path]; !ok && len(container.files) >= maxCachedProcSnapshots {
		return false
	}
	owned, err := unix.Dup(fd)
	if err != nil {
		return false
	}
	if existing, ok := container.files[path]; ok {
		unix.Close(existing.fd)
	}
	container.files[path] = procSnapshotFile{fd: owned, created: time.Now()}
	return true
}

func (c *procSnapshotCache) invalidate(path string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, container := range c.containers {
		if file, ok := container.files[path]; ok {
			unix.Close(file.fd)
			delete(container.files, path)
		}
	}
}

func (c *procSnapshotCache) remove(id string, disable bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	container := c.containers[id]
	if container == nil {
		if disable {
			if c.containers == nil {
				c.containers = make(map[string]*procSnapshotContainer)
			}
			c.containers[id] = &procSnapshotContainer{disabled: true}
		}
		return
	}
	for _, file := range container.files {
		unix.Close(file.fd)
	}
	if disable {
		c.containers[id] = &procSnapshotContainer{disabled: true}
	} else {
		delete(c.containers, id)
	}
}
