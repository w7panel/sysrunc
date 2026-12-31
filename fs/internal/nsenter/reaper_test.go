package nsenter

import (
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func BenchmarkReapAdoptedContainerChildrenIdle(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		reapAdoptedContainerChildren()
	}
}

func TestHasExitedChildDoesNotClaimIt(t *testing.T) {
	cmd := exec.Command("true")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for !hasExitedChild() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if !hasExitedChild() {
		t.Fatal("exited child was not observable")
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("waitid claimed the child: %v", err)
	}
}

// This opt-in test needs a host with permission to create a nested PID
// namespace. It verifies that the waitid fast path still scans and reaps a
// child whose PID namespace differs from the reaper's.
func TestReaperClaimsExitedChildInNestedPIDNamespace(t *testing.T) {
	if os.Getenv("SYSRUNC_REAPER_PIDNS_INTEGRATION") != "1" {
		t.Skip("set SYSRUNC_REAPER_PIDNS_INTEGRATION=1 on a privileged test host")
	}
	cmd := exec.Command("/bin/true")
	cmd.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWPID}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	claimed := false
	defer func() {
		if !claimed {
			_ = cmd.Process.Kill()
			_, _ = syscall.Wait4(pid, nil, 0, nil)
		}
		_ = cmd.Process.Release()
	}()
	selfNS, err := os.Readlink("/proc/self/ns/pid")
	if err != nil {
		t.Fatal(err)
	}
	childNS, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/ns/pid")
	if err != nil {
		t.Fatal(err)
	}
	if childNS == selfNS {
		t.Fatal("child did not enter a new PID namespace")
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		var info unix.Siginfo
		if err := unix.Waitid(unix.P_PID, pid, &info, unix.WEXITED|unix.WNOHANG|unix.WNOWAIT, nil); err != nil {
			t.Fatal(err)
		} else if info.Signo != 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("nested PID namespace child did not exit")
		}
		time.Sleep(time.Millisecond)
	}
	if !hasExitedChild() {
		t.Fatal("waitid fast path missed an exited child in another PID namespace")
	}
	result := reapAdoptedContainerChildren()
	if !result.exited || !result.reaped {
		t.Fatalf("nested PID namespace child was not reaped: %+v", result)
	}
	var status syscall.WaitStatus
	if reaped, err := syscall.Wait4(pid, &status, syscall.WNOHANG, nil); err != syscall.ECHILD {
		t.Fatalf("reaper did not claim nested PID namespace child: pid=%d err=%v", reaped, err)
	}
	claimed = true
}

// TestReaperDoesNotBlockNewNsenter verifies that signaling the zombie reaper
// while an nsenter is active does not prevent a new nsenter from starting.
//
// This is a regression test for a deadlock caused by Go's sync.RWMutex
// writer-preference: when the reaper's Lock() was pending (waiting for an
// active nsenter's RLock to be released), all new RLock() callers — including
// FUSE handlers that needed to start their own nsenter — were blocked. If the
// active nsenter depended on one of those FUSE handlers to complete, the
// system deadlocked.
//
// The fix replaced Lock() with TryLock() in the reaper goroutine so it never
// registers a pending writer.
func TestReaperDoesNotBlockNewNsenter(t *testing.T) {
	zr := newZombieReaper()

	// Simulate an active nsenter holding the read lock.
	zr.nsenterStarted()

	// Signal the reaper multiple times over a few seconds to ensure at least
	// one signal arrives after the reaper's internal delay and the goroutine
	// reaches its lock attempt.
	for i := 0; i < 5; i++ {
		zr.nsenterReapReq()
		time.Sleep(500 * time.Millisecond)
	}

	// Try to start a second nsenter from a new goroutine. This calls RLock().
	// If the reaper registered a pending writer via Lock(), this blocks
	// indefinitely due to writer-preference.
	done := make(chan struct{})
	go func() {
		zr.nsenterStarted()
		zr.nsenterEnded()
		close(done)
	}()

	select {
	case <-done:
		// New nsenter started successfully — no writer-preference deadlock.
	case <-time.After(3 * time.Second):
		t.Fatal("nsenterStarted() blocked: reaper's pending write lock is starving new readers")
	}

	zr.nsenterEnded()
}

// TestReapProcessAsyncReleasesCallerPromptly verifies that reapProcessAsync
// does not block the caller. This is a regression test for a deadlock where
// SendRequest() called Process.Wait() synchronously while holding the reaper
// RLock. If the child's exit was delayed (e.g., by the kernel's fuse_flush on
// inherited FUSE file descriptors), the RLock was held indefinitely, preventing
// both the reaper and new FUSE handlers from making progress.
//
// The fix moved Process.Wait() into reapProcessAsync, which waits in a
// background goroutine so the caller can release the RLock immediately.
func TestReapProcessAsyncReleasesCallerPromptly(t *testing.T) {
	cmd := exec.Command("sleep", "3")
	if err := cmd.Start(); err != nil {
		t.Fatalf("failed to start child: %v", err)
	}
	defer cmd.Process.Kill()

	zr := newZombieReaper()

	// Simulate SendRequest's locking pattern: hold RLock, schedule async
	// reap, release RLock.
	zr.nsenterStarted()
	zr.reapProcessAsync(cmd.Process)
	zr.nsenterEnded()

	// The reaper must be able to acquire Lock immediately. If
	// reapProcessAsync blocked the caller (old behavior), the RLock would
	// still be held and this would time out.
	locked := make(chan struct{})
	go func() {
		zr.mu.Lock()
		zr.mu.Unlock()
		close(locked)
	}()

	select {
	case <-locked:
		// RLock was released before the child exited.
	case <-time.After(2 * time.Second):
		t.Fatal("reaper Lock blocked: reapProcessAsync is not releasing the caller promptly")
	}

	// The child must still be alive, proving we did not wait synchronously.
	if err := cmd.Process.Signal(syscall.Signal(0)); err != nil {
		t.Fatalf("child exited prematurely: reapProcessAsync should not wait synchronously: %v", err)
	}
}

func TestReaperDoesNotClaimRecoveryChild(t *testing.T) {
	zr := newZombieReaper()
	unlock := ProtectChildWait()
	defer unlock()
	cmd := exec.Command("true")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	zr.nsenterReapReq()
	time.Sleep(50 * time.Millisecond)
	if err := cmd.Wait(); err != nil {
		t.Fatalf("reaper claimed a child waited by another subsystem: %v", err)
	}
}

func TestReaperDoesNotClaimUnmountHelper(t *testing.T) {
	cmd := exec.Command("true")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// fusermount3 is also a direct child in FS's PID namespace. Its caller
	// may not hold ProtectChildWait, so an explicit reap request must leave it.
	time.Sleep(50 * time.Millisecond)
	result := reapAdoptedContainerChildren()
	if !result.exited || result.reaped {
		t.Fatalf("same-namespace helper must remain for its caller: %+v", result)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("reaper claimed a helper waited by its caller: %v", err)
	}
}
