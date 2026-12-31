package seccomp

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	libseccomp "github.com/seccomp/libseccomp-golang"
	"github.com/w7panel/sysrunc/fs/internal/domain"
	"github.com/w7panel/sysrunc/fs/internal/handler/implementations"
	"golang.org/x/sys/unix"
)

type sysinfoTestContainer struct {
	domain.ContainerIface
	id string
}

func (c *sysinfoTestContainer) ID() string { return c.id }

type sysinfoTestReader struct{ calls int }

func (r *sysinfoTestReader) ReadSysinfoMemory(context.Context, string, uint32) (implementations.SysinfoMemory, bool, error) {
	r.calls++
	return implementations.SysinfoMemory{TotalRAM: 512 << 20, FreeRAM: 128 << 20}, true, nil
}

type sysinfoTestMemParser struct {
	countingMemParser
	values []unix.Sysinfo_t
}

func (p *sysinfoTestMemParser) WriteSyscallBytesArgs(_ uint32, elems []memParserDataElem) error {
	var info unix.Sysinfo_t
	copy(unsafe.Slice((*byte)(unsafe.Pointer(&info)), int(unsafe.Sizeof(info))), elems[0].data)
	p.values = append(p.values, info)
	return nil
}

// A real tracee changes comm without changing its PID/start time. This catches
// the old decision cache incorrectly reusing a negative or positive decision.
func TestSysinfoNameHelper(t *testing.T) {
	if os.Getenv("SYSRUNC_SYSINFO_NAME_HELPER") != "1" {
		return
	}
	runtime.LockOSThread()
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		name := append([]byte(scanner.Text()), 0)
		if err := unix.Prctl(unix.PR_SET_NAME, uintptr(unsafe.Pointer(&name[0])), 0, 0, 0); err != nil {
			os.Exit(2)
		}
		fmt.Println(unix.Gettid())
	}
	os.Exit(0)
}

func TestSysinfoPassthroughAndRename(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestSysinfoNameHelper$")
	cmd.Env = append(os.Environ(), "SYSRUNC_SYSINFO_NAME_HELPER=1")
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { input.Close(); cmd.Wait() }()
	scan := bufio.NewScanner(output)
	reader := &sysinfoTestReader{}
	parser := &sysinfoTestMemParser{}
	tracer := &syscallTracer{service: &SyscallMonitorService{sysinfoMemoryReader: reader}, memParser: parser}
	cntr := &sysinfoTestContainer{id: "rename"}
	for i, name := range []string{"k3s-server", "free", "containerd", "free"} {
		fmt.Fprintln(input, name)
		if !scan.Scan() {
			t.Fatal("helper did not acknowledge rename")
		}
		pid, err := strconv.ParseUint(scan.Text(), 10, 32)
		if err != nil {
			t.Fatal(err)
		}
		req := &sysRequest{ID: uint64(i + 1), Pid: uint32(pid), Data: libseccomp.ScmpNotifData{Args: []uint64{123}}}
		calls := reader.calls
		resp, err := tracer.processSysinfo(req, -1, cntr)
		if err != nil {
			t.Fatal(err)
		}
		if name != "free" {
			if resp.Flags != libseccomp.NotifRespFlagContinue || reader.calls != calls {
				t.Fatalf("%s used worker or failed to continue: %#v calls=%d", name, resp, reader.calls)
			}
		} else if resp.Flags != 0 || resp.Error != 0 || len(parser.values) == 0 || parser.values[len(parser.values)-1].Totalram != 512<<20 {
			t.Fatalf("free response not virtualized: %#v values=%+v", resp, parser.values)
		}
	}
	if tracer.sysinfoPassthrough.Load() != 2 {
		t.Fatal("passthrough metric did not count both native requests")
	}
}

func TestSysinfoMemoryCacheIsolationTTLAndRelease(t *testing.T) {
	var cache sysinfoMemoryCache
	owner := &sysinfoTestContainer{id: "same-container"}
	key := sysinfoMemoryKey{containerID: owner.id, registration: owner, cgroup: "/one", cgroupIno: 10, pidnsIno: 20}
	calls := 0
	load := func() (implementations.SysinfoMemory, bool, error) {
		calls++
		return implementations.SysinfoMemory{TotalRAM: uint64(calls)}, true, nil
	}
	for i := 0; i < 2; i++ {
		value, ok, err := cache.get(key, load)
		if err != nil || !ok || value.TotalRAM != 1 {
			t.Fatalf("cache hit returned %+v %v %v", value, ok, err)
		}
	}
	for _, change := range []func(*sysinfoMemoryKey){
		func(k *sysinfoMemoryKey) { k.registration = &sysinfoTestContainer{id: owner.id} },
		func(k *sysinfoMemoryKey) { k.cgroup = "/two" },
		func(k *sysinfoMemoryKey) { k.cgroupIno++ },
		func(k *sysinfoMemoryKey) { k.pidnsIno++ },
	} {
		other := key
		change(&other)
		before := calls
		cache.get(other, load)
		if calls != before+1 {
			t.Fatal("snapshot crossed registration/cgroup/namespace identity")
		}
	}
	cache.mu.Lock()
	snapshot := cache.entries[key]
	snapshot.expiresAt = time.Now().Add(-time.Second)
	cache.entries[key] = snapshot
	cache.mu.Unlock()
	before := calls
	cache.get(key, load)
	if calls != before+1 {
		t.Fatal("expired data was reused")
	}
	cache.release(owner.id)
	if cache.metrics().Entries != 0 {
		t.Fatal("container release retained snapshots")
	}
	cache.get(key, load)
	if calls != before+2 {
		t.Fatal("released data was reused")
	}
}

func TestSysinfoMemoryCacheConcurrentMiss(t *testing.T) {
	var cache sysinfoMemoryCache
	var calls atomic.Int32
	key := sysinfoMemoryKey{containerID: "one"}
	start, finish := make(chan struct{}), make(chan struct{})
	load := func() (implementations.SysinfoMemory, bool, error) {
		if calls.Add(1) == 1 {
			close(start)
		}
		<-finish
		return implementations.SysinfoMemory{TotalRAM: 42}, true, nil
	}
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			memory, ok, err := cache.get(key, load)
			if err != nil || !ok || memory.TotalRAM != 42 {
				t.Errorf("unexpected snapshot: %+v %v %v", memory, ok, err)
			}
		}()
	}
	<-start
	close(finish)
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("concurrent miss called worker %d times", calls.Load())
	}
}

func TestSysinfoMemoryCacheDoesNotRetainFailuresOrReleasedLoads(t *testing.T) {
	for _, mode := range []string{"error", "continue", "release", "identity-change"} {
		t.Run(mode, func(t *testing.T) {
			var cache sysinfoMemoryCache
			key := sysinfoMemoryKey{containerID: "one"}
			calls := 0
			load := func() (implementations.SysinfoMemory, bool, error) {
				calls++
				switch mode {
				case "error":
					return implementations.SysinfoMemory{}, false, errors.New("worker unavailable")
				case "continue":
					return implementations.SysinfoMemory{}, false, nil
				case "identity-change":
					return implementations.SysinfoMemory{TotalRAM: 42}, true, errSysinfoViewChanged
				default:
					cache.release("one")
					return implementations.SysinfoMemory{TotalRAM: 42}, true, nil
				}
			}
			cache.get(key, load)
			cache.get(key, load)
			if calls != 2 || cache.metrics().Entries != 0 {
				t.Fatalf("%s was cached", mode)
			}
		})
	}
}

func TestSysinfoMemoryCacheCapacity(t *testing.T) {
	var cache sysinfoMemoryCache
	load := func() (implementations.SysinfoMemory, bool, error) {
		return implementations.SysinfoMemory{TotalRAM: 42}, true, nil
	}
	for i := 0; i < sysinfoSnapshotCapacity+1; i++ {
		memory, ok, err := cache.get(sysinfoMemoryKey{cgroup: strconv.Itoa(i)}, load)
		if err != nil || !ok || memory.TotalRAM != 42 {
			t.Fatalf("capacity affected response: %+v %v %v", memory, ok, err)
		}
	}
	if cache.metrics().Entries > sysinfoSnapshotCapacity {
		t.Fatal("unbounded cache")
	}
}

func TestSysinfoMemoryCacheUsesResourceTTL(t *testing.T) {
	if err := implementations.ConfigureResourceCacheTTL(500*time.Millisecond, true); err != nil {
		t.Fatal(err)
	}
	defer implementations.ConfigureResourceCacheTTL(200*time.Millisecond, false)
	var cache sysinfoMemoryCache
	key := sysinfoMemoryKey{containerID: "configured-ttl"}
	before := time.Now()
	cache.get(key, func() (implementations.SysinfoMemory, bool, error) {
		return implementations.SysinfoMemory{TotalRAM: 42}, true, nil
	})
	after := time.Now()
	expires := cache.entries[key].expiresAt
	if expires.Before(before.Add(500*time.Millisecond)) || expires.After(after.Add(500*time.Millisecond)) {
		t.Fatalf("sysinfo ignored the shared resource-cache-ttl: expiry=%v", expires)
	}
}

func BenchmarkSysinfoPassthrough(b *testing.B) {
	if implementations.ShouldVirtualizeSysinfoForPID(uint32(os.Getpid())) {
		b.Skip("benchmark executable named free")
	}
	reader := &sysinfoTestReader{}
	tracer := &syscallTracer{service: &SyscallMonitorService{sysinfoMemoryReader: reader}}
	req := &sysRequest{ID: 1, Pid: uint32(os.Getpid()), Data: libseccomp.ScmpNotifData{Args: []uint64{123}}}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		tracer.processSysinfo(req, -1, nil)
	}
	if reader.calls != 0 {
		b.Fatal("passthrough called worker")
	}
}

func TestSysinfoMemoryCacheSharesPendingFailureButRetriesNextRequest(t *testing.T) {
	key := sysinfoMemoryKey{containerID: "failed-worker"}
	pending := &sysinfoPending{done: make(chan struct{})}
	cache := sysinfoMemoryCache{entries: make(map[sysinfoMemoryKey]sysinfoSnapshot), loading: map[sysinfoMemoryKey]*sysinfoPending{key: pending}}
	workerErr := errors.New("worker timed out")
	var calls atomic.Int32
	load := func() (implementations.SysinfoMemory, bool, error) {
		calls.Add(1)
		return implementations.SysinfoMemory{}, false, workerErr
	}
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			memory, ok, err := cache.get(key, load)
			if !errors.Is(err, workerErr) || ok || memory.TotalRAM != 0 {
				t.Errorf("pending failure changed: %+v %v %v", memory, ok, err)
			}
		}()
	}
	pending.err = workerErr
	close(pending.done)
	wg.Wait()
	if calls.Load() != 0 {
		t.Fatalf("waiters retried a failed RPC %d times", calls.Load())
	}
	delete(cache.loading, key)
	cache.get(key, load)
	if calls.Load() != 1 || cache.metrics().Entries != 0 {
		t.Fatal("failure was retained instead of retrying the next request")
	}
}
