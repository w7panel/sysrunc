package seccomp

import (
	"context"
	"fmt"
	"github.com/godbus/dbus/v5"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/w7panel/sysrunc/fs/domain"
	libpidfd "github.com/w7panel/sysrunc/libs/pidfd"
	"golang.org/x/sys/unix"
)

type execListenerContainer struct {
	domain.ContainerIface
	pid   uint32
	pidfd libpidfd.PidFd
}

func (c execListenerContainer) InitPid() uint32               { return c.pid }
func (c execListenerContainer) InitPidFd() libpidfd.PidFd     { return c.pidfd }
func (c execListenerContainer) IsRegistrationCompleted() bool { return true }
func (c execListenerContainer) ProcMaskPaths() []string       { return nil }

type execListenerCSS struct {
	domain.ContainerStateServiceIface
	container domain.ContainerIface
}

func (s execListenerCSS) ContainerLookupById(string) domain.ContainerIface { return s.container }

func TestListenerIdentityRoundTrip(t *testing.T) {
	want := listenerIdentity{"container:with/separators", 12, 34, 56, 78}
	name, err := want.name()
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(name, ":\n") {
		t.Fatal("unsafe systemd FDNAME")
	}
	got, err := parseListenerIdentity(name)
	if err != nil || got != want {
		t.Fatalf("identity: %#v, %v", got, err)
	}
	unknown := listenerIdentity{"container", 12, 34, 0, 0}
	unknownName, err := unknown.name()
	if err != nil {
		t.Fatal(err)
	}
	parsedUnknown, err := parseListenerIdentity(unknownName)
	if err != nil || parsedUnknown != unknown {
		t.Fatalf("unknown exec identity: %#v, %v", parsedUnknown, err)
	}
	for _, name := range []string{"stored", "seccomp.YQ.0.1.2.3", "seccomp.YQ.1.2.bad.3", "seccomp.YQ.1.2.0.3", "seccomp.YQ.1.2.3.0", "seccomp.YQ.1.2.3.4\nFDSTORE=1"} {
		if _, err := parseListenerIdentity(name); err == nil {
			t.Fatalf("accepted invalid name %q", name)
		}
	}
	if _, err := (listenerIdentity{container: strings.Repeat("x", 256)}).name(); err == nil {
		t.Fatal("accepted overlong FDNAME")
	}
}

func TestNotifyBarrierWaitsForManager(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notify")
	server, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	server.SetReadDeadline(time.Now().Add(2 * time.Second))
	receive := func() (string, []int) {
		t.Helper()
		data, control := make([]byte, 1024), make([]byte, unix.CmsgSpace(4))
		n, oob, _, _, err := server.ReadMsgUnix(data, control)
		if err != nil {
			t.Fatal(err)
		}
		messages, err := unix.ParseSocketControlMessage(control[:oob])
		if err != nil {
			t.Fatal(err)
		}
		var fds []int
		for _, message := range messages {
			got, err := unix.ParseUnixRights(&message)
			if err != nil {
				t.Fatal(err)
			}
			fds = append(fds, got...)
		}
		return string(data[:n]), fds
	}
	var pipe [2]int
	if err := unix.Pipe2(pipe[:], unix.O_CLOEXEC); err != nil {
		t.Fatal(err)
	}
	defer unix.Close(pipe[0])
	defer unix.Close(pipe[1])
	done := make(chan error, 1)
	go func() {
		err := notifyWithBarrier(path, "FDSTORE=1\nFDPOLL=0\nFDNAME=test", pipe[0])
		if err != nil {
			t.Log(err)
		}
		done <- err
	}()
	message, fds := receive()
	if message != "FDSTORE=1\nFDPOLL=0\nFDNAME=test" || len(fds) != 1 {
		t.Fatalf("store message %q, %v", message, fds)
	}
	defer unix.Close(fds[0])
	message, barrier := receive()
	if message != "BARRIER=1" || len(barrier) != 1 {
		t.Fatalf("barrier message %q, %v", message, barrier)
	}
	select {
	case err := <-done:
		t.Fatalf("returned before manager ack: %v", err)
	default:
	}
	unix.Close(barrier[0])
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

type storeTestUnit struct {
	dbus.BusObject
	entries []storedFD
}

func (u *storeTestUnit) CallWithContext(_ context.Context, _ string, _ dbus.Flags, _ ...interface{}) *dbus.Call {
	entries := make([][]interface{}, 0, len(u.entries))
	for _, e := range u.entries {
		entries = append(entries, []interface{}{e.Name, e.Mode, e.DevMajor, e.DevMinor, e.Inode, e.RdevMajor, e.RdevMinor, e.Path, e.Flags})
	}
	return &dbus.Call{Body: []interface{}{entries}}
}

func TestFDStoreRequiresActualRetention(t *testing.T) {
	for _, retained := range []bool{false, true} {
		t.Run(fmt.Sprint(retained), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "notify")
			server, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
			if err != nil {
				t.Fatal(err)
			}
			defer server.Close()
			server.SetReadDeadline(time.Now().Add(2 * time.Second))
			// The manager processes both datagrams and closes the barrier. This is
			// deliberately insufficient proof of successful storage (e.g. store full).
			done := make(chan error, 1)
			go func() {
				for i := 0; i < 2; i++ {
					data, oob := make([]byte, 1024), make([]byte, unix.CmsgSpace(4))
					_, n, _, _, err := server.ReadMsgUnix(data, oob)
					if err != nil {
						done <- err
						return
					}
					msgs, err := unix.ParseSocketControlMessage(oob[:n])
					if err != nil {
						done <- err
						return
					}
					for _, msg := range msgs {
						fds, err := unix.ParseUnixRights(&msg)
						if err != nil {
							done <- err
							return
						}
						for _, fd := range fds {
							unix.Close(fd)
						}
					}
				}
				done <- nil
			}()
			var pipe [2]int
			if err := unix.Pipe2(pipe[:], unix.O_CLOEXEC); err != nil {
				t.Fatal(err)
			}
			defer unix.Close(pipe[0])
			defer unix.Close(pipe[1])
			var stat unix.Stat_t
			if err := unix.Fstat(pipe[0], &stat); err != nil {
				t.Fatal(err)
			}
			unit := &storeTestUnit{}
			if retained {
				unit.entries = []storedFD{{Name: "listener", Inode: stat.Ino, DevMajor: unix.Major(uint64(stat.Dev)), DevMinor: unix.Minor(uint64(stat.Dev))}}
			}
			store := &fdStore{notify: path, unit: unit, names: make(map[int]string)}
			err = store.add(pipe[0], "listener")
			if (err == nil) != retained {
				t.Fatalf("retain=%v: %v", retained, err)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestOwnerlessListenersRemainTrackedByContainer(t *testing.T) {
	tracer := &syscallTracer{
		service:            &SyscallMonitorService{closeSeccompOnContExit: true},
		seccompSessionCMap: make(map[string][]seccompSession),
		pidToContMap:       make(map[uint32]string),
	}
	tracer.seccompSessionAdd(seccompSession{fd: 10, cntrId: "container"})
	tracer.seccompSessionAdd(seccompSession{fd: 11, cntrId: "container"})
	if len(tracer.seccompSessionCMap["container"]) != 2 || len(tracer.pidToContMap) != 0 {
		t.Fatal("orphaned filter users lost container-level cleanup tracking")
	}
}

func TestUnknownExecListenerUsesSeparateInitPidfd(t *testing.T) {
	missing := &syscallTracer{service: &SyscallMonitorService{css: execListenerCSS{container: execListenerContainer{pid: uint32(os.Getpid())}}}}
	if got := missing.seccompSessionPidfd(0, "container", 99); got != 0 {
		t.Fatalf("missing init pidfd produced %d", got)
	}
	fd, err := unix.PidfdOpen(os.Getpid(), 0)
	if err != nil {
		t.Skipf("pidfd unavailable: %v", err)
	}
	defer unix.Close(fd)
	css := execListenerCSS{container: execListenerContainer{pid: uint32(os.Getpid()), pidfd: libpidfd.PidFd(fd)}}
	tracer := &syscallTracer{service: &SyscallMonitorService{css: css}}
	got := tracer.seccompSessionPidfd(0, "container", 99)
	if got == 0 || int(got) == fd {
		t.Fatalf("unknown exec pidfd = %d, init pidfd = %d", got, fd)
	}
	unix.Close(int(got))
	if _, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); err != nil {
		t.Fatalf("closing exec pidfd closed init pidfd: %v", err)
	}
}

func TestUnknownExecListenerDoesNotCloseInitSessions(t *testing.T) {
	css := execListenerCSS{container: execListenerContainer{pid: 123}}
	tracer := &syscallTracer{
		service:            &SyscallMonitorService{css: css, closeSeccompOnContExit: true},
		seccompSessionCMap: make(map[string][]seccompSession),
		pidToContMap:       make(map[uint32]string),
	}
	tracer.seccompSessionAdd(seccompSession{pid: 123, fd: 10, cntrId: "container"})
	tracer.seccompSessionAdd(seccompSession{pid: 0, fd: 11, cntrId: "container"})
	tracer.seccompSessionDelete(seccompSession{pid: 0, fd: 11, cntrId: "container"})
	if len(tracer.seccompSessionCMap["container"]) != 2 {
		t.Fatal("unknown exec listener closed init sessions")
	}
}

func TestQuiesceDrainsReceivedNotifications(t *testing.T) {
	scheduler := newNotifScheduler(1, newSeccompNotifPidTracker())
	service := &SyscallMonitorService{tracer: &syscallTracer{seccompNotifSched: scheduler}}
	release := make(chan struct{})
	started := make(chan struct{})
	scheduler.Schedule(&sysRequest{Pid: 1}, 0, "container", func(*sysRequest, int32, string) { close(started); <-release })
	<-started
	done := make(chan error, 1)
	go func() { done <- service.Quiesce() }()
	select {
	case err := <-done:
		t.Fatalf("quiesce skipped pending work: %v", err)
	default:
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !service.tracer.quiescing {
		t.Fatal("quiesce did not close admission")
	}
}
