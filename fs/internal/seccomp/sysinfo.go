//
// Copyright 2026 Nestybox, Inc.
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
	"context"
	"syscall"
	"time"
	"unsafe"

	"github.com/w7panel/sysrunc/fs/internal/domain"
	"github.com/w7panel/sysrunc/fs/internal/handler/implementations"
	"golang.org/x/sys/unix"

	"github.com/sirupsen/logrus"
)

func (t *syscallTracer) processSysinfo(
	req *sysRequest,
	fd int32,
	cntr domain.ContainerIface) (*sysResponse, error) {

	addr := req.Data.Args[0]
	if addr == 0 {
		return t.createErrorResponse(req.ID, syscall.EFAULT), nil
	}
	// Check on every request: exec and PR_SET_NAME do not change a PID's
	// start time. A cached name decision could hide a newly executed free.
	if !implementations.ShouldVirtualizeSysinfoForPID(req.Pid) {
		t.sysinfoPassthrough.Add(1)
		return t.createContinueResponse(req.ID), nil
	}
	mem, ok := t.sysinfoMemory(cntr, req.Pid)
	if !ok {
		return t.createContinueResponse(req.ID), nil
	}

	info := unix.Sysinfo_t{}
	if err := unix.Sysinfo(&info); err != nil {
		return nil, err
	}

	info.Totalram = mem.TotalRAM
	info.Freeram = mem.FreeRAM
	info.Sharedram = mem.SharedRAM
	info.Bufferram = mem.BufferRAM
	info.Totalswap = mem.TotalSwap
	info.Freeswap = mem.FreeSwap
	info.Totalhigh = 0
	info.Freehigh = 0
	info.Unit = 1

	size := int(unsafe.Sizeof(info))
	data := make([]byte, size)
	copy(data, unsafe.Slice((*byte)(unsafe.Pointer(&info)), size))

	if err := t.memParser.WriteSyscallBytesArgs(req.Pid, []memParserDataElem{{
		addr: addr,
		size: size,
		data: data,
	}}); err != nil {
		return nil, err
	}

	logrus.Debugf("Handled sysinfo syscall from pid %d: totalram=%d freeram=%d totalswap=%d freeswap=%d",
		req.Pid, info.Totalram, info.Freeram, info.Totalswap, info.Freeswap)

	return t.createSuccessResponse(req.ID), nil
}

// sysinfoMemory caches only the virtual memory fields. Native uptime, load and
// process counts are still sampled for each response by unix.Sysinfo above.
func (t *syscallTracer) sysinfoMemory(cntr domain.ContainerIface, pid uint32) (implementations.SysinfoMemory, bool) {
	load := func() (implementations.SysinfoMemory, bool, error) {
		var workerErr error
		if t.service.sysinfoMemoryReader != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			t.sysinfoWorkerCalls.Add(1)
			mem, ok, err := t.service.sysinfoMemoryReader.ReadSysinfoMemory(ctx, cntr.ID(), pid)
			cancel()
			if err == nil {
				return mem, ok, nil
			}
			workerErr = err
		}
		mem, ok := implementations.SysinfoMemoryForPid(pid)
		// A failed worker must be retried on the next request, even when the
		// local fallback succeeds for this one.
		return mem, ok, workerErr
	}
	key, err := sysinfoViewKey(cntr, pid)
	if err != nil {
		t.sysinfoCache.bypasses.Add(1)
		mem, ok, _ := load()
		return mem, ok
	}
	mem, ok, _ := t.sysinfoCache.get(key, func() (implementations.SysinfoMemory, bool, error) {
		mem, ok, err := load()
		after, identityErr := sysinfoViewKey(cntr, pid)
		if identityErr != nil || after != key {
			return implementations.SysinfoMemory{}, false, errSysinfoViewChanged
		}
		return mem, ok, err
	})
	return mem, ok
}
