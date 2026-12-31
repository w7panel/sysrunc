package fuse

import (
	"sync"
	"sync/atomic"
	"unsafe"
)

const stateIOShardCount = 64

// stateIOGate 将在途 IO 分散到各请求分片；全局关闭标志在运行期间只读。
// 零值可用；关闭后不可重新开启，也不可在首次使用后复制。
type stateIOGate struct {
	closed atomic.Bool
	_      [128 - unsafe.Sizeof(atomic.Bool{})]byte
	shards [stateIOShardCount]stateIOShard
}

// 使用 128 字节间隔，避免相邻分片共享常见架构的 cacheline。
type stateIOShard struct {
	mu sync.RWMutex
	_  [128 - unsafe.Sizeof(sync.RWMutex{})]byte
}

// enter 返回持有读锁的分片，调用者须在 IO 完成后 RUnlock。
// 关闭后返回 nil。关闭标志的读取是请求是否获准执行的判定点。
func (g *stateIOGate) enter(requestID uint64) *sync.RWMutex {
	shard := &g.shards[requestID%stateIOShardCount].mu
	shard.RLock()
	if g.closed.Load() {
		shard.RUnlock()
		return nil
	}
	return shard
}

// quiesce 先拒绝新 IO，再逐片等待已获准的 IO 释放读锁。
// 因为 closed 不再恢复，已排空的分片不会产生新的获准 IO。
// 多个调用者可同时关闭，每个调用者返回时均已完成排空。
func (g *stateIOGate) quiesce() {
	g.closed.Store(true)
	for i := range g.shards {
		g.shards[i].mu.Lock()
		g.shards[i].mu.Unlock()
	}
}
