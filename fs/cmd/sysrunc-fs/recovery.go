package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	systemd "github.com/coreos/go-systemd/daemon"
	"github.com/moby/sys/mountinfo"
	"github.com/sirupsen/logrus"
	"github.com/w7panel/sysrunc/fs/internal/domain"
	"github.com/w7panel/sysrunc/fs/internal/fuse"
	"github.com/w7panel/sysrunc/fs/internal/handler/implementations"
	"github.com/w7panel/sysrunc/fs/internal/recovery"
	"github.com/w7panel/sysrunc/fs/internal/seccomp"
	"github.com/w7panel/sysrunc/fs/internal/state"
	"github.com/w7panel/sysrunc/fs/internal/worker"
	libutils "github.com/w7panel/sysrunc/pkg/utils"
	"golang.org/x/sys/unix"
)

// The CKM Server rootfs can be fuse-overlayfs. Replacing a checkpoint file
// inherited from its lower layer by rename returns ENOTDIR there. Keep the
// live checkpoint on the container's tmpfs, which also survives an FS process
// crash, and read the old location once when upgrading a live session.
const fsRestartFile = "/dev/shm/sysrunc/fs-restart.json"
const legacyFSRestartFile = "/run/sysrunc/fs-restart.json"
const recoveryMetricsSocket = "/run/sysrunc/recovery-metrics.sock"
const recoveryMetricsTextfile = "/run/sysrunc-metrics/sysrunc-fs.prom"

func readFSRestart(primary, legacy string, brokerRecovery bool) (*state.RestartState, error) {
	read := func(path string) (*state.RestartState, error) {
		if brokerRecovery {
			return state.ReadRestartForBroker(path)
		}
		return state.ReadRestart(path)
	}
	saved, err := read(primary)
	if err != nil || saved != nil {
		return saved, err
	}
	return read(legacy)
}

type recoveryRunner struct {
	viewOnly     bool
	workers      *worker.Supervisor
	notifMetrics func() seccomp.NotificationMetrics
	events       interface {
		Read() (recovery.Fault, error)
		Close() error
	}
	css                                             domain.ContainerStateServiceIface
	root                                            string
	recordsMu                                       sync.RWMutex
	records                                         map[uint32][]state.RestartContainer
	restored                                        []state.RestartContainer
	repairMu                                        sync.RWMutex
	containerRepair                                 sync.Map
	pendingMu                                       sync.Mutex
	silentMu                                        sync.Mutex
	statsMu                                         sync.Mutex
	repaired                                        sync.Map
	silentDone                                      map[string]map[uint64]bool
	pendingMounts                                   map[string][]string
	attempts, succeeded, failed, stale, skipped     uint64
	stopped                                         uint64
	faultEvents, frequentFaults, droppedFaultEvents uint64
	duration                                        time.Duration
	durationCount                                   uint64
	durationBuckets                                 [len(recoveryDurationBounds)]uint64
	fallbackScanDuration                            time.Duration
	fallbackScanCount                               uint64
	fallbackScanCandidates                          int
	faultCounts                                     map[faultProcess]int
}

type faultProcess struct {
	pid       uint32
	namespace uint64
	device    uint32
}

type faultMount struct {
	namespace uint64
	device    uint32
}

type idleRecoveryEvents struct {
	done chan struct{}
	once sync.Once
}

func (e *idleRecoveryEvents) Read() (recovery.Fault, error) {
	<-e.done
	return recovery.Fault{}, io.EOF
}

func (e *idleRecoveryEvents) Close() error {
	e.once.Do(func() { close(e.done) })
	return nil
}

const frequentFaultThreshold = 5

var recoveryDurationBounds = [...]time.Duration{
	10 * time.Millisecond, 50 * time.Millisecond, 100 * time.Millisecond,
	250 * time.Millisecond, 500 * time.Millisecond, time.Second, 5 * time.Second,
}

func (r *recoveryRunner) observeDuration(elapsed time.Duration) {
	r.statsMu.Lock()
	defer r.statsMu.Unlock()
	r.duration += elapsed
	r.durationCount++
	for i, bound := range recoveryDurationBounds {
		if elapsed <= bound {
			r.durationBuckets[i]++
		}
	}
}

type repairResult int

const (
	repairFailed repairResult = iota
	repairUnchanged
	repairReplaced
	repairUnsupported
	repairProgress
)

const maxNestedRepairPasses = 16

func (r *recoveryRunner) repairNested(ctx context.Context, pid uint32, c state.RestartContainer, devices []uint32) repairResult {
	for range maxNestedRepairPasses {
		result := r.repair(ctx, pid, c, devices)
		if result != repairProgress {
			return result
		}
	}
	return repairFailed
}

func repairTargetExited(pid uint32, err error) bool {
	if !errors.Is(err, os.ErrNotExist) {
		return false
	}
	_, probeErr := state.ProcessStartTime(pid)
	return errors.Is(probeErr, os.ErrNotExist)
}

func prepareRecovery(css domain.ContainerStateServiceIface, fss *fuse.FuseServerService, root string, listenerCount int, mode ...bool) (*recoveryRunner, error) {
	viewOnly := len(mode) > 0 && mode[0]
	brokerRecovery := os.Getenv("SYSRUNC_FD_BROKER_SOCKET") != "" || viewOnly
	saved, err := readFSRestart(fsRestartFile, legacyFSRestartFile, brokerRecovery)
	if err != nil {
		return nil, err
	}
	if saved != nil && saved.ViewOnly != viewOnly {
		live, err := hasLiveCheckpointContainers(saved)
		if err != nil {
			return nil, err
		}
		if live || listenerCount != 0 {
			return nil, fmt.Errorf("FS checkpoint mode differs from daemon mode; preserve existing sessions")
		}
		// 模式升级只允许发生在旧会话全部退出之后；未知挂载仍由后续扫描拒绝。
		saved = nil
	}
	if saved != nil && brokerRecovery {
		boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
		if err != nil {
			return nil, err
		}
		discard, err := discardStaleBrokerCheckpoint(saved, string(bytes.TrimSpace(boot)), listenerCount)
		if err != nil {
			return nil, err
		}
		if discard {
			logrus.Info("discarding FS checkpoint from a previous K3s boot namespace")
			saved = nil
		}
	}
	if saved != nil && !saved.Clean {
		live, err := hasLiveCheckpointContainers(saved)
		if err != nil {
			return nil, err
		}
		if !live {
			// A CKM Server recreation gives the new K3s process a fresh PID
			// and mount namespace. Its old /run checkpoint may persist, but
			// none of its container sessions can be adopted here.
			logrus.Info("discarding FS checkpoint from a previous K3s PID namespace")
			saved = nil
		} else if listenerCount == 0 && !viewOnly {
			return nil, fmt.Errorf("FS crash checkpoint has containers but the FD broker retained no listeners")
		}
		if saved != nil {
			if err := detachCrashedHostMounts(root, saved); err != nil {
				return nil, err
			}
		}
	}
	if saved == nil {
		entries, err := os.ReadDir(root)
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		for _, entry := range entries {
			// A host reboot leaves empty mountpoint directories but no /run
			// checkpoint. Remove only empty directories; mounts fail EBUSY
			// and populated paths are preserved for manual recovery.
			if !entry.IsDir() {
				return nil, fmt.Errorf("unexpected FUSE root entry %s", entry.Name())
			}
			if err := os.Remove(filepath.Join(root, entry.Name())); err != nil {
				return nil, fmt.Errorf("cannot adopt existing FUSE mounts without a checkpoint: %w", err)
			}
		}
	}
	r := &recoveryRunner{viewOnly: viewOnly, css: css, root: root, records: make(map[uint32][]state.RestartContainer), faultCounts: make(map[faultProcess]int)}
	var devices []uint32
	if saved != nil {
		r.restored = append([]state.RestartContainer(nil), saved.Containers...)
		for _, c := range saved.Containers {
			for _, dev := range c.Devices {
				if len(r.records[dev]) == 0 {
					devices = append(devices, dev)
				}
				r.records[dev] = append(r.records[dev], c)
			}
		}
	}
	r.events, err = recovery.NewEvents(devices)
	if err != nil {
		if !brokerRecovery {
			return nil, err
		}
		// L1 user namespaces may not permit BPF attachment. The startup
		// namespace scan still repairs disconnected mounts without events.
		logrus.WithError(err).Warn("FUSE fault events unavailable; using one-time startup namespace scan")
		r.events = &idleRecoveryEvents{done: make(chan struct{})}
	}
	if saved != nil {
		saved.Clean = false
		if err = state.WriteRestart(fsRestartFile, saved); err == nil {
			err = state.RestoreRestart(css, saved)
		}
	} else {
		err = state.SaveRestartWithMode(css, fss.StateContainer, fsRestartFile, root, false, viewOnly)
	}
	if err != nil {
		r.events.Close()
		return nil, err
	}
	return r, nil
}

func discardStaleBrokerCheckpoint(saved *state.RestartState, bootID string, listenerCount int) (bool, error) {
	if saved.BootID == bootID {
		return false, nil
	}
	live, err := hasLiveCheckpointContainers(saved)
	if err != nil {
		return false, err
	}
	if live || listenerCount != 0 {
		return false, fmt.Errorf("FS checkpoint has a different boot ID with live processes or retained listeners")
	}
	return true, nil
}

func hasLiveCheckpointContainers(saved *state.RestartState) (bool, error) {
	for _, container := range saved.Containers {
		start, err := state.ProcessStartTime(container.PID)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return false, err
		}
		if start == container.StartTime {
			return true, nil
		}
	}
	return false, nil
}

// An FS SIGKILL disconnects the manager-owned host FUSE connections. Remove
// only mounts whose exact path and device are recorded in the same-boot
// checkpoint; the container namespace copies are repaired after restoration.
func detachCrashedHostMounts(root string, saved *state.RestartState) error {
	mounts, err := mountinfo.GetMounts(nil)
	if err != nil {
		return err
	}
	byPath := make(map[string][]*mountinfo.Info)
	for _, mount := range mounts {
		byPath[mount.Mountpoint] = append(byPath[mount.Mountpoint], mount)
	}
	knownPaths := make(map[string]bool, len(saved.Containers))
	for _, container := range saved.Containers {
		path := filepath.Join(root, container.ID)
		knownPaths[path] = true
		for _, mount := range byPath[path] {
			device := uint32(mount.Major)<<20 | uint32(mount.Minor)
			known := false
			for _, expected := range container.Devices {
				known = known || expected == device
			}
			if mount.FSType != "fuse" || mount.Source != "sysruncfs" || !known {
				return fmt.Errorf("refusing to detach unrecognized mount at %s", path)
			}
		}
	}
	entries, err := os.ReadDir(root)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, entry := range entries {
		path := filepath.Join(root, entry.Name())
		if knownPaths[path] {
			continue
		}
		if len(byPath[path]) > 0 {
			return fmt.Errorf("uncheckpointed FUSE mount at %s", path)
		}
		if !entry.IsDir() {
			return fmt.Errorf("uncheckpointed nonempty FUSE path at %s", path)
		}
		contents, err := os.ReadDir(path)
		if err != nil || len(contents) != 0 {
			return fmt.Errorf("uncheckpointed nonempty FUSE path at %s: %v", path, err)
		}
	}
	// Keep all known mounts intact until every checkpoint and unknown path has
	// passed validation. A stale uncheckpointed mount must not cause a partial
	// detach before startup refuses recovery.
	for _, entry := range entries {
		path := filepath.Join(root, entry.Name())
		if knownPaths[path] {
			continue
		}
		if err := os.Remove(path); err != nil {
			return fmt.Errorf("remove uncheckpointed empty FUSE path %s: %w", path, err)
		}
	}
	for _, container := range saved.Containers {
		path := filepath.Join(root, container.ID)
		for range byPath[path] {
			if err := unix.Unmount(path, unix.MNT_DETACH); err != nil {
				return fmt.Errorf("detach crashed FUSE host mount %s: %w", path, err)
			}
		}
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove crashed FUSE mountpoint %s: %w", path, err)
		}
	}
	return nil
}

func (r *recoveryRunner) repair(ctx context.Context, pid uint32, c state.RestartContainer, deviceNums []uint32) repairResult {
	// A checkpoint or shutdown must see a stable mount tree, but unrelated
	// containers can repair their independent mount namespaces concurrently.
	r.repairMu.RLock()
	defer r.repairMu.RUnlock()
	lock, _ := r.containerRepair.LoadOrStore(c.ID, &sync.Mutex{})
	containerLock := lock.(*sync.Mutex)
	containerLock.Lock()
	defer containerLock.Unlock()
	current := r.css.ContainerLookupById(c.ID)
	if ctx.Err() != nil || current == nil || current.InitPid() != c.PID {
		return repairFailed
	}
	start, err := state.ProcessStartTime(c.PID)
	if err != nil || start != c.StartTime {
		return repairFailed
	}
	devices := make([]recovery.Device, 0, len(deviceNums))
	for _, dev := range deviceNums {
		devices = append(devices, recovery.Device{Major: dev >> 20, Minor: dev & ((1 << 20) - 1)})
	}
	r.statsMu.Lock()
	r.attempts++
	r.statsMu.Unlock()
	started := time.Now()
	defer func() { r.observeDuration(time.Since(started)) }()
	targetNS, targetErr := os.Stat(fmt.Sprintf("/proc/%d/ns/mnt", pid))
	outerNS, outerErr := os.Stat(fmt.Sprintf("/proc/%d/ns/mnt", c.PID))
	sameNamespace := targetErr == nil && outerErr == nil && os.SameFile(targetNS, outerNS)
	var paths []string
	if r.workers != nil {
		request := worker.RepairRequest{PID: int(pid), Root: r.root, ContainerID: c.ID}
		for _, d := range devices {
			request.Devices = append(request.Devices, worker.Device{Major: d.Major, Minor: d.Minor})
		}
		paths, err = r.workers.Repair(ctx, request)
	} else {
		paths, err = recovery.RepairMounts(ctx, int(pid), r.root, c.ID, devices)
	}
	if sameNamespace {
		if refreshErr := r.refreshMountPolicy(c.ID, paths, func(id string, paths []string) error {
			return state.RefreshRecoveredMounts(r.css, id, paths)
		}); refreshErr != nil {
			err = errors.Join(err, fmt.Errorf("refresh mount policy: %w", refreshErr))
		}
	}
	if err != nil {
		if errors.Is(err, worker.ErrTaskStopped) {
			r.statsMu.Lock()
			r.stopped++
			r.statsMu.Unlock()
			logrus.WithField("container", c.ID).WithField("pid", pid).Info("FUSE repair target stopped during recovery")
			return repairFailed
		}
		if errors.Is(err, syscall.ESRCH) || repairTargetExited(pid, err) {
			r.statsMu.Lock()
			r.stale++
			r.statsMu.Unlock()
			return repairFailed
		}
		if errors.Is(err, recovery.ErrUnsupportedPropagation) {
			r.statsMu.Lock()
			r.skipped++
			r.statsMu.Unlock()
			if len(paths) > 0 {
				logrus.WithField("container", c.ID).WithField("pid", pid).WithField("paths", len(paths)).Info("partial FUSE recovery; retrying parent mounts")
				return repairProgress
			}
			logrus.WithError(err).WithField("container", c.ID).WithField("pid", pid).Warn("FUSE recovery skipped unsupported namespace")
			return repairUnsupported
		}
		r.statsMu.Lock()
		r.failed++
		r.statsMu.Unlock()
		logrus.WithError(err).WithField("container", c.ID).WithField("pid", pid).WithField("duration_ms", time.Since(started).Milliseconds()).Error("FUSE recovery incomplete")
		return repairFailed
	} else if len(paths) > 0 {
		r.statsMu.Lock()
		r.succeeded++
		r.statsMu.Unlock()
		logrus.WithField("container", c.ID).WithField("pid", pid).WithField("duration_ms", time.Since(started).Milliseconds()).Info("FUSE mounts recovered; reopen stale descriptors")
		return repairReplaced
	} else {
		r.statsMu.Lock()
		r.stale++
		r.statsMu.Unlock()
		return repairUnchanged
	}
}

// Keep replaced paths until the policy parser accepts them: a later mount
// scan cannot rediscover a path whose disconnected mount was already replaced.
func (r *recoveryRunner) refreshMountPolicy(id string, paths []string, refresh func(string, []string) error) error {
	r.pendingMu.Lock()
	pending := append(r.pendingMounts[id], paths...)
	r.pendingMu.Unlock()
	if len(pending) == 0 {
		return nil
	}
	err := refresh(id, pending)
	r.pendingMu.Lock()
	defer r.pendingMu.Unlock()
	if err != nil {
		if r.pendingMounts == nil {
			r.pendingMounts = make(map[string][]string)
		}
		r.pendingMounts[id] = pending
		return err
	}
	delete(r.pendingMounts, id)
	return nil
}

func (r *recoveryRunner) checkpointContainers() []state.RestartContainer {
	r.recordsMu.RLock()
	defer r.recordsMu.RUnlock()
	seen := make(map[string]bool)
	var containers []state.RestartContainer
	for _, owners := range r.records {
		for _, c := range owners {
			if !seen[c.ID] {
				seen[c.ID] = true
				containers = append(containers, c)
			}
		}
	}
	return containers
}

func (r *recoveryRunner) forgetRecords(dead map[string]bool) {
	if len(dead) == 0 {
		return
	}
	r.recordsMu.Lock()
	for dev, owners := range r.records {
		kept := owners[:0]
		for _, c := range owners {
			if !dead[c.ID] {
				kept = append(kept, c)
			}
		}
		if len(kept) == 0 {
			delete(r.records, dev)
		} else {
			r.records[dev] = kept
		}
	}
	r.recordsMu.Unlock()
	r.silentMu.Lock()
	defer r.silentMu.Unlock()
	for id := range dead {
		delete(r.silentDone, id)
	}
}

func (r *recoveryRunner) pruneSilentNamespaces(id string, namespaces map[uint64]uint32) {
	r.silentMu.Lock()
	defer r.silentMu.Unlock()
	for namespace := range r.silentDone[id] {
		if _, alive := namespaces[namespace]; !alive {
			delete(r.silentDone[id], namespace)
		}
	}
	if len(r.silentDone[id]) == 0 {
		delete(r.silentDone, id)
	}
}

func (r *recoveryRunner) pruneRepaired(active map[faultMount]bool, complete bool) {
	if !complete {
		return
	}
	r.repaired.Range(func(key, _ interface{}) bool {
		if !active[key.(faultMount)] {
			r.repaired.Delete(key)
		}
		return true
	})
}

func (r *recoveryRunner) recordOwners(device uint32) []state.RestartContainer {
	r.recordsMu.RLock()
	defer r.recordsMu.RUnlock()
	return append([]state.RestartContainer(nil), r.records[device]...)
}

func (r *recoveryRunner) run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// Inspect checkpointed containers and their cgroups once after startup.
	fallbackDone := make(chan struct{})
	go func() {
		defer close(fallbackDone)
		first := time.NewTimer(time.Second)
		defer first.Stop()
		select {
		case <-ctx.Done():
			return
		case <-first.C:
		}
		scanStarted := time.Now()
		r.statsMu.Lock()
		r.faultCounts = make(map[faultProcess]int)
		r.statsMu.Unlock()
		dead := make(map[string]bool)
		active := make(map[faultMount]bool)
		complete := true
		candidates := 0
		var live []state.RestartContainer
		for _, c := range r.checkpointContainers() {
			start, err := state.ProcessStartTime(c.PID)
			if r.css.ContainerLookupById(c.ID) == nil || err != nil || start != c.StartTime {
				dead[c.ID] = true
				continue
			}
			candidates++
			live = append(live, c)
		}
		type scanResult struct {
			container  state.RestartContainer
			namespaces map[uint64]uint32
			err        error
		}
		results := make(chan scanResult, len(live))
		jobs := make(chan state.RestartContainer)
		var scanWorkers sync.WaitGroup
		for i := 0; i < min(4, len(live)); i++ {
			scanWorkers.Add(1)
			go func() {
				defer scanWorkers.Done()
				for c := range jobs {
					// Repair the application's namespace first; service mount
					// namespaces are discovered and repaired afterward.
					r.repairNested(ctx, c.PID, c, c.Devices)
					namespaces, err := r.repairSilentNamespaces(ctx, c)
					results <- scanResult{c, namespaces, err}
				}
			}()
		}
		for _, c := range live {
			jobs <- c
		}
		close(jobs)
		scanWorkers.Wait()
		close(results)
		for result := range results {
			if result.err != nil {
				complete = false
				continue
			}
			for namespace := range result.namespaces {
				for _, device := range result.container.Devices {
					active[faultMount{namespace, device}] = true
				}
			}
		}
		r.forgetRecords(dead)
		r.pruneRepaired(active, complete)
		r.statsMu.Lock()
		r.fallbackScanDuration += time.Since(scanStarted)
		r.fallbackScanCount++
		r.fallbackScanCandidates = candidates
		logrus.WithFields(logrus.Fields{"attempts": r.attempts, "successes": r.succeeded, "failures": r.failed, "old_fd_events": r.stale, "unsupported": r.skipped, "stopped_tasks": r.stopped, "scan_candidates": candidates, "scan_duration_ms": time.Since(scanStarted).Milliseconds()}).Info("FUSE recovery counters")
		r.statsMu.Unlock()
	}()
	err := r.runEvents(ctx, r.handleFault)
	cancel()
	<-fallbackDone
	return err
}

// runEvents reads kernel faults while one worker performs mount repairs.
// Duplicate faults share one pending repair. A full queue applies backpressure
// instead of discarding a fault after the one-time startup scan.
func (r *recoveryRunner) runEvents(ctx context.Context, handle func(context.Context, recovery.Fault)) error {
	ctx, cancel := context.WithCancel(ctx)
	eventsClosed := make(chan struct{})
	go func() {
		<-ctx.Done()
		r.events.Close()
		close(eventsClosed)
	}()
	queue := make(chan recovery.Fault, 256)
	pending := make(map[faultMount]bool)
	var pendingMu sync.Mutex
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		for {
			select {
			case <-ctx.Done():
				return
			case fault := <-queue:
				if ctx.Err() != nil {
					return
				}
				handle(ctx, fault)
				pendingMu.Lock()
				delete(pending, faultMount{fault.Namespace, fault.Device})
				pendingMu.Unlock()
			}
		}
	}()
	defer func() { cancel(); <-workerDone; <-eventsClosed }()
	for {
		fault, err := r.events.Read()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("FUSE fault event stream stopped: %w", err)
		}
		r.statsMu.Lock()
		r.faultEvents++
		process := faultProcess{fault.PID, fault.Namespace, fault.Device}
		r.faultCounts[process]++
		frequent := r.faultCounts[process] == frequentFaultThreshold
		if frequent {
			r.frequentFaults++
		}
		r.statsMu.Unlock()
		if frequent {
			logrus.WithFields(logrus.Fields{"pid": fault.PID, "namespace": fault.Namespace, "device": fault.Device}).Warn("frequent stale FUSE reads; process must reopen old descriptors")
		}
		key := faultMount{fault.Namespace, fault.Device}
		if _, done := r.repaired.Load(key); done {
			continue
		}
		pendingMu.Lock()
		if !pending[key] {
			pending[key] = true
			pendingMu.Unlock()
			select {
			case queue <- fault:
			case <-ctx.Done():
				pendingMu.Lock()
				delete(pending, key)
				pendingMu.Unlock()
				return nil
			}
		} else {
			pendingMu.Unlock()
		}
	}
}

func (r *recoveryRunner) handleFault(ctx context.Context, fault recovery.Fault) {
	key := faultMount{fault.Namespace, fault.Device}
	if _, done := r.repaired.Load(key); done {
		return
	}
	owners := r.recordOwners(fault.Device)
	for _, c := range owners {
		pid, err := recoveryPID(ctx, fault, c)
		if err != nil {
			continue
		}
		// The helper pins and revalidates the namespace and mounts before mutation.
		result := r.repairNested(ctx, pid, c, c.Devices)
		if result == repairReplaced || result == repairUnchanged && len(owners) == 1 {
			r.repaired.Store(key, struct{}{})
			break
		}
	}
}

func (r *recoveryRunner) repairSilentNamespaces(ctx context.Context, c state.RestartContainer) (map[uint64]uint32, error) {
	root, err := containerCgroupRoot(c.PID)
	if err != nil {
		return nil, err
	}
	namespaces, err := findContainerNamespaces(ctx, root)
	if err != nil {
		logrus.WithError(err).WithField("container", c.ID).Warn("FUSE namespace fallback scan failed")
		return nil, err
	}
	var outer unix.Stat_t
	if err := unix.Stat(fmt.Sprintf("/proc/%d/ns/mnt", c.PID), &outer); err != nil {
		return nil, err
	}
	namespaces[outer.Ino] = c.PID
	r.pruneSilentNamespaces(c.ID, namespaces)
	for namespace, pid := range namespaces {
		if namespace != outer.Ino {
			r.silentMu.Lock()
			done := r.silentDone[c.ID][namespace]
			r.silentMu.Unlock()
			if done {
				continue
			}
			if r.repairNested(ctx, pid, c, c.Devices) != repairFailed {
				r.silentMu.Lock()
				if r.silentDone == nil {
					r.silentDone = make(map[string]map[uint64]bool)
				}
				if r.silentDone[c.ID] == nil {
					r.silentDone[c.ID] = make(map[uint64]bool)
				}
				r.silentDone[c.ID][namespace] = true
				r.silentMu.Unlock()
			}
		}
	}
	return namespaces, nil
}

func (r *recoveryRunner) metrics(w http.ResponseWriter, req *http.Request) {
	if req.URL.Path != "/metrics" {
		http.NotFound(w, req)
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	r.writeMetrics(w)
}

func (r *recoveryRunner) writeMetrics(w io.Writer) {
	r.statsMu.Lock()
	values := [9]uint64{r.attempts, r.succeeded, r.failed, r.stale, r.skipped, r.stopped, r.faultEvents, r.frequentFaults, r.droppedFaultEvents}
	duration := r.duration
	durationCount := r.durationCount
	durationBuckets := r.durationBuckets
	fallbackScanDuration := r.fallbackScanDuration
	fallbackScanCount := r.fallbackScanCount
	fallbackScanCandidates := r.fallbackScanCandidates
	r.statsMu.Unlock()
	for i, name := range [...]string{
		"recovery_attempts", "recovery_successes", "recovery_failures", "recovery_old_fd_events",
		"recovery_unsupported", "recovery_stopped_tasks", "recovery_fault_events", "recovery_frequent_fault_processes", "recovery_dropped_fault_events",
	} {
		fmt.Fprintf(w, "sysrunc_fs_%s_total %d\n", name, values[i])
	}
	fmt.Fprintln(w, "# TYPE sysrunc_fs_recovery_duration_seconds histogram")
	for i, bound := range recoveryDurationBounds {
		fmt.Fprintf(w, "sysrunc_fs_recovery_duration_seconds_bucket{le=\"%g\"} %d\n", bound.Seconds(), durationBuckets[i])
	}
	fmt.Fprintf(w, "sysrunc_fs_recovery_duration_seconds_bucket{le=\"+Inf\"} %d\n", durationCount)
	fmt.Fprintf(w, "sysrunc_fs_recovery_duration_seconds_sum %.9f\n", duration.Seconds())
	fmt.Fprintf(w, "sysrunc_fs_recovery_duration_seconds_count %d\n", durationCount)
	fmt.Fprintln(w, "# TYPE sysrunc_fs_fallback_scan_duration_seconds summary")
	fmt.Fprintf(w, "sysrunc_fs_fallback_scan_duration_seconds_sum %.9f\n", fallbackScanDuration.Seconds())
	fmt.Fprintf(w, "sysrunc_fs_fallback_scan_duration_seconds_count %d\n", fallbackScanCount)
	fmt.Fprintln(w, "# TYPE sysrunc_fs_fallback_scan_candidates gauge")
	fmt.Fprintf(w, "sysrunc_fs_fallback_scan_candidates %d\n", fallbackScanCandidates)
	if r.notifMetrics != nil {
		notif := r.notifMetrics()
		fmt.Fprintf(w, "sysrunc_fs_sysinfo_passthrough_total %d\n", notif.SysinfoPassthrough)
		fmt.Fprintf(w, "sysrunc_fs_sysinfo_worker_requests_total %d\n", notif.SysinfoWorkerCalls)
		fmt.Fprintf(w, "sysrunc_fs_sysinfo_cache_hits_total %d\n", notif.SysinfoCache.Hits)
		fmt.Fprintf(w, "sysrunc_fs_sysinfo_cache_misses_total %d\n", notif.SysinfoCache.Misses)
		fmt.Fprintf(w, "sysrunc_fs_sysinfo_cache_bypasses_total %d\n", notif.SysinfoCache.Bypasses)
		fmt.Fprintf(w, "sysrunc_fs_sysinfo_cache_entries %d\n", notif.SysinfoCache.Entries)
		fmt.Fprintf(w, "sysrunc_fs_seccomp_notification_waiting %d\n", notif.Waiting)
		fmt.Fprintf(w, "sysrunc_fs_seccomp_notification_in_flight %d\n", notif.InFlight)
		fmt.Fprintf(w, "sysrunc_fs_seccomp_notification_max_waiting %d\n", notif.MaxWaiting)
		fmt.Fprintf(w, "sysrunc_fs_seccomp_notification_rejected_total %d\n", notif.Rejected)
		fmt.Fprintln(w, "# TYPE sysrunc_fs_seccomp_notification_slot_wait_seconds histogram")
		for i, bound := range seccomp.NotificationWaitBounds {
			fmt.Fprintf(w, "sysrunc_fs_seccomp_notification_slot_wait_seconds_bucket{le=\"%g\"} %d\n", bound.Seconds(), notif.WaitBuckets[i])
		}
		fmt.Fprintf(w, "sysrunc_fs_seccomp_notification_slot_wait_seconds_bucket{le=\"+Inf\"} %d\n", notif.Scheduled)
		fmt.Fprintf(w, "sysrunc_fs_seccomp_notification_slot_wait_seconds_sum %.9f\n", float64(notif.WaitNanos)/float64(time.Second))
		fmt.Fprintf(w, "sysrunc_fs_seccomp_notification_slot_wait_seconds_count %d\n", notif.Scheduled)
		fmt.Fprintf(w, "sysrunc_fs_seccomp_notification_slot_wait_seconds_max %.9f\n", float64(notif.MaxWaitNanos)/float64(time.Second))
		if notif.OriginEnabled {
			for i, origin := range seccomp.NotifyOriginNames() {
				fmt.Fprintf(w, "sysrunc_fs_seccomp_notification_origin_total{origin=%q} %d\n", origin, notif.OriginCounts[i])
			}
		}
	}
	cache := implementations.DynamicViewCacheStats()
	fmt.Fprintf(w, "sysrunc_fs_view_cache_hits_total %d\n", cache.Hits)
	fmt.Fprintf(w, "sysrunc_fs_view_cache_misses_total %d\n", cache.Misses)
	fmt.Fprintf(w, "sysrunc_fs_view_cache_bypasses_total %d\n", cache.Bypasses)
	fmt.Fprintf(w, "sysrunc_fs_view_cache_entries %d\n", cache.Entries)
}

func (r *recoveryRunner) writeMetricsTextfile(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	if err := os.Chmod(filepath.Dir(path), 0755); err != nil {
		return err
	}
	var data bytes.Buffer
	r.writeMetrics(&data)
	f, err := os.CreateTemp(filepath.Dir(path), ".sysrunc-fs-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err := f.Chmod(0644); err != nil {
		return err
	}
	if _, err := f.Write(data.Bytes()); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func (r *recoveryRunner) checkpointCrash(fss *fuse.FuseServerService) error {
	r.repairMu.Lock()
	defer r.repairMu.Unlock()
	var ticker func(string) bool
	if r.workers != nil {
		ticker = r.workers.TickerEnabled
	}
	return state.SaveRestartWithMode(r.css, fss.StateContainer, fsRestartFile, r.root, false, r.viewOnly, ticker)
}

func (r *recoveryRunner) exportMetrics(ctx context.Context, path string) {
	defer os.Remove(path)
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		if err := r.writeMetricsTextfile(path); err != nil {
			logrus.WithError(err).Warn("FUSE recovery metrics textfile update failed")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (r *recoveryRunner) serveMetrics(path string) (func(), error) {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0600); err != nil {
		listener.Close()
		return nil, err
	}
	server := &http.Server{Handler: http.HandlerFunc(r.metrics)}
	go func() {
		if err := server.Serve(listener); err != nil && err != http.ErrServerClosed {
			logrus.WithError(err).Error("FUSE recovery metrics stopped")
		}
	}()
	return func() {
		server.Close()
		os.Remove(path)
	}, nil
}

func runRecoverable(r *recoveryRunner, ipc domain.IpcServiceIface, fss *fuse.FuseServerService, quiesce func() error, profile interface{ Stop() }) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	checkpointDone := make(chan struct{})
	if os.Getenv("SYSRUNC_FD_BROKER_SOCKET") != "" || r.viewOnly {
		go func() {
			defer close(checkpointDone)
			period := time.Second
			if r.viewOnly {
				period = 15 * time.Second
			}
			interval := time.NewTicker(period)
			defer interval.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-interval.C:
					if err := r.checkpointCrash(fss); err != nil {
						logrus.WithError(err).Warn("FS crash checkpoint update failed")
					}
				}
			}
		}()
	} else {
		close(checkpointDone)
	}
	eventResult := make(chan error, 1)
	go func() { eventResult <- r.run(ctx) }()
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP, syscall.SIGQUIT)
	defer signal.Stop(signals)
	if err := libutils.CreatePidFile("sysrunc-fs", sysruncFsPidFile); err != nil {
		return err
	}
	defer libutils.DestroyPidFile(sysruncFsPidFile)
	stopMetrics, err := r.serveMetrics(recoveryMetricsSocket)
	if err != nil {
		return err
	}
	defer stopMetrics()
	metricsDone := make(chan struct{})
	go func() {
		r.exportMetrics(ctx, recoveryMetricsTextfile)
		close(metricsDone)
	}()
	defer func() { cancel(); <-metricsDone }()
	result := make(chan error, 1)
	go func() { result <- ipc.Init() }()
	systemd.SdNotify(false, systemd.SdNotifyReady)
	select {
	case err := <-result:
		return err
	case err := <-eventResult:
		return err
	case <-signals:
	}
	systemd.SdNotify(false, systemd.SdNotifyStopping)
	ipc.(interface{ Stop() }).Stop()
	if err := quiesce(); err != nil {
		return err
	}
	cancel()
	<-checkpointDone
	if err := <-eventResult; err != nil {
		return err
	}
	r.repairMu.Lock()
	defer r.repairMu.Unlock()
	fss.Quiesce()
	var ticker func(string) bool
	if r.workers != nil {
		ticker = r.workers.TickerEnabled
	}
	if err := state.SaveRestartWithMode(r.css, fss.StateContainer, fsRestartFile, r.root, true, r.viewOnly, ticker); err != nil {
		return err
	}
	if err := fss.DetachForRestart(); err != nil {
		// A partially detached host tree must not be treated as recoverable.
		saved, readErr := state.ReadRestart(fsRestartFile)
		if readErr == nil && saved != nil {
			saved.Clean = false
			if writeErr := state.WriteRestart(fsRestartFile, saved); writeErr != nil {
				return fmt.Errorf("detach: %v; invalidate checkpoint: %w", err, writeErr)
			}
		}
		return err
	}
	if profile != nil {
		profile.Stop()
	}
	return nil
}
