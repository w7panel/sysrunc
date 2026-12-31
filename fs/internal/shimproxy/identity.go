package shimproxy

import (
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

// PeerMatchesOuter accepts only a process inside one registered outer FS
// container's node namespaces and cgroup subtree. An inner Pod process has
// different mount and PID namespaces and cannot claim the outer shim role.
func PeerMatchesOuter(peerPID, outerPID int) bool {
	if peerPID <= 0 || outerPID <= 0 {
		return false
	}
	outerCgroup, err := cgroupPath(outerPID)
	if err != nil {
		return false
	}
	peerCgroup, err := cgroupPath(peerPID)
	if err != nil {
		return false
	}
	root := strings.TrimSuffix(outerCgroup, "/init.scope")
	if root == "" || !strings.HasPrefix(peerCgroup, root+"/") {
		return false
	}
	for _, name := range []string{"user", "mnt", "pid", "cgroup"} {
		var outer, peer unix.Stat_t
		if unix.Stat(fmt.Sprintf("/proc/%d/ns/%s", outerPID, name), &outer) != nil ||
			unix.Stat(fmt.Sprintf("/proc/%d/ns/%s", peerPID, name), &peer) != nil ||
			outer.Dev != peer.Dev || outer.Ino != peer.Ino {
			return false
		}
	}
	return true
}

func cgroupPath(pid int) (string, error) {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", pid))
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "0::/") {
			return strings.TrimPrefix(line, "0::"), nil
		}
	}
	return "", fmt.Errorf("process %d lacks a unified cgroup", pid)
}
