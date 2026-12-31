package lifecycle

import (
	"fmt"
	"syscall"

	"github.com/sirupsen/logrus"
	"github.com/w7panel/sysrunc/fs/internal/domain"
	"golang.org/x/sys/unix"
	grpcCodes "google.golang.org/grpc/codes"
	grpcStatus "google.golang.org/grpc/status"
)

// A pidfd pins the process identity even when the kernel later reuses its PID.
// The eventfd wakes the watcher when a runtime explicitly unregisters first.
type containerExitWatch struct {
	container domain.ContainerIface
	stopFD    int
}

// WatchContainerExit lets FS clean up containers launched by any OCI runtime,
// including runtimes that do not send Sysrunc's private delete callback. Call
// it after registration and after restoring a live container from a checkpoint.
func (ips *ipcService) WatchContainerExit(id string) error {
	source, ok := ips.css.(interface {
		DuplicateInitPidFd(string) (domain.ContainerIface, int, error)
	})
	if !ok {
		return fmt.Errorf("container state service cannot duplicate init pidfds")
	}
	cntr, pidfd, err := source.DuplicateInitPidFd(id)
	if err != nil {
		return err
	}
	stopFD, err := unix.Eventfd(0, unix.EFD_CLOEXEC|unix.EFD_NONBLOCK)
	if err != nil {
		unix.Close(pidfd)
		return fmt.Errorf("create exit watcher for %s: %w", id, err)
	}
	watch := &containerExitWatch{container: cntr, stopFD: stopFD}
	ips.watchMu.Lock()
	if ips.watches == nil {
		ips.watches = make(map[string]*containerExitWatch)
	}
	if existing := ips.watches[id]; existing != nil {
		if existing.container == cntr {
			ips.watchMu.Unlock()
			unix.Close(pidfd)
			unix.Close(stopFD)
			return nil
		}
		wakeExitWatcher(existing.stopFD)
	}
	ips.watches[id] = watch
	ips.watchMu.Unlock()
	go ips.monitorContainerExit(id, watch, pidfd)
	return nil
}

func wakeExitWatcher(fd int) {
	_, _ = unix.Write(fd, []byte{1, 0, 0, 0, 0, 0, 0, 0})
}

func (ips *ipcService) stopWatching(cntr domain.ContainerIface) {
	ips.watchMu.Lock()
	if watch := ips.watches[cntr.ID()]; watch != nil && watch.container == cntr {
		delete(ips.watches, cntr.ID())
		wakeExitWatcher(watch.stopFD)
	}
	ips.watchMu.Unlock()
}

func (ips *ipcService) monitorContainerExit(id string, watch *containerExitWatch, pidfd int) {
	defer func() {
		ips.watchMu.Lock()
		if ips.watches[id] == watch {
			delete(ips.watches, id)
		}
		ips.watchMu.Unlock()
		unix.Close(pidfd)
		unix.Close(watch.stopFD)
	}()
	fds := []unix.PollFd{{Fd: int32(pidfd), Events: unix.POLLIN}, {Fd: int32(watch.stopFD), Events: unix.POLLIN}}
	for {
		_, err := unix.Poll(fds, -1)
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			logrus.Errorf("Watch container %s exit: %v", id, err)
			return
		}
		if fds[1].Revents != 0 {
			return
		}
		if fds[0].Revents == 0 {
			continue
		}
		if fds[0].Revents&(unix.POLLIN|unix.POLLHUP) == 0 {
			logrus.Errorf("Watch container %s exit: unexpected pidfd poll event %#x", id, fds[0].Revents)
			return
		}
		for {
			err = ips.unregisterContainer(watch.container)
			if err == nil {
				return
			}
			if grpcStatus.Code(err) == grpcCodes.NotFound {
				current := ips.css.ContainerLookupById(id)
				if current != nil {
					// The ID belongs to a different container now.
					return
				}
				// Teardown may have succeeded before a checkpoint failed.
				// Retry the checkpoint even though the container is gone.
				err = ips.checkpointState()
				if err == nil {
					ips.stopWatching(watch.container)
					return
				}
			}
			logrus.Errorf("Clean up exited container %s: %v; retrying", id, err)
			retry := []unix.PollFd{{Fd: int32(watch.stopFD), Events: unix.POLLIN}}
			_, pollErr := unix.Poll(retry, 1000)
			if pollErr == syscall.EINTR {
				continue
			}
			if pollErr != nil {
				return
			}
			if retry[0].Revents != 0 {
				return
			}
		}
	}
}
