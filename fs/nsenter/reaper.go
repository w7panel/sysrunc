//
// Copyright 2019-2020 Nestybox, Inc.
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

package nsenter

import (
	"fmt"
	"os"
	signalpkg "os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sirupsen/logrus"
)

type zombieReaper struct {
	mu     *sync.RWMutex
	signal chan bool
}

var childWaitMu sync.RWMutex

// ProtectChildWait keeps the nsenter reaper from claiming a child that another
// subsystem started and must wait for itself.
func ProtectChildWait() func() {
	childWaitMu.RLock()
	return childWaitMu.RUnlock
}

func newZombieReaper() *zombieReaper {

	zr := &zombieReaper{
		mu:     &childWaitMu,
		signal: make(chan bool),
	}

	go reaper(zr.signal, zr.mu)
	return zr
}

func (zr *zombieReaper) nsenterStarted() {
	zr.mu.RLock()
}

func (zr *zombieReaper) nsenterEnded() {
	zr.mu.RUnlock()
}

func (zr *zombieReaper) nsenterReapReq() {
	select {
	case zr.signal <- true:
		logrus.Debugf("nsenter child reaping requested")
	default:
		// no action required (someone else has signaled already)
	}
}

// reapProcessAsync waits for the given process in a background goroutine
// and triggers a reaper sweep when it exits. Use this at the end of an
// nsenter operation so the caller can release the RLock without blocking
// on a child whose exit may be delayed by fuse_flush.
func (zr *zombieReaper) reapProcessAsync(p *os.Process) {
	go func() {
		p.Wait()
		zr.nsenterReapReq()
	}()
}

// Go-routine that performs reaping
func reaper(signal chan bool, mu *sync.RWMutex) {
	var wstatus syscall.WaitStatus
	childExit := make(chan os.Signal, 1)
	signalpkg.Notify(childExit, syscall.SIGCHLD)
	defer signalpkg.Stop(childExit)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	for {
		periodic := false
		select {
		case <-signal:
		case <-childExit:
			periodic = true
		case <-ticker.C:
			periodic = true
		}

		// Use TryLock instead of Lock to avoid blocking subsequent RLock
		// callers. Go's sync.RWMutex implements writer-preference: a pending
		// Lock() blocks all new RLock() calls. If an nsenter child triggers
		// a FUSE request back to sysrunc-fs, the FUSE handler needs RLock to
		// start a new nsenter. A blocking Lock() here would prevent that
		// RLock, causing a deadlock. TryLock avoids this by simply skipping
		// the reap cycle when nsenters are active
		for !mu.TryLock() {
			time.Sleep(time.Millisecond * 100)
		}
		if periodic {
			reapAdoptedContainerChildren()
			mu.Unlock()
			continue
		}
		for {
			// WNOHANG: if there is no child to reap, don't block
			wpid, err := syscall.Wait4(-1, &wstatus, syscall.WNOHANG, nil)
			if err != nil {
				if err != syscall.ECHILD {
					logrus.Warnf("reaper: wait failed: %v", err)
				}
				break
			}
			if wpid == 0 {
				logrus.Debugf("reaper: nothing to reap")
				break
			}

			logrus.Infof("reaper: reaped pid %d", wpid)
		}
		mu.Unlock()
	}
}

// Reap only adopted children in another PID namespace. FS starts helpers such
// as fusermount in its own namespace and their callers must wait for them.
func reapAdoptedContainerChildren() {
	selfNS, err := os.Readlink("/proc/self/ns/pid")
	if err != nil {
		return
	}
	tasks, err := os.ReadDir("/proc/self/task")
	if err != nil {
		return
	}
	for _, task := range tasks {
		children, err := os.ReadFile(fmt.Sprintf("/proc/self/task/%s/children", task.Name()))
		if err != nil {
			continue
		}
		for _, field := range strings.Fields(string(children)) {
			pid, err := strconv.Atoi(field)
			if err != nil {
				continue
			}
			childNS, err := os.Readlink(fmt.Sprintf("/proc/%d/ns/pid", pid))
			if err != nil || childNS == selfNS {
				continue
			}
			var status syscall.WaitStatus
			if reaped, err := syscall.Wait4(pid, &status, syscall.WNOHANG, nil); err == nil && reaped > 0 {
				logrus.Infof("reaper: reaped adopted container pid %d", reaped)
			}
		}
	}
}
