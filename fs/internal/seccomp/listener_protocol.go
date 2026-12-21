package seccomp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"

	"golang.org/x/sys/unix"
)

// receiveListener accepts both the original Sysrunc handoff and the OCI
// ContainerProcessState handoff used by unmodified OCI runtimes. The latter
// carries the container ID in state.id and does not expect an acknowledgement.
func receiveListener(conn *net.UnixConn) (int32, string, int32, bool, error) {
	data := make([]byte, 8192)
	oob := make([]byte, unix.CmsgSpace(4))
	n, oobn, flags, _, err := conn.ReadMsgUnix(data, oob)
	if err != nil {
		return 0, "", -1, false, err
	}
	if flags&(unix.MSG_TRUNC|unix.MSG_CTRUNC) != 0 {
		return 0, "", -1, false, fmt.Errorf("truncated seccomp listener handoff")
	}
	msgs, err := unix.ParseSocketControlMessage(oob[:oobn])
	if err != nil {
		return 0, "", -1, false, err
	}
	var fds []int
	for _, msg := range msgs {
		parsed, parseErr := unix.ParseUnixRights(&msg)
		if parseErr != nil {
			for _, fd := range fds {
				_ = unix.Close(fd)
			}
			return 0, "", -1, false, parseErr
		}
		fds = append(fds, parsed...)
	}
	if len(msgs) != 1 || len(fds) != 1 {
		for _, fd := range fds {
			_ = unix.Close(fd)
		}
		return 0, "", -1, false, fmt.Errorf("expected one seccomp listener fd, got %d", len(fds))
	}
	fd := fds[0]
	var handoff struct {
		Pid    int32    `json:"pid"`
		CntrID string   `json:"cntrId"`
		Fds    []string `json:"fds"`
		State  struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"state"`
	}
	if err := json.Unmarshal(bytes.TrimRight(data[:n], "\x00"), &handoff); err != nil {
		_ = unix.Close(fd)
		return 0, "", -1, false, err
	}
	if handoff.Pid < 0 || (handoff.Pid == 0 && (handoff.CntrID != "" || handoff.State.Status != "running")) {
		_ = unix.Close(fd)
		return 0, "", -1, false, fmt.Errorf("invalid seccomp listener pid")
	}
	if handoff.CntrID != "" && handoff.State.ID == "" {
		return handoff.Pid, handoff.CntrID, int32(fd), true, nil
	}
	if handoff.State.ID == "" || len(handoff.Fds) != 1 || handoff.Fds[0] != "seccompFd" {
		_ = unix.Close(fd)
		return 0, "", -1, false, fmt.Errorf("invalid OCI seccomp listener handoff")
	}
	return handoff.Pid, handoff.State.ID, int32(fd), false, nil
}
