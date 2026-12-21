package seccomp

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/opencontainers/runc/libcontainer/system"
	"golang.org/x/sys/unix"
)

type listenerIdentity struct {
	container string
	initPID   uint32
	initStart uint64
	pid       uint32
	start     uint64
}

type activationListener struct {
	fd   int
	name string
}

func systemdActivationListeners() ([]activationListener, error) {
	if os.Getenv("LISTEN_FDS") == "" {
		return nil, nil
	}
	pid, err := strconv.Atoi(os.Getenv("LISTEN_PID"))
	if err != nil || pid != os.Getpid() {
		return nil, fmt.Errorf("invalid systemd LISTEN_PID")
	}
	count, err := strconv.Atoi(os.Getenv("LISTEN_FDS"))
	names := strings.Split(os.Getenv("LISTEN_FDNAMES"), ":")
	if count == 0 && os.Getenv("LISTEN_FDNAMES") == "" {
		names = nil
	}
	if err != nil || count < 0 || count != len(names) {
		return nil, fmt.Errorf("invalid systemd activation descriptors")
	}
	listeners := make([]activationListener, 0, count)
	for n, name := range names {
		fd := n + 3
		unix.CloseOnExec(fd)
		if _, err := parseListenerIdentity(name); err != nil {
			return nil, err
		}
		target, err := os.Readlink(fmt.Sprintf("/proc/self/fd/%d", fd))
		if err != nil {
			return nil, fmt.Errorf("inspect systemd activation fd %d: %w", fd, err)
		}
		if target != "anon_inode:seccomp notify" {
			return nil, fmt.Errorf("systemd activation fd %d is not a seccomp listener: %q", fd, target)
		}
		listeners = append(listeners, activationListener{fd: fd, name: name})
	}
	return listeners, nil
}

// Copy every listener to the independent broker before removing any systemd
// copy. If the process exits partway through, the broker and/or systemd still
// owns each listener, so the next start can repeat the handoff.
func migrateSystemdListenersToBroker(path string, listeners []activationListener) error {
	if len(listeners) == 0 {
		return nil
	}
	store, err := newFDStore()
	if err != nil {
		return err
	}
	defer store.bus.Close()
	stored, err := store.entries()
	if err != nil {
		return err
	}
	for _, listener := range listeners {
		var stat unix.Stat_t
		if err := unix.Fstat(listener.fd, &stat); err != nil {
			return err
		}
		matched := false
		for _, entry := range stored {
			if entry.Name == listener.name && entry.Inode == stat.Ino &&
				entry.DevMajor == unix.Major(uint64(stat.Dev)) && entry.DevMinor == unix.Minor(uint64(stat.Dev)) {
				matched = true
				break
			}
		}
		if !matched {
			return fmt.Errorf("systemd FD Store does not contain activation listener %s", listener.name)
		}
	}
	client := NewBrokerClient(path)
	if _, err := client.List(); err != nil {
		return fmt.Errorf("FD broker unavailable for systemd listener migration: %w", err)
	}
	for _, listener := range listeners {
		if err := client.Add(listener.fd, listener.name); err != nil {
			return fmt.Errorf("copy listener %s to FD broker: %w", listener.name, err)
		}
	}
	for _, listener := range listeners {
		store.names[listener.fd] = listener.name
		if err := store.remove(listener.fd); err != nil {
			return fmt.Errorf("remove migrated listener %s from systemd: %w", listener.name, err)
		}
		if err := store.waitForEntry(listener.name, listener.fd, false); err != nil {
			return fmt.Errorf("confirm listener %s removed from systemd: %w", listener.name, err)
		}
	}
	return nil
}

func (i listenerIdentity) name() (string, error) {
	name := fmt.Sprintf("seccomp.%s.%d.%d.%d.%d", base64.RawURLEncoding.EncodeToString([]byte(i.container)), i.initPID, i.initStart, i.pid, i.start)
	if len(name) > 255 {
		return "", fmt.Errorf("container ID exceeds systemd FDNAME limit")
	}
	return name, nil
}

func parseListenerIdentity(name string) (listenerIdentity, error) {
	var i listenerIdentity
	parts := strings.Split(name, ".")
	if len(parts) != 6 || parts[0] != "seccomp" {
		return i, fmt.Errorf("invalid seccomp FDNAME %q", name)
	}
	id, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || len(id) == 0 {
		return i, fmt.Errorf("invalid FDNAME container")
	}
	i.container = string(id)
	values := make([]uint64, 4)
	for n := range values {
		bits := 64
		if n%2 == 0 {
			bits = 32
		}
		values[n], err = strconv.ParseUint(parts[n+2], 10, bits)
		if err != nil || (n < 2 && values[n] == 0) {
			return i, fmt.Errorf("invalid FDNAME process identity")
		}
	}
	if (values[2] == 0) != (values[3] == 0) {
		return i, fmt.Errorf("invalid FDNAME process identity")
	}
	i.initPID, i.initStart, i.pid, i.start = uint32(values[0]), values[1], uint32(values[2]), values[3]
	return i, nil
}

// EnableRecovery must run before Setup, before subprocesses could inherit the
// activation descriptors. RestoreSessions follows container-state restoration.
func (scs *SyscallMonitorService) EnableRecovery() error {
	activation, err := systemdActivationListeners()
	if err != nil {
		return err
	}
	if path := os.Getenv("SYSRUNC_FD_BROKER_SOCKET"); path != "" {
		if err := migrateSystemdListenersToBroker(path, activation); err != nil {
			return err
		}
		store, inherited, err := newBrokerStore(path)
		if err != nil {
			return err
		}
		for _, listener := range activation {
			unix.Close(listener.fd)
		}
		clearSystemdActivation()
		scs.brokerStore = store
		scs.inheritedListeners = inherited
		return nil
	}
	store, err := newFDStore()
	if err != nil {
		return err
	}
	for _, listener := range activation {
		scs.inheritedListeners = append(scs.inheritedListeners, listener.fd)
		store.names[listener.fd] = listener.name
	}
	clearSystemdActivation()
	scs.fdStore = store
	return nil
}

func clearSystemdActivation() {
	os.Unsetenv("LISTEN_PID")
	os.Unsetenv("LISTEN_FDS")
	os.Unsetenv("LISTEN_FDNAMES")
}

func (t *syscallTracer) retainListener(pid uint32, container string, fd int) error {
	cntr := t.service.css.ContainerLookupById(container)
	if cntr == nil || cntr.InitPid() == 0 {
		return fmt.Errorf("seccomp container %s is not registered", container)
	}
	initStat, err := system.Stat(int(cntr.InitPid()))
	if err != nil {
		return err
	}
	var start uint64
	if pid != 0 {
		stat, err := system.Stat(int(pid))
		if err != nil {
			return err
		}
		start = stat.StartTime
	}
	name, err := (listenerIdentity{container, cntr.InitPid(), initStat.StartTime, pid, start}).name()
	if err != nil {
		return err
	}
	if t.service.brokerStore != nil {
		return t.service.brokerStore.add(fd, name)
	}
	return t.service.fdStore.add(fd, name)
}

func (scs *SyscallMonitorService) RestoreSessions() error {
	if scs.fdStore == nil && scs.brokerStore == nil {
		return nil
	}
	for _, fd := range scs.inheritedListeners {
		name := scs.retainedListenerName(fd)
		identity, err := parseListenerIdentity(name)
		if err != nil {
			return err
		}
		target, err := os.Readlink(fmt.Sprintf("/proc/self/fd/%d", fd))
		if err != nil || target != "anon_inode:seccomp notify" {
			return fmt.Errorf("inherited fd %d is not a seccomp listener: %q", fd, target)
		}
		cntr := scs.css.ContainerLookupById(identity.container)
		if cntr == nil || cntr.InitPid() != identity.initPID {
			if err := scs.removeRetainedListener(fd); err != nil {
				return err
			}
			unix.Close(fd)
			continue
		}
		initStat, err := system.Stat(int(identity.initPID))
		if err != nil || initStat.StartTime != identity.initStart {
			return fmt.Errorf("container %s init identity changed", identity.container)
		}
		// With unused-filter notifications the original process may have exited
		// while descendants still use its filter. Do not discard their listener.
		if identity.pid != 0 {
			stat, err := system.Stat(int(identity.pid))
			gone := errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ESRCH)
			if err != nil && !gone {
				return err
			}
			if gone || stat.StartTime != identity.start {
				if !scs.tracer.seccompUnusedNotif {
					return fmt.Errorf("seccomp tracee %d exited without unused-filter support", identity.pid)
				}
				// The original pid no longer identifies this filter's users.
				identity.pid = 0
			}
		}
		pidfd := scs.tracer.seccompSessionPidfd(int32(identity.pid), identity.container, int32(fd))
		if !scs.tracer.seccompUnusedNotif && pidfd <= 0 {
			return fmt.Errorf("cannot restore seccomp listener %d without pidfd", fd)
		}
		session := seccompSession{identity.pid, int32(fd), int32(pidfd), identity.container}
		scs.tracer.seccompSessionAdd(session)
		go scs.tracer.pollSession(session)
	}
	scs.inheritedListeners = nil
	return nil
}

func (scs *SyscallMonitorService) retainsListeners() bool {
	return scs.fdStore != nil || scs.brokerStore != nil
}

func (scs *SyscallMonitorService) removeRetainedListener(fd int) error {
	if scs.brokerStore != nil {
		return scs.brokerStore.remove(fd)
	}
	if scs.fdStore != nil {
		return scs.fdStore.remove(fd)
	}
	return nil
}

func (scs *SyscallMonitorService) retainedListenerName(fd int) string {
	if scs.brokerStore != nil {
		return scs.brokerStore.name(fd)
	}
	if scs.fdStore != nil {
		scs.fdStore.mu.Lock()
		defer scs.fdStore.mu.Unlock()
		return scs.fdStore.names[fd]
	}
	return ""
}

func (scs *SyscallMonitorService) RecoveryListenerCount() int {
	return len(scs.inheritedListeners)
}

// Quiesce stops admission and drains every notification already received from
// the kernel before the caller checkpoints container state. Pending kernel
// notifications and their listener descriptors remain intact for the next FS.
func (scs *SyscallMonitorService) Quiesce() error {
	t := scs.tracer
	if t == nil {
		return nil
	}
	t.recoveryMu.Lock()
	t.quiescing = true
	var err error
	if t.srv != nil {
		err = t.srv.Close()
	}
	t.recoveryMu.Unlock()
	if err != nil {
		return err
	}
	t.seccompNotifSched.pending.Wait()
	return nil
}
