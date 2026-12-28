package fuse

import (
	"container/list"
	"sync"

	"bazil.org/fuse/fs"
)

// 每个挂载最多保留这些路径。内核仍引用或句柄仍持有的 Node 不计入此上限，
// 必须等到 FUSE 释放引用后才能回收；不能在路径淘汰时销毁它们。
const defaultNodeCacheLimit = 4096

type nodeCacheEntry struct {
	path string
	node fs.Node
}

type nodeCache struct {
	mu      sync.Mutex
	limit   int // 零值使用默认上限。
	entries map[string]*list.Element
	lru     list.List
}

func (c *nodeCache) get(path string) (fs.Node, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if elem := c.entries[path]; elem != nil {
		c.lru.MoveToFront(elem)
		return elem.Value.(nodeCacheEntry).node, true
	}
	return nil, false
}

func (c *nodeCache) insert(path string, node fs.Node, replace bool) fs.Node {
	c.mu.Lock()
	defer c.mu.Unlock()
	if elem := c.entries[path]; elem != nil {
		if replace {
			elem.Value = nodeCacheEntry{path: path, node: node}
		}
		c.lru.MoveToFront(elem)
		return elem.Value.(nodeCacheEntry).node
	}
	if c.entries == nil {
		c.entries = make(map[string]*list.Element)
	}
	limit := c.limit
	if limit <= 0 {
		limit = defaultNodeCacheLimit
	}
	// 先淘汰再插入，避免 map 因瞬时超限增长。
	if len(c.entries) >= limit {
		oldest := c.lru.Back()
		delete(c.entries, oldest.Value.(nodeCacheEntry).path)
		c.lru.Remove(oldest)
	}
	c.entries[path] = c.lru.PushFront(nodeCacheEntry{path: path, node: node})
	return node
}

func (c *nodeCache) forget(path string, file *File) {
	c.mu.Lock()
	defer c.mu.Unlock()
	elem := c.entries[path]
	if elem == nil {
		return
	}
	var current *File
	switch node := elem.Value.(nodeCacheEntry).node.(type) {
	case *File:
		current = node
	case *Dir:
		current = &node.File
	}
	if current == file {
		delete(c.entries, path)
		c.lru.Remove(elem)
	}
}
