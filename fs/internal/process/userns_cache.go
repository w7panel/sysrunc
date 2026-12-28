package process

import (
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/opencontainers/runc/libcontainer/user"
	"golang.org/x/sys/unix"
)

const usernsRootCacheCapacity = 128
const usernsRootCacheTTL = time.Minute

type namespaceIdentity struct{ dev, ino uint64 }
type rootIDKey struct{ target, reader namespaceIdentity }
type rootIDEntry struct {
	uid, gid       uint32
	target, reader *os.File
	expires        time.Time
	timer          *time.Timer
}
type usernsRootCache struct {
	mu      sync.Mutex
	entries map[rootIDKey]*rootIDEntry
}

func namespaceID(path string) (namespaceIdentity, error) {
	var st unix.Stat_t
	if err := unix.Stat(path, &st); err != nil {
		return namespaceIdentity{}, err
	}
	return namespaceIdentity{uint64(st.Dev), st.Ino}, nil
}
func namespaceFileID(f *os.File) (namespaceIdentity, error) {
	var st unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &st); err != nil {
		return namespaceIdentity{}, err
	}
	return namespaceIdentity{uint64(st.Dev), st.Ino}, nil
}

func (c *usernsRootCache) remove(key rootIDKey) {
	e := c.entries[key]
	delete(c.entries, key)
	e.timer.Stop()
	e.target.Close()
	e.reader.Close()
}
func (c *usernsRootCache) get(key rootIDKey) (uint32, uint32, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.entries[key]
	if e == nil {
		return 0, 0, false
	}
	if !time.Now().Before(e.expires) {
		c.remove(key)
		return 0, 0, false
	}
	return e.uid, e.gid, true
}

// put 接管两个 FD；固定 TTL（不因命中续期）保证闲置 service 也会释放 namespace。
func (c *usernsRootCache) put(key rootIDKey, target, reader *os.File, uid, gid uint32) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[rootIDKey]*rootIDEntry)
	}
	if c.entries[key] != nil {
		target.Close()
		reader.Close()
		return
	}
	if len(c.entries) >= usernsRootCacheCapacity {
		var oldestKey rootIDKey
		var oldest *rootIDEntry
		for k, e := range c.entries {
			if oldest == nil || e.expires.Before(oldest.expires) {
				oldestKey, oldest = k, e
			}
		}
		c.remove(oldestKey)
	}
	e := &rootIDEntry{uid: uid, gid: gid, target: target, reader: reader, expires: time.Now().Add(usernsRootCacheTTL)}
	c.entries[key] = e
	e.timer = time.AfterFunc(usernsRootCacheTTL, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.entries[key] == e {
			c.remove(key)
		}
	})
}

func openProcFile(dir *os.File, name string) (*os.File, error) {
	fd, err := unix.Openat(int(dir.Fd()), name, unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), name), nil
}
func readRootID(dir *os.File, name string) (uint32, bool, error) {
	f, err := openProcFile(dir, name)
	if err != nil {
		return 0, false, err
	}
	defer f.Close()
	mappings, err := user.ParseIDMap(f)
	if err != nil {
		return 0, false, err
	}
	for _, m := range mappings {
		if m.ID == 0 && m.Count > 0 {
			return uint32(m.ParentID), true, nil
		}
	}
	return 0, false, nil
}

func (p *process) usernsRootIDs() (uint32, uint32, error) {
	path := fmt.Sprintf("/proc/%d", p.pid)
	target, err := os.Open(path + "/ns/user")
	if err != nil {
		return 0, 0, err
	}
	owned := true
	defer func() {
		if owned {
			target.Close()
		}
	}()
	reader, err := os.Open("/proc/thread-self/ns/user")
	if err != nil {
		return 0, 0, err
	}
	defer func() {
		if owned {
			reader.Close()
		}
	}()
	targetID, err := namespaceFileID(target)
	if err != nil {
		return 0, 0, err
	}
	// 两个 namespace 在整个查找期间均由 FD 固定，排除 stat 与查找之间的 inode 复用。
	readerID, err := namespaceFileID(reader)
	if err != nil {
		return 0, 0, err
	}
	key := rootIDKey{targetID, readerID}
	if p.ps != nil {
		if uid, gid, ok := p.ps.rootIDs.get(key); ok {
			return uid, gid, nil
		}
	}
	// 打开的 proc 目录绑定当前进程；后续 openat 不会跟随复用的 PID。
	dir, err := os.Open(path)
	if err != nil {
		return 0, 0, err
	}
	defer dir.Close()
	before, err := openProcFile(dir, "ns/user")
	if err != nil {
		return 0, 0, err
	}
	beforeID, err := namespaceFileID(before)
	before.Close()
	if err != nil {
		return 0, 0, err
	}
	if beforeID != key.target {
		return 0, 0, unix.EAGAIN
	}
	uid, uidOK, err := readRootID(dir, "uid_map")
	if err != nil {
		return 0, 0, err
	}
	gid, gidOK, err := readRootID(dir, "gid_map")
	if err != nil {
		return 0, 0, err
	}
	// user namespace 只能切换到后代，无法切回原 namespace；前后相同排除读取中途切换。
	after, err := openProcFile(dir, "ns/user")
	if err != nil {
		return 0, 0, err
	}
	afterID, err := namespaceFileID(after)
	after.Close()
	if err != nil {
		return 0, 0, err
	}
	readerAfter, err := namespaceID("/proc/thread-self/ns/user")
	if err != nil {
		return 0, 0, err
	}
	if afterID != key.target || readerAfter != key.reader {
		return 0, 0, unix.EAGAIN
	}
	// 映射仅允许写入一次；空映射和 overflow 值仍可能变化，不加入缓存。
	if uidOK && gidOK && p.ps != nil {
		p.ps.rootIDs.put(key, target, reader, uid, gid)
		owned = false
	}
	if !uidOK {
		uid, err = overflowUid()
		if err != nil {
			uid = 65534
		}
	}
	if !gidOK {
		gid, err = overflowGid()
		if err != nil {
			gid = 65534
		}
	}
	return uid, gid, nil
}
