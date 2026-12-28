package fuse

import (
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestStateIOQuiesceDrainsAllShards(t *testing.T) {
	var gate stateIOGate
	guards := make([]*sync.RWMutex, stateIOShardCount)
	for i := range guards {
		guards[i] = gate.enter(uint64(i))
		if guards[i] == nil {
			t.Fatal("open gate rejected request")
		}
	}
	done := make(chan struct{})
	go func() { gate.quiesce(); close(done) }()
	deadline := time.After(5 * time.Second)
	for !gate.closed.Load() {
		select {
		case <-deadline:
			t.Fatal("quiesce did not close gate")
		default:
			runtime.Gosched()
		}
	}
	// 关闭立即阻止尚未开始的请求，包括尚未被 quiesce 遍历的分片。
	if guard := gate.enter(stateIOShardCount - 1); guard != nil {
		guard.RUnlock()
		t.Fatal("closed gate admitted request")
	}
	for i, guard := range guards {
		select {
		case <-done:
			t.Fatalf("quiesce returned with shard %d active", i)
		default:
		}
		guard.RUnlock()
	}
	select {
	case <-done:
	case <-deadline:
		t.Fatal("quiesce did not drain")
	}
	for i := 0; i < stateIOShardCount; i++ {
		if guard := gate.enter(uint64(i)); guard != nil {
			guard.RUnlock()
			t.Fatal("closed gate admitted request")
		}
	}
	gate.quiesce()
}

func TestStateIOConcurrentQuiesce(t *testing.T) {
	var gate stateIOGate
	var active atomic.Int64
	var workers sync.WaitGroup
	var ready sync.WaitGroup
	ready.Add(32)
	for i := 0; i < 32; i++ {
		workers.Add(1)
		go func(id uint64) {
			defer workers.Done()
			ready.Done()
			for {
				guard := gate.enter(id)
				if guard == nil {
					return
				}
				active.Add(1)
				runtime.Gosched()
				active.Add(-1)
				guard.RUnlock()
			}
		}(uint64(i))
	}
	ready.Wait()
	var closers sync.WaitGroup
	for i := 0; i < 4; i++ {
		closers.Add(1)
		go func() {
			defer closers.Done()
			gate.quiesce()
			if active.Load() != 0 {
				t.Error("quiesce returned with active requests")
			}
		}()
	}
	closers.Wait()
	workers.Wait()
}
