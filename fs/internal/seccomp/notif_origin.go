package seccomp

import (
	"fmt"
	"os"
	"regexp"
	"strings"

	"golang.org/x/sys/unix"
)

const (
	notifyOuter = iota
	notifyInnerPod
	notifyNestedOther
	notifyUnknown
	notifyOriginCount
)

var notifyOriginNames = [...]string{"outer", "inner_pod", "nested_other", "unknown"}

func NotifyOriginNames() [notifyOriginCount]string { return notifyOriginNames }

var podUIDPattern = regexp.MustCompile(`^pod[0-9a-fA-F]{8}[-_][0-9a-fA-F]{4}[-_][0-9a-fA-F]{4}[-_][0-9a-fA-F]{4}[-_][0-9a-fA-F]{12}$`)

// classifyNotifyOrigin uses the tracee's host PID, not the outer listener's
// container ID. The latter is also used by inherited filters in inner Pods.
func classifyNotifyOrigin(traceePID, outerInitPID uint32) int {
	if traceePID == 0 || outerInitPID == 0 {
		return notifyUnknown
	}
	outerCgroup, err := unifiedCgroupPath(outerInitPID)
	if err != nil {
		return notifyUnknown
	}
	traceeCgroup, err := unifiedCgroupPath(traceePID)
	if err != nil {
		return notifyUnknown
	}
	if innerPodCgroup(outerCgroup, traceeCgroup) {
		return notifyInnerPod
	}
	var outerNS, traceeNS unix.Stat_t
	if err := unix.Stat(fmt.Sprintf("/proc/%d/ns/pid", outerInitPID), &outerNS); err != nil {
		return notifyUnknown
	}
	if err := unix.Stat(fmt.Sprintf("/proc/%d/ns/pid", traceePID), &traceeNS); err != nil {
		return notifyUnknown
	}
	if outerNS.Dev == traceeNS.Dev && outerNS.Ino == traceeNS.Ino {
		return notifyOuter
	}
	return notifyNestedOther
}

func unifiedCgroupPath(pid uint32) (string, error) {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", pid))
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "0::/") {
			return strings.TrimPrefix(line, "0::"), nil
		}
	}
	return "", fmt.Errorf("process %d has no unified cgroup", pid)
}

func innerPodCgroup(outer, tracee string) bool {
	root := strings.TrimSuffix(outer, "/init.scope")
	if root == "" || !strings.HasPrefix(tracee, root+"/") {
		return false
	}
	relative := strings.TrimPrefix(tracee, root+"/")
	parts := strings.Split(relative, "/")
	if len(parts) < 3 || parts[0] != "kubepods" {
		return false
	}
	index := 1
	if parts[index] == "burstable" || parts[index] == "besteffort" {
		index++
	}
	return len(parts) > index+1 && podUIDPattern.MatchString(parts[index]) && parts[index+1] != ""
}
