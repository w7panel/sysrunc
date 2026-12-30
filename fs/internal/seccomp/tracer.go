//
// Copyright 2019-2022 Nestybox, Inc.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//    https://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//

package seccomp

import (
	"C"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	libseccomp "github.com/seccomp/libseccomp-golang"
	"github.com/w7panel/sysrunc/fs/internal/domain"
	"github.com/w7panel/sysrunc/fs/internal/handler/implementations"
	"github.com/w7panel/sysrunc/fs/internal/memfs"
	"github.com/w7panel/sysrunc/pkg/formatter"
	unixIpc "github.com/w7panel/sysrunc/pkg/ipc/unix"
	linuxUtils "github.com/w7panel/sysrunc/pkg/linuxUtils"
	libpidfd "github.com/w7panel/sysrunc/pkg/pidfd"
	"golang.org/x/sys/unix"

	"github.com/sirupsen/logrus"
)

const seccompTracerSockAddr = "/run/sysrunc/sysfs-seccomp.sock"

// libseccomp req/resp aliases.
type sysRequest = libseccomp.ScmpNotifReq
type sysResponse = libseccomp.ScmpNotifResp

// Slice of supported syscalls to monitor.
var monitoredSyscalls = []string{
	"openat",
	"openat2",
	"statx",
	"getdents64",
	"mount",
	"umount2",
	"reboot",
	"swapon",
	"swapoff",
	"sysinfo",
	"chown",
	"fchown",
	"fchownat",
	"setxattr",
	"lsetxattr",
	"fsetxattr",
	"getxattr",
	"lgetxattr",
	"fgetxattr",
	"removexattr",
	"lremovexattr",
	"fremovexattr",
	"listxattr",
	"llistxattr",
	"flistxattr",
}

// Seccomp's syscall-monitoring/trapping service struct. External packages
// will solely rely on this struct for their syscall-monitoring demands.
type SyscallMonitorService struct {
	originAttribution bool
	uuidReader        interface {
		ReadUUID(context.Context, string) ([]byte, error)
	}
	diskstatsReader interface {
		ReadDiskstats(context.Context, string, uint32) ([]byte, error)
	}
	swapsReader interface {
		ReadSwaps(context.Context, string, uint32) ([]byte, error)
	}
	cpuinfoReader interface {
		ReadCPUInfo(context.Context, string, uint32) ([]byte, error)
	}
	meminfoReader interface {
		ReadMemInfo(context.Context, string, uint32) ([]byte, error)
	}
	sysinfoMemoryReader interface {
		ReadSysinfoMemory(context.Context, string, uint32) (implementations.SysinfoMemory, bool, error)
	}
	uptimeReader interface {
		ReadUptime(context.Context, string, uint32) ([]byte, error)
	}
	statReader interface {
		ReadStat(context.Context, string, uint32) ([]byte, error)
	}
	resourceReader interface {
		ReadResource(context.Context, string, uint32, string) ([]byte, error)
	}
	procHandlers           domain.HandlerServiceIface
	memfs                  memfs.Store
	fdStore                *fdStore
	brokerStore            *brokerStore
	inheritedListeners     []int
	nss                    domain.NSenterServiceIface        // for nsenter functionality requirements
	css                    domain.ContainerStateServiceIface // for container-state interactions
	prs                    domain.ProcessServiceIface        // for process class interactions
	mts                    domain.MountServiceIface          // for mount-services purposes
	allowImmutableRemounts bool                              // allow immutable mounts to be remounted
	allowImmutableUnmounts bool                              // allow immutable mounts to be unmounted
	closeSeccompOnContExit bool                              // close seccomp fds on container exit, not on process exit
	tracer                 *syscallTracer                    // pointer to actual syscall-tracer instance
}

// SetUUIDReader enables the proc worker fast path before containers register.
func (scs *SyscallMonitorService) SetUUIDReader(reader interface {
	ReadUUID(context.Context, string) ([]byte, error)
}) {
	scs.uuidReader = reader
}

// SetDiskstatsReader moves cgroup diskstats rendering to the proc worker.
func (scs *SyscallMonitorService) SetDiskstatsReader(reader interface {
	ReadDiskstats(context.Context, string, uint32) ([]byte, error)
}) {
	scs.diskstatsReader = reader
}

// SetSwapsReader moves cgroup swap rendering to the proc worker.
func (scs *SyscallMonitorService) SetSwapsReader(reader interface {
	ReadSwaps(context.Context, string, uint32) ([]byte, error)
}) {
	scs.swapsReader = reader
}

// SetCPUInfoReader moves cgroup CPU rendering to the proc worker.
func (scs *SyscallMonitorService) SetCPUInfoReader(reader interface {
	ReadCPUInfo(context.Context, string, uint32) ([]byte, error)
}) {
	scs.cpuinfoReader = reader
}

// SetMemInfoReader moves cgroup memory rendering to the proc worker.
func (scs *SyscallMonitorService) SetMemInfoReader(reader interface {
	ReadMemInfo(context.Context, string, uint32) ([]byte, error)
}) {
	scs.meminfoReader = reader
}

func (scs *SyscallMonitorService) SetSysinfoMemoryReader(reader interface {
	ReadSysinfoMemory(context.Context, string, uint32) (implementations.SysinfoMemory, bool, error)
}) {
	scs.sysinfoMemoryReader = reader
}

// SetUptimeReader moves container uptime rendering to the proc worker.
func (scs *SyscallMonitorService) SetUptimeReader(reader interface {
	ReadUptime(context.Context, string, uint32) ([]byte, error)
}) {
	scs.uptimeReader = reader
}

// SetStatReader moves cumulative CPU stat rendering to the proc worker.
func (scs *SyscallMonitorService) SetStatReader(reader interface {
	ReadStat(context.Context, string, uint32) ([]byte, error)
}) {
	scs.statReader = reader
}

func (scs *SyscallMonitorService) SetResourceReader(reader interface {
	ReadResource(context.Context, string, uint32, string) ([]byte, error)
}) {
	scs.resourceReader = reader
}

// SetProcHandlers lets read-only proc notifications use the same virtual
// resource handlers as FUSE without a round trip through the FUSE mount.
func (scs *SyscallMonitorService) SetProcHandlers(handlers domain.HandlerServiceIface) {
	scs.procHandlers = handlers
}

func NewSyscallMonitorService() *SyscallMonitorService {
	return &SyscallMonitorService{}
}

// EnableOriginAttribution opts into per-notification /proc inspection.
func (scs *SyscallMonitorService) EnableOriginAttribution() {
	scs.originAttribution = true
}

func (scs *SyscallMonitorService) NotificationMetrics() NotificationMetrics {
	if scs.tracer == nil || scs.tracer.seccompNotifSched == nil {
		return NotificationMetrics{}
	}
	metrics := scs.tracer.seccompNotifSched.Metrics()
	metrics.OriginEnabled = scs.originAttribution
	if metrics.OriginEnabled {
		for i := range metrics.OriginCounts {
			metrics.OriginCounts[i] = scs.tracer.originCounts[i].Load()
		}
	}
	return metrics
}

// PrepareProcSnapshots builds the common read-only proc backing files after a
// container has registered. Other passthrough paths are populated on first use.
func (scs *SyscallMonitorService) PrepareProcSnapshots(id string) {
	if scs.tracer == nil || scs.css == nil || scs.procHandlers == nil || scs.prs == nil {
		return
	}
	scs.memfs.Register(id)
	// These host UTS values never depend on the container. Keep their sealed
	// descriptors for the lifetime of this registration.
	for path := range procHostUTSFiles {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		fd, err := makeReadOnlyProcFD("sysrunc-"+filepath.Base(path), data)
		if err == nil {
			scs.memfs.Put(id, path, fd, 0, nil)
			unix.Close(fd)
		}
	}
	// Registration can finish before the runtime mounts sysruncfs into the
	// tracee's view. Warm in the background so registration stays nonblocking,
	// then retry briefly until that mount becomes visible.
	go scs.prewarmProcSnapshots(id)
}

func (scs *SyscallMonitorService) prewarmProcSnapshots(id string) {
	ready := make([]bool, len(prewarmProcSnapshots))
	lastErrors := make([]error, len(prewarmProcSnapshots))
	for attempt := 0; attempt < 100; attempt++ {
		cntr := scs.css.ContainerLookupById(id)
		if cntr == nil {
			return
		}
		if cntr.InitProc() != nil {
			allReady := true
			for i, path := range prewarmProcSnapshots {
				if ready[i] || procPathMasked(path, cntr.ProcMaskPaths()) {
					continue
				}
				data, err := scs.tracer.readProcPassthroughSnapshot(cntr.InitPid(), cntr, path)
				if err != nil {
					lastErrors[i] = err
					allReady = false
					continue
				}
				fd, err := makeReadOnlyProcFD("sysrunc-"+filepath.Base(path), data)
				if err != nil {
					lastErrors[i] = err
					allReady = false
					continue
				}
				stored := scs.memfs.Put(id, path, fd, procSnapshotLifetime, func() bool {
					return scs.css.ContainerLookupById(id) == cntr
				})
				unix.Close(fd)
				if !stored {
					return
				}
				ready[i] = true
				logrus.Infof("proc snapshot prewarmed for container %s: %s (attempt %d)", id, path, attempt+1)
			}
			if allReady {
				return
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	for i, path := range prewarmProcSnapshots {
		if !ready[i] {
			logrus.Warnf("proc snapshot prewarm skipped for container %s: %s: %v", id, path, lastErrors[i])
		}
	}
}

// DropProcSnapshots releases backing descriptors when a container exits, or
// disables the shortcut after its mount view may have changed.
func (scs *SyscallMonitorService) DropProcSnapshots(id string, disable bool) {
	scs.memfs.Remove(id, disable)
}

func (scs *SyscallMonitorService) InvalidateProcSnapshotPath(path string) {
	scs.memfs.Invalidate(path)
}

func (scs *SyscallMonitorService) Setup(
	nss domain.NSenterServiceIface,
	css domain.ContainerStateServiceIface,
	prs domain.ProcessServiceIface,
	mts domain.MountServiceIface,
	allowImmutableRemounts bool,
	allowImmutableUnmounts bool,
	seccompFdReleasePolicy string) {

	scs.nss = nss
	scs.css = css
	scs.prs = prs
	scs.mts = mts
	scs.allowImmutableRemounts = allowImmutableRemounts
	scs.allowImmutableUnmounts = allowImmutableUnmounts

	if seccompFdReleasePolicy == "cont-exit" {
		scs.closeSeccompOnContExit = true
	}

	// Allocate a new syscall-tracer.
	scs.tracer = newSyscallTracer(scs)

	// Initialize and launch the syscall-tracer.
	if err := scs.tracer.start(); err != nil {
		logrus.Fatalf("syscallMonitorService initialization error (%v). Exiting ...",
			err)
	}
}

type seccompArchSyscallPair struct {
	archId    libseccomp.ScmpArch
	syscallId libseccomp.ScmpSyscall
}

// SeccompSession holds state associated to every seccomp tracee session.
type seccompSession struct {
	pid    uint32 // pid of the tracee process
	fd     int32  // tracee's seccomp-fd to allow kernel interaction
	pidfd  int32  // fd associated to tracee's pid to influence poll() cycle
	cntrId string // container(id) on which each seccomp session lives
}

// Seccomp's syscall-monitor/tracer.
type syscallTracer struct {
	recoveryMu            sync.RWMutex
	quiescing             bool
	srv                   *unixIpc.Server                   // unix server listening to seccomp-notifs
	syscalls              map[seccompArchSyscallPair]string // hashmap of supported syscalls, indexed by seccomp architecture and syscall id
	memParser             memParser                         // memParser to utilize for tracee interactions
	seccompSessionCMap    map[string][]seccompSession       // tracks all seccomp sessions associated with a given container
	pidToContMap          map[uint32]string                 // maps pid -> container id
	seccompSessionMu      sync.RWMutex                      // seccomp session table lock
	seccompUnusedNotif    bool                              // seccomp-fd unused notification feature supported by kernel
	seccompNotifPidTrk    *seccompNotifPidTracker           // Ensures seccomp notifs for the same pid are processed sequentially (not in parallel).
	seccompNotifSched     *notifScheduler
	notificationsReceived atomic.Uint64
	originCounts          [notifyOriginCount]atomic.Uint64
	service               *SyscallMonitorService // backpointer to syscall-monitor service
}

func getSupportedCompatibleSyscalls(nativeArchId libseccomp.ScmpArch) map[libseccomp.ScmpArch][]string {
	switch nativeArchId {
	case libseccomp.ArchAMD64:
		return map[libseccomp.ScmpArch][]string{
			libseccomp.ArchAMD64: monitoredSyscalls,
			// TODO: Add x86 specific syscalls such as chown32
			libseccomp.ArchX86: monitoredSyscalls,
		}
	default:
		return map[libseccomp.ScmpArch][]string{
			nativeArchId: monitoredSyscalls,
		}
	}
}

// syscallTracer constructor.
func newSyscallTracer(sms *SyscallMonitorService) *syscallTracer {

	tracer := &syscallTracer{
		service:  sms,
		syscalls: make(map[seccompArchSyscallPair]string),
	}

	if sms.closeSeccompOnContExit {
		tracer.seccompSessionCMap = make(map[string][]seccompSession)
		tracer.pidToContMap = make(map[uint32]string)
	}

	// Populate hashmap of supported syscalls to monitor.
	nativeArchId, err := libseccomp.GetNativeArch()
	if err != nil {
		logrus.Warnf("Seccomp-tracer initialization error: Error obtaining native architecture")
		return nil
	}

	for archId, syscalls := range getSupportedCompatibleSyscalls(nativeArchId) {
		for _, syscall := range syscalls {
			syscallId, err := libseccomp.GetSyscallFromNameByArch(syscall, archId)
			if err != nil {
				logrus.Warnf("Seccomp-tracer initialization error: unknown syscall (%v, %v).",
					archId, syscall)
				return nil
			}
			tracer.syscalls[seccompArchSyscallPair{archId, syscallId}] = syscall
		}
	}

	// Elect the memParser to utilize based on the availability of process_vm_readv()
	// syscall.
	_, err = unix.ProcessVMReadv(int(1), nil, nil, 0)
	if err == syscall.ENOSYS {
		tracer.memParser = &memParserProcfs{}
		logrus.Info("Procfs memParser elected")
	} else {
		tracer.memParser = &memParserIOvec{}
		logrus.Info("IOvec memParser elected")
	}

	// Seccomp-fd's unused notification feature is provided by kernel starting with v5.8.
	cmp, err := linuxUtils.KernelCurrentVersionCmp(5, 8)
	if err != nil {
		logrus.Warnf("Seccomp-tracer initialization error: unable to parse kernel string (%v).",
			err)
		return nil
	}
	if cmp >= 0 {
		tracer.seccompUnusedNotif = true
	}

	tracer.seccompNotifPidTrk = newSeccompNotifPidTracker()
	tracer.seccompNotifSched = newNotifScheduler(maxSeccompNotifInFlight, tracer.seccompNotifPidTrk)

	return tracer
}

// Start syscall tracer.
func (t *syscallTracer) start() error {

	// Enforce proper support of seccomp-monitoring capabilities by the existing
	// kernel; bail otherwise.
	api, err := libseccomp.GetAPI()
	if err != nil {
		logrus.Errorf("Error while obtaining seccomp API level (%v).", err)
		return err
	} else if api < 5 {
		logrus.Errorf("Error: need seccomp API level >= 5; it's currently %d", api)
		return fmt.Errorf("Error: unsupported kernel")
	}

	// Launch a new server to listen to seccomp-tracer's socket. Incoming messages
	// will be handled through a separated / dedicated goroutine.
	srv, err := unixIpc.NewServer(seccompTracerSockAddr, t.connHandler)
	if err != nil {
		logrus.Errorf("Unable to initialize seccomp-tracer server")
		return err
	}
	t.srv = srv

	return nil
}

func (t *syscallTracer) seccompSessionAdd(s seccompSession) {

	t.seccompSessionMu.Lock()

	if t.service.closeSeccompOnContExit {

		// Return if seccomp session's pid is already registered.
		if _, ok := t.pidToContMap[s.pid]; s.pid != 0 && ok {
			t.seccompSessionMu.Unlock()
			return
		}

		// Collect seccomp fds associated with container so we can
		// release them together when the container dies.
		if s.pid != 0 {
			t.pidToContMap[s.pid] = s.cntrId
		}
		sessions, ok := t.seccompSessionCMap[s.cntrId]
		if ok {
			sessions = append(sessions, s)
			t.seccompSessionCMap[s.cntrId] = sessions
		} else {
			t.seccompSessionCMap[s.cntrId] = []seccompSession{s}
		}
	}

	t.seccompSessionMu.Unlock()

	logrus.Debugf("Created seccomp-tracee session for fd %d, pid %d, cntr-id %s",
		s.fd, s.pid, s.cntrId)
}

func (t *syscallTracer) seccompSessionDelete(s seccompSession) {
	var closeFds []int32

	t.seccompSessionMu.Lock()

	if t.service.closeSeccompOnContExit {
		var cntrInitPid uint32

		cntr := t.service.css.ContainerLookupById(s.cntrId)
		if cntr != nil {
			cntrInitPid = cntr.InitPid()
		}

		// If the container is no longer there, or the pid being deleted is the
		// container's init pid, we close all seccomp sessions for that container.
		if cntr == nil || s.pid == cntrInitPid {
			sessions := t.seccompSessionCMap[s.cntrId]
			for _, s := range sessions {
				closeFds = append(closeFds, s.fd)
			}
			delete(t.seccompSessionCMap, s.cntrId)
		}

		delete(t.pidToContMap, s.pid)

	} else {
		closeFds = []int32{s.fd}

		// pidfd = 0 implies we are not using pidfd to track the release of the seccomp-fd.
		if s.pidfd != 0 {
			closeFds = append(closeFds, s.pidfd)
		}
	}

	t.seccompSessionMu.Unlock()

	if len(closeFds) > 0 {
		for _, fd := range closeFds {
			if t.service.retainsListeners() {
				if err := t.service.removeRetainedListener(int(fd)); err != nil {
					logrus.Errorf("Remove retained seccomp listener: %v", err)
				}
			}
			// We are finally ready to close the seccomp-fd.
			if err := unix.Close(int(fd)); err != nil {
				logrus.Errorf("Failed to close seccomp fd %v for pid %d: %v",
					s.fd, s.pid, err)
			}
		}

		logrus.Debugf("Removed session for seccomp-tracee for pid %d, fd(s) %v",
			s.pid, closeFds)
	}
}

func (t *syscallTracer) seccompSessionPidfd(
	pid int32,
	cntrID string,
	fd int32) libpidfd.PidFd {

	var (
		pidfd libpidfd.PidFd
		err   error
	)

	// In scenarios lacking seccomp's unused-filter notifications, we rely on pidfd
	// constructs to help us identify the precise time at which we must stop polling
	// over seccomp-fds. Within these scenarios we handle the two following cases
	// separately attending to the value of the '--seccomp-fd-release' cli knob:
	//
	// 1) 'Cntr-Exit': In this scenario, all the seccomp sessions make use of the
	// same pidfd: the one associated with the container's initPid. By doing this
	// we ensure that all seccomp sessions are kept alive until the container's
	// initPid dies.
	//
	// 2) 'Proc-Exit' (default): In this case we want to associate the live-span of
	// the seccomp-fd polling session with the one of the user-process that exec()
	// into the container's namespaces (e.g., docker exec <cntr>). For this purpose
	// we obtain a pidfd associated to the user-process pid.
	if !t.seccompUnusedNotif {
		if t.service.closeSeccompOnContExit {
			cntr := t.service.css.ContainerLookupById(cntrID)
			if cntr == nil {
				logrus.Errorf("Unexpected error during cntr.Lookup(%s) execution on fd %d, pid %d",
					cntrID, fd, pid)
				return 0
			}
			pidfd = cntr.InitPidFd()

		} else if pid == 0 {
			// Some OCI runtimes report no PID for exec listeners. Keep the
			// listener until the container init exits on older kernels. Own a
			// duplicate: session deletion closes its pidfd.
			cntr := t.service.css.ContainerLookupById(cntrID)
			if cntr == nil {
				return 0
			}
			initPidfd := cntr.InitPidFd()
			if initPidfd <= 0 {
				logrus.Errorf("Container %s has no init pidfd for seccomp listener %d", cntrID, fd)
				return 0
			}
			dup, dupErr := unix.Dup(int(initPidfd))
			if dupErr != nil {
				logrus.Errorf("Cannot duplicate init pidfd for seccomp listener %d: %v", fd, dupErr)
				return 0
			}
			pidfd = libpidfd.PidFd(dup)
		} else {
			pidfd, err = libpidfd.Open(int(pid), 0)
			if err != nil {
				logrus.Errorf("Unexpected error during pidfd.Open() execution (%v) on fd %d, pid %d",
					err, fd, pid)
				return 0
			}
		}
	}

	return pidfd
}

// Tracer's connection-handler method. Executed within a dedicated goroutine (one
// per connection).
func (t *syscallTracer) connHandler(c *net.UnixConn) {
	defer c.Close()

	// Obtain seccomp-notification's file-descriptor and associated context.
	pid, cntrID, fd, legacy, err := receiveListener(c)
	if err != nil {
		return
	}
	// An OCI runtime sends the listener before its prestart hook. Let the
	// hook register the container before the listener is retained and polled.
	// The custom handoff already arrives after registration.
	if !legacy {
		deadline := time.Now().Add(45 * time.Second)
		for {
			cntr := t.service.css.ContainerLookupById(cntrID)
			if cntr != nil && cntr.IsRegistrationCompleted() {
				break
			}
			if time.Now().After(deadline) {
				logrus.Errorf("Timed out waiting for OCI container %s registration", cntrID)
				_ = unix.Close(int(fd))
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}

	t.recoveryMu.RLock()
	if t.quiescing {
		t.recoveryMu.RUnlock()
		unix.Close(int(fd))
		return
	}
	if t.service.retainsListeners() {
		if err := t.retainListener(uint32(pid), cntrID, int(fd)); err != nil {
			t.recoveryMu.RUnlock()
			logrus.Errorf("Cannot retain seccomp listener for %s: %v", cntrID, err)
			if removeErr := t.service.removeRetainedListener(int(fd)); removeErr != nil {
				logrus.Errorf("Remove uncertain seccomp listener: %v", removeErr)
			}
			unix.Close(int(fd))
			return
		}
	}

	// The custom Sysrunc protocol expects an acknowledgement; the OCI
	// ContainerProcessState protocol only sends the listener descriptor.
	if legacy {
		err = unixIpc.SendSeccompInitAckMsg(c)
	}
	if err != nil {
		t.recoveryMu.RUnlock()
		if t.service.retainsListeners() {
			if removeErr := t.service.removeRetainedListener(int(fd)); removeErr != nil {
				logrus.Errorf("Remove rejected seccomp listener: %v", removeErr)
			}
		}
		unix.Close(int(fd))
		return
	}

	// If needed, obtain pidfd associated to this seccomp-bfd session.
	pidfd := t.seccompSessionPidfd(pid, cntrID, fd)
	if !t.seccompUnusedNotif && pidfd <= 0 {
		t.recoveryMu.RUnlock()
		if t.service.retainsListeners() {
			if err := t.service.removeRetainedListener(int(fd)); err != nil {
				logrus.Errorf("Remove seccomp listener without pidfd: %v", err)
			}
		}
		unix.Close(int(fd))
		return
	}

	// Register the new seccomp-fd session.
	session := seccompSession{uint32(pid), fd, int32(pidfd), cntrID}
	t.seccompSessionAdd(session)
	t.recoveryMu.RUnlock()
	t.pollSession(session)
}

func (t *syscallTracer) pollSession(session seccompSession) {
	pid, cntrID, fd, pidfd := session.pid, session.cntrId, session.fd, session.pidfd
	for {
		var fds []unix.PollFd

		if t.seccompUnusedNotif {
			fds = []unix.PollFd{
				{int32(fd), unix.POLLIN, 0},
			}
		} else {
			fds = []unix.PollFd{
				{int32(fd), unix.POLLIN, 0},
				{int32(pidfd), unix.POLLIN, 0},
			}
		}

		// Poll the obtained seccomp-fd for incoming syscalls.
		_, err := unix.Poll(fds, -1)
		if err != nil {
			// As per signal(7), poll() syscall isn't restartable by kernel, so we must
			// manually handle its potential interruption.
			if err == syscall.EINTR {
				logrus.Debugf("EINTR error during Poll() execution (%v) on fd %d, pid %d, cntr %s",
					err, fd, pid, formatter.ContainerID{cntrID})
				continue
			}

			logrus.Debugf("Error during Poll() execution (%v) on fd %d, pid %d, cntr %s",
				err, fd, pid, formatter.ContainerID{cntrID})
			break
		}

		// As per pidfd_open(2), a pidfd becomes readable when its associated pid
		// terminates. Exit the polling loop when this occurs.
		if !t.seccompUnusedNotif && fds[1].Revents == unix.POLLIN {
			logrus.Debugf("POLLIN event received on pidfd %d, pid %d, cntr %s",
				pidfd, pid, formatter.ContainerID{cntrID})
			break
		}

		// seccomp_notify_poll() can report POLLERR when its notify lock is
		// interrupted; the listener is still valid in that case.
		if isTransientSeccompPollEvent(fds[0].Revents) {
			logrus.Debugf("Transient POLLERR on seccomp fd %d, pid %d, cntr %s",
				fd, pid, formatter.ContainerID{cntrID})
			time.Sleep(10 * time.Millisecond)
			continue
		}

		if fds[0].Revents&(unix.POLLHUP|unix.POLLNVAL) != 0 {
			logrus.Debugf("Terminal poll event %#x on seccomp fd %d, pid %d, cntr %s; closing listener",
				fds[0].Revents, fd, pid, formatter.ContainerID{cntrID})
			break
		}
		if fds[0].Revents&unix.POLLIN == 0 {
			logrus.Warnf("Unexpected poll event %#x on seccomp fd %d, pid %d, cntr %s; closing listener",
				fds[0].Revents, fd, pid, formatter.ContainerID{cntrID})
			break
		}

		// Retrieves seccomp-notification message. Notice that we will not 'break'
		// upon error detection as libseccomp/kernel could return non-fatal errors
		// (i.e., ENOENT) to alert of a problem with a specific notification.
		t.recoveryMu.RLock()
		if t.quiescing {
			t.recoveryMu.RUnlock()
			return
		}
		req, err := libseccomp.NotifReceive(libseccomp.ScmpFd(fd))
		if err != nil {
			t.recoveryMu.RUnlock()
		}
		if err != nil {
			if isStaleSeccompNotification(err) {
				logrus.Debugf("Ignoring stale seccomp notification on fd %d, pid %d, cntr %s: %v",
					fd, pid, formatter.ContainerID{cntrID}, err)
				continue
			}
			logrus.Infof("Unexpected error during NotifReceive() execution (%v) on fd %d, pid %d, cntr %s",
				err, fd, pid, formatter.ContainerID{cntrID})
			continue
		}

		// Process the incoming syscall and obtain response for seccomp-tracee.
		t.notificationsReceived.Add(1)
		t.seccompNotifSched.Schedule(req, fd, cntrID, t.process)
		t.recoveryMu.RUnlock()
	}

	t.seccompSessionDelete(session)

}

func isTransientSeccompPollEvent(events int16) bool {
	return events&unix.POLLERR != 0 && events&(unix.POLLIN|unix.POLLHUP|unix.POLLNVAL) == 0
}

func isStaleSeccompNotification(err error) bool {
	return errors.Is(err, syscall.ENOENT)
}
