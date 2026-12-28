package state

import (
	"errors"

	"golang.org/x/sys/unix"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// 调用方持有容器表锁。只用登记时保留的 pidfd 判断退出，避免 PID 复用。
func (c *container) requireInitExited() error {
	if c.initPidFd == 0 {
		if !c.IsRegistrationCompleted() {
			// pidfd 创建失败时尚未创建 FUSE 会话，允许回收未完成的登记。
			return nil
		}
		return status.Errorf(codes.FailedPrecondition, "container %s has no init pidfd; preserve registration", c.id)
	}
	fds := []unix.PollFd{{Fd: int32(c.initPidFd), Events: unix.POLLIN}}
	for {
		_, err := unix.Poll(fds, 0)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil || fds[0].Revents&(unix.POLLERR|unix.POLLNVAL) != 0 {
			return status.Errorf(codes.Internal, "check container %s init pidfd: events=%#x error=%v", c.id, fds[0].Revents, err)
		}
		if fds[0].Revents&(unix.POLLIN|unix.POLLHUP) != 0 {
			return nil
		}
		return status.Errorf(codes.FailedPrecondition, "container %s init is still alive; preserve registration until exit", c.id)
	}
}
