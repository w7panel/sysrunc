package nsenter

import (
	"context"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

const requestTimeout = 30 * time.Second

// boundRequestPipe 对整个请求计时，包括 bootstrap。Shutdown 可以唤醒
// 阻塞的 Read、Write 和 Recvmsg；不能只限制通知调度队列的等待时间。
// 调用方必须先调用返回的 finish，再关闭 pipe，避免定时器操作复用后的 FD。
func boundRequestPipe(pipe *os.File, timeout time.Duration) (finish func() error) {
	fd := int(pipe.Fd())
	done := make(chan struct{})
	timer := time.AfterFunc(timeout, func() {
		_ = unix.Shutdown(fd, unix.SHUT_RDWR)
		close(done)
	})
	return func() error {
		if timer.Stop() {
			return nil
		}
		<-done
		return context.DeadlineExceeded
	}
}
