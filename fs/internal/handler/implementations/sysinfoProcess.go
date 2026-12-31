package implementations

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ShouldVirtualizeSysinfoForPID is checked before worker IPC and again by the
// worker. Only free gets synthetic memory. Never cache this decision by PID:
// exec and PR_SET_NAME can change the match without changing the start time.
func ShouldVirtualizeSysinfoForPID(pid uint32) bool {
	if pid == 0 {
		return false
	}
	exe, _ := os.Readlink(fmt.Sprintf("/proc/%d/exe", pid))
	if filepath.Base(exe) == "free" {
		return true
	}
	comm, err := os.ReadFile(fmt.Sprintf("/proc/%d/comm", pid))
	return err == nil && strings.TrimSpace(string(comm)) == "free"
}
