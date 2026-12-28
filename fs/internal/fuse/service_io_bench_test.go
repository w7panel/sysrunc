package fuse

import (
	"sync"
	"sync/atomic"
	"testing"
)

// 对照只测入口/退出成本，不包含 FUSE、handler 或 syscall 开销。
func BenchmarkStateIO(b *testing.B) {
	b.Run("global", func(b *testing.B) {
		var mu sync.RWMutex
		closed := false
		b.Run("serial", func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				mu.RLock()
				if closed {
					b.Fatal("closed")
				}
				mu.RUnlock()
			}
		})
		b.Run("parallel", func(b *testing.B) {
			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					mu.RLock()
					if closed {
						b.Fatal("closed")
					}
					mu.RUnlock()
				}
			})
		})
	})
	b.Run("sharded", func(b *testing.B) {
		var gate stateIOGate
		b.Run("serial", func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				guard := gate.enter(uint64(i))
				if guard == nil {
					b.Fatal("closed")
				}
				guard.RUnlock()
			}
		})
		b.Run("parallel", func(b *testing.B) {
			var ids atomic.Uint64
			b.RunParallel(func(pb *testing.PB) {
				id := ids.Add(1)
				for pb.Next() {
					guard := gate.enter(id)
					if guard == nil {
						b.Fatal("closed")
					}
					guard.RUnlock()
					id++
				}
			})
		})
	})
}
