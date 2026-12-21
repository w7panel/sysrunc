package fuse

import (
	"os"
	"strconv"
	"strings"
	"syscall"
)

// RejectHostNetworkSysctlWrite keeps virtual network sysctl writes from
// changing the node's network namespace. The backing handler can raise host
// limits, so an unverifiable writer is rejected too.
func RejectHostNetworkSysctlWrite(path string, pid uint32) error {
	if !strings.HasPrefix(path, "/proc/sys/net/") {
		return nil
	}
	host, hostErr := os.Stat("/proc/1/ns/net")
	writer, writerErr := os.Stat("/proc/" + strconv.FormatUint(uint64(pid), 10) + "/ns/net")
	if hostErr != nil || writerErr != nil || os.SameFile(host, writer) {
		return syscall.EPERM
	}
	return nil
}
