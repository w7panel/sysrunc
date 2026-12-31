package seccomp

import (
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	libseccomp "github.com/seccomp/libseccomp-golang"
)

const maxSeccompNotifInFlight = 128
const maxSeccompNotifSlotWait = time.Second

type processNotifFn func(req *sysRequest, fd int32, cntrID string)

type notifScheduler struct {
	pending     sync.WaitGroup
	limit       chan struct{}
	slotWait    time.Duration
	reject      func(*sysRequest, int32)
	pidTracker  *seccompNotifPidTracker
	waiting     atomic.Int64
	inFlight    atomic.Int64
	maxWaiting  atomic.Uint64
	scheduled   atomic.Uint64
	rejected    atomic.Uint64
	waitNanos   atomic.Uint64
	maxWaitNS   atomic.Uint64
	waitBuckets [7]atomic.Uint64
}

var NotificationWaitBounds = [...]time.Duration{time.Millisecond, 5 * time.Millisecond, 10 * time.Millisecond, 50 * time.Millisecond, 100 * time.Millisecond, 500 * time.Millisecond, time.Second}

type NotificationMetrics struct {
	Waiting, InFlight                      int64
	MaxWaiting, Scheduled, Rejected        uint64
	WaitNanos, MaxWaitNanos                uint64
	WaitBuckets                            [len(NotificationWaitBounds)]uint64
	OriginEnabled                          bool
	OriginCounts                           [notifyOriginCount]uint64
	SysinfoCache                           SysinfoCacheMetrics
	SysinfoPassthrough, SysinfoWorkerCalls uint64
}

func (s *notifScheduler) Metrics() NotificationMetrics {
	m := NotificationMetrics{Waiting: s.waiting.Load(), InFlight: s.inFlight.Load(), MaxWaiting: s.maxWaiting.Load(), Scheduled: s.scheduled.Load(), Rejected: s.rejected.Load(), WaitNanos: s.waitNanos.Load(), MaxWaitNanos: s.maxWaitNS.Load()}
	for i := range m.WaitBuckets {
		m.WaitBuckets[i] = s.waitBuckets[i].Load()
	}
	return m
}

func recordMaximum(counter *atomic.Uint64, value uint64) {
	for old := counter.Load(); value > old; old = counter.Load() {
		if counter.CompareAndSwap(old, value) {
			return
		}
	}
}

func newNotifScheduler(maxInFlight int, pidTracker *seccompNotifPidTracker) *notifScheduler {
	return &notifScheduler{
		limit:    make(chan struct{}, maxInFlight),
		slotWait: maxSeccompNotifSlotWait,
		reject: func(req *sysRequest, fd int32) {
			_ = libseccomp.NotifRespond(libseccomp.ScmpFd(fd), &libseccomp.ScmpNotifResp{ID: req.ID, Error: int32(syscall.EAGAIN)})
		},
		pidTracker: pidTracker,
	}
}

func (s *notifScheduler) Schedule(req *sysRequest, fd int32, cntrID string, processFn processNotifFn) {
	s.pending.Add(1)
	start := time.Now()
	select {
	case s.limit <- struct{}{}:
	default:
		waiting := s.waiting.Add(1)
		recordMaximum(&s.maxWaiting, uint64(waiting))
		timer := time.NewTimer(s.slotWait)
		select {
		case s.limit <- struct{}{}:
			timer.Stop()
		case <-timer.C:
			s.waiting.Add(-1)
			s.rejected.Add(1)
			s.reject(req, fd)
			s.pending.Done()
			return
		}
		s.waiting.Add(-1)
	}
	s.inFlight.Add(1)
	waited := uint64(time.Since(start))
	s.scheduled.Add(1)
	s.waitNanos.Add(waited)
	recordMaximum(&s.maxWaitNS, waited)
	for i, bound := range NotificationWaitBounds {
		if waited <= uint64(bound) {
			s.waitBuckets[i].Add(1)
		}
	}
	go func() {
		defer s.pending.Done()
		defer func() { <-s.limit; s.inFlight.Add(-1) }()

		s.pidTracker.Lock(req.Pid)
		defer s.pidTracker.Unlock(req.Pid)

		processFn(req, fd, cntrID)
	}()
}
