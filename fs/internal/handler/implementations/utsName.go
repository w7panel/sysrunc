package implementations

import (
	"fmt"
	"io"
	"os"
	"runtime"
	"syscall"

	"golang.org/x/sys/unix"
)

type utsNameResult struct {
	data []byte
	err  error
}

func readUTSNameAt(data []byte, offset int64, dst []byte) (int, error) {
	if offset < 0 {
		return 0, syscall.EINVAL
	}
	if offset >= int64(len(data)) {
		return 0, io.EOF
	}
	return copy(dst, data[offset:]), nil
}

// readUTSNameForPID reads a live UTS value without starting an nsenter agent.
// A separate locked goroutine keeps a failed namespace restoration from
// returning a contaminated OS thread to the Go scheduler.
func readUTSNameForPID(pid uint32, resource string) ([]byte, error) {
	if pid == 0 || (resource != "hostname" && resource != "domainname") {
		return nil, fmt.Errorf("invalid UTS request: pid=%d resource=%q", pid, resource)
	}
	result := make(chan utsNameResult, 1)
	go func() {
		runtime.LockOSThread()
		restored := true
		defer func() {
			if restored {
				runtime.UnlockOSThread()
			}
		}()
		original, err := os.Open("/proc/thread-self/ns/uts")
		if err != nil {
			result <- utsNameResult{err: err}
			return
		}
		defer original.Close()
		target, err := os.Open(fmt.Sprintf("/proc/%d/ns/uts", pid))
		if err != nil {
			result <- utsNameResult{err: err}
			return
		}
		defer target.Close()
		if err := unix.Setns(int(target.Fd()), unix.CLONE_NEWUTS); err != nil {
			result <- utsNameResult{err: err}
			return
		}
		restored = false
		var uts unix.Utsname
		readErr := unix.Uname(&uts)
		if err := unix.Setns(int(original.Fd()), unix.CLONE_NEWUTS); err != nil {
			result <- utsNameResult{err: fmt.Errorf("restore UTS namespace: %w", err)}
			// An un-restored thread must never run another goroutine.
			runtime.Goexit()
		}
		restored = true
		if readErr != nil {
			result <- utsNameResult{err: readErr}
			return
		}
		name := unix.ByteSliceToString(uts.Nodename[:])
		if resource == "domainname" {
			name = unix.ByteSliceToString(uts.Domainname[:])
		}
		result <- utsNameResult{data: []byte(name + "\n")}
	}()
	value := <-result
	return value.data, value.err
}
