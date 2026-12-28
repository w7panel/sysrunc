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

package lifecycle

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/sirupsen/logrus"

	"github.com/w7panel/sysrunc/fs/internal/domain"
	"github.com/w7panel/sysrunc/fs/internal/handler/implementations"
	"github.com/w7panel/sysrunc/fs/internal/recovery"
	"github.com/w7panel/sysrunc/fs/internal/worker"
	pb "github.com/w7panel/sysrunc/pkg/ipc/api/fs/v1"
	grpc "github.com/w7panel/sysrunc/pkg/ipc/sysruncFsGrpc"
	grpcCodes "google.golang.org/grpc/codes"
	grpcStatus "google.golang.org/grpc/status"
)

type ipcService struct {
	operationsMu   sync.Mutex
	operations     map[string]*containerOperation
	tombstonesMu   sync.Mutex
	tombstones     map[string]unregisterTombstone
	tombstoneOrder []tombstoneEntry
	nextTombstone  uint64
	watchMu        sync.Mutex
	watches        map[string]*containerExitWatch
	grpcServer     *grpc.Server
	css            domain.ContainerStateServiceIface
	prs            domain.ProcessServiceIface
	ios            domain.IOServiceIface
	workers        *worker.Supervisor
	checkpoint     func() error
	fuseMp         string
	procSnapshots  interface {
		PrepareProcSnapshots(string)
		DropProcSnapshots(string, bool)
	}
}

type lifecycleCall struct {
	service *ipcService
	ctx     context.Context
}

func lifecycleService(arg interface{}) (*ipcService, context.Context) {
	if call, ok := arg.(lifecycleCall); ok {
		return call.service, call.ctx
	}
	return arg.(*ipcService), context.Background()
}

// SetWorkers attaches the process supervisor without changing the public
// IpcServiceIface used by existing service implementations and tests.
func (ips *ipcService) SetWorkers(workers *worker.Supervisor) { ips.workers = workers }

func (ips *ipcService) SetProcSnapshots(snapshots interface {
	PrepareProcSnapshots(string)
	DropProcSnapshots(string, bool)
}) {
	ips.procSnapshots = snapshots
}

// SetCheckpoint persists completed registrations before their RPC succeeds.
func (ips *ipcService) SetCheckpoint(checkpoint func() error) { ips.checkpoint = checkpoint }

func (ips *ipcService) checkpointState() error {
	if ips.checkpoint == nil {
		return nil
	}
	return ips.checkpoint()
}

func NewIpcService() domain.IpcServiceIface {
	return &ipcService{}
}

func (ips *ipcService) Setup(
	css domain.ContainerStateServiceIface,
	prs domain.ProcessServiceIface,
	ios domain.IOServiceIface,
	fuseMp string) {

	ips.css = css
	ips.prs = prs
	ips.ios = ios
	ips.fuseMp = fuseMp

	// Instantiate a grpcServer for inter-process communication.
	ips.grpcServer = grpc.NewServer(grpc.Handlers{
		PreRegister: func(ctx context.Context, req *pb.PreRegisterRequest) error {
			return ContainerPreRegister(lifecycleCall{ips, ctx}, &ContainerData{Id: req.Id, Netns: req.Netns})
		},
		Register: func(ctx context.Context, req *pb.RegisterRequest) error {
			return ContainerRegister(lifecycleCall{ips, ctx}, &ContainerData{
				Id: req.Id, InitPid: req.InitPid, InitStartTime: req.InitStartTime, Ctime: req.Ctime.AsTime(),
				UidFirst: req.UidFirst, UidSize: req.UidSize, GidFirst: req.GidFirst, GidSize: req.GidSize,
				ProcRoPaths: req.ProcRoPaths, ProcMaskPaths: req.ProcMaskPaths,
				CgroupData: req.CgroupData, Pidns: req.Pidns, Ticker: req.Ticker,
			})
		},
		Mount: func(ctx context.Context, req *pb.MountRequest) error {
			special, err := grpc.EncodeSpecialMounts(req.SpecialMounts)
			if err != nil {
				return grpcStatus.Errorf(grpcCodes.InvalidArgument, "invalid special mounts: %v", err)
			}
			return ips.containerMount(ctx, &ContainerData{
				Id: req.Id, InitPid: req.InitPid, InitStartTime: req.InitStartTime,
				RootReadonly: req.RootReadonly, Sysctl: req.Sysctl,
				SpecialMounts: special, FuseEnabled: req.FuseEnabled,
			})
		},
		Unregister: func(ctx context.Context, req *pb.UnregisterRequest) error {
			return ContainerUnregister(lifecycleCall{ips, ctx}, &ContainerData{Id: req.Id, InitPid: req.InitPid, InitStartTime: req.InitStartTime})
		},
		Update: func(ctx context.Context, req *pb.UpdateRequest) error {
			return ContainerUpdate(lifecycleCall{ips, ctx}, &ContainerData{Id: req.Id, InitPid: req.InitPid, InitStartTime: req.InitStartTime, Ctime: req.Ctime.AsTime()})
		},
	})

	logrus.Infof("Listening on %v", ips.grpcServer.GetAddr())
}

func (ips *ipcService) Init() error {
	return ips.grpcServer.Init()
}

func ContainerPreRegister(ctx interface{}, data *ContainerData) error {

	ipcService, callCtx := lifecycleService(ctx)
	unlock, err := ipcService.lockContainerContext(callCtx, data.Id)
	if err != nil {
		return err
	}
	defer unlock()
	if ipcService.workers != nil {
		if err := ipcService.workers.PreRegister(data.Id, data.Netns); err != nil {
			return err
		}
	}

	err = ipcService.css.ContainerPreRegister(data.Id, data.Netns)
	if err != nil {
		if ipcService.workers != nil {
			ipcService.workers.AbortPreRegister(data.Id)
		}
		return err
	}
	ipcService.forgetUnregister(data.Id)

	return nil
}

func ContainerRegister(ctx interface{}, data *ContainerData) error {

	ipcService, callCtx := lifecycleService(ctx)
	unlock, err := ipcService.lockContainerContext(callCtx, data.Id)
	if err != nil {
		return err
	}
	defer unlock()
	// A lost RPC response must not create a second FUSE server. The remaining
	// registration steps are safe to replay after a checkpoint or watch error.
	registered := false
	if data.InitPid > 0 && data.InitStartTime != 0 {
		if current := ipcService.css.ContainerLookupById(data.Id); current != nil {
			if err := checkProcessIdentity(current, data); err != nil {
				return err
			}
			registered = current.IsRegistrationCompleted()
		}
	}

	// Create temporary container struct to be passed as reference to containerDB,
	// where the matching (real) container will be identified and then updated.
	cntr := ipcService.css.ContainerCreate(
		data.Id,
		uint32(data.InitPid),
		data.Ctime,
		uint32(data.UidFirst),
		uint32(data.UidSize),
		uint32(data.GidFirst),
		uint32(data.GidSize),
		data.ProcRoPaths,
		data.ProcMaskPaths,
		ipcService.css,
	)

	if seeded, ok := cntr.(domain.ResourceIdentityContainer); ok {
		seeded.SetResourceIdentity(domain.ResourceIdentity{
			CgroupData: data.CgroupData, Pidns: data.Pidns, InitStartTime: data.InitStartTime,
		})
	}

	if !registered {
		if err := ipcService.css.ContainerRegister(cntr); err != nil {
			return err
		}
	}
	if ipcService.workers != nil {
		if err := ipcService.workers.Register(worker.Container{
			ID: data.Id, PID: data.InitPid, Ticker: data.Ticker, Ctime: data.Ctime,
			UID: uint32(data.UidFirst), UIDSize: uint32(data.UidSize),
			GID: uint32(data.GidFirst), GIDSize: uint32(data.GidSize),
			ProcRO: append([]string(nil), data.ProcRoPaths...), ProcMask: append([]string(nil), data.ProcMaskPaths...),
			CgroupData: data.CgroupData, PidNS: data.Pidns, InitStartTime: data.InitStartTime,
		}); err != nil {
			return err
		}
	}
	if ipcService.procSnapshots != nil {
		ipcService.procSnapshots.PrepareProcSnapshots(data.Id)
	}
	if err := ipcService.checkpointState(); err != nil {
		return grpcStatus.Errorf(grpcCodes.Internal, "save FS recovery checkpoint: %v", err)
	}
	if data.InitPid > 0 {
		if err := ipcService.WatchContainerExit(data.Id); err != nil {
			return grpcStatus.Errorf(grpcCodes.Internal, "watch container %s exit: %v", data.Id, err)
		}
	}

	return nil
}

func (ips *ipcService) containerMount(ctx context.Context, data *ContainerData) error {
	unlock, err := ips.lockContainerContext(ctx, data.Id)
	if err != nil {
		return err
	}
	defer unlock()
	cntr := ips.css.ContainerLookupById(data.Id)
	if cntr != nil {
		if identified, ok := cntr.(domain.ResourceIdentityContainer); ok {
			startTime := identified.ResourceIdentity().InitStartTime
			if startTime != 0 && data.InitStartTime != 0 && startTime != data.InitStartTime {
				return grpcStatus.Errorf(grpcCodes.FailedPrecondition, "container %q process identity changed before mount", data.Id)
			}
		}
	}
	if data.InitPid <= 0 ||
		(cntr != nil && int32(cntr.InitPid()) != data.InitPid) ||
		(data.FuseEnabled && (cntr == nil || !cntr.IsRegistrationCompleted())) ||
		(!data.FuseEnabled && data.SpecialMounts == "") {
		return fmt.Errorf("container %q is not registered for FUSE mounts", data.Id)
	}
	mountCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	if err := recovery.MountContainerResources(mountCtx, ips.fuseMp, data.Id, int(data.InitPid), data.InitStartTime, data.RootReadonly, data.Sysctl, data.SpecialMounts, data.FuseEnabled); err != nil {
		return err
	}
	if cntr == nil {
		return nil
	}
	for key, value := range data.Sysctl {
		path := "/proc/sys/" + strings.ReplaceAll(key, ".", "/")
		cached := []byte(strings.TrimSpace(value) + "\n")
		cntr.Lock()
		err := cntr.SetData(path, 0, cached)
		cntr.Unlock()
		if err != nil {
			return fmt.Errorf("cache OCI sysctl %q: %w", key, err)
		}
		if ips.workers != nil && implementations.WorkerVirtualSysctl(path) {
			if err := ips.workers.SetVirtualSysctl(mountCtx, data.Id, path, cached); err != nil {
				return fmt.Errorf("sync OCI sysctl %q to proc worker: %w", key, err)
			}
		}
	}
	return nil
}

func ContainerUnregister(ctx interface{}, data *ContainerData) error {

	ipcService, callCtx := lifecycleService(ctx)
	unlock, err := ipcService.lockContainerContext(callCtx, data.Id)
	if err != nil {
		return err
	}
	defer unlock()

	// Identify the container being unregistered.
	cntr := ipcService.css.ContainerLookupById(data.Id)
	if cntr == nil {
		if ipcService.wasUnregistered(data) {
			return ipcService.checkpointState()
		}
		return grpcStatus.Errorf(
			grpcCodes.NotFound,
			"Container %s not found",
			data.Id,
		)
	}
	if data.InitPid > 0 && data.InitStartTime != 0 && cntr.InitPid() == 0 {
		return grpcStatus.Errorf(grpcCodes.FailedPrecondition, "container %q has not registered its process", data.Id)
	}
	if err := checkProcessIdentity(cntr, data); err != nil {
		return err
	}

	return ipcService.unregisterContainerLocked(cntr)
}

func (ipcService *ipcService) unregisterContainer(cntr domain.ContainerIface) error {
	defer ipcService.lockContainer(cntr.ID())()
	return ipcService.unregisterContainerLocked(cntr)
}

func (ipcService *ipcService) unregisterContainerLocked(cntr domain.ContainerIface) error {
	err := ipcService.css.ContainerUnregister(cntr)
	if err != nil {
		// 注册后续步骤失败时，hook 可能在 runtime 杀死 init 之前请求清理。
		// 保留活进程的状态，并补装退出监听，避免拒绝提前注销后无人回收。
		if grpcStatus.Code(err) == grpcCodes.FailedPrecondition && cntr.InitPidFd() > 0 {
			if watchErr := ipcService.WatchContainerExit(cntr.ID()); watchErr != nil {
				return grpcStatus.Errorf(grpcCodes.Internal, "preserve container after rejected unregister: %v; watch exit: %v", err, watchErr)
			}
		}
		return err
	}
	ipcService.rememberUnregister(cntr)
	if ipcService.workers != nil {
		ipcService.workers.Unregister(cntr.ID())
	}
	if ipcService.procSnapshots != nil {
		ipcService.procSnapshots.DropProcSnapshots(cntr.ID(), false)
	}
	if err := ipcService.checkpointState(); err != nil {
		return grpcStatus.Errorf(grpcCodes.Internal, "save FS recovery checkpoint: %v", err)
	}
	ipcService.stopWatching(cntr)

	return nil
}

func ContainerUpdate(ctx interface{}, data *ContainerData) error {

	ipcService, callCtx := lifecycleService(ctx)
	unlock, err := ipcService.lockContainerContext(callCtx, data.Id)
	if err != nil {
		return err
	}
	defer unlock()
	if data.InitPid > 0 && data.InitStartTime != 0 {
		current := ipcService.css.ContainerLookupById(data.Id)
		if current == nil || !current.IsRegistrationCompleted() {
			return grpcStatus.Errorf(grpcCodes.FailedPrecondition, "container %q is not registered for update", data.Id)
		}
		if err := checkProcessIdentity(current, data); err != nil {
			return err
		}
		if !current.Ctime().IsZero() && data.Ctime.Before(current.Ctime()) {
			return grpcStatus.Errorf(grpcCodes.FailedPrecondition, "container %q update time moved backwards", data.Id)
		}
	}

	// Create temporary container struct to be passed as reference to containerDB,
	// where the matching (real) container will be identified and then updated.
	cntr := ipcService.css.ContainerCreate(
		data.Id,
		uint32(data.InitPid),
		data.Ctime,
		uint32(data.UidFirst),
		uint32(data.UidSize),
		uint32(data.GidFirst),
		uint32(data.GidSize),
		nil,
		nil,
		ipcService.css,
	)

	err = ipcService.css.ContainerUpdate(cntr)
	if err != nil {
		return err
	}
	if ipcService.workers != nil {
		if err := ipcService.workers.UpdateCtime(data.Id, data.Ctime); err != nil {
			return err
		}
	}
	if err := ipcService.checkpointState(); err != nil {
		return grpcStatus.Errorf(grpcCodes.Internal, "save FS recovery checkpoint: %v", err)
	}

	return nil
}

func (ips *ipcService) Stop() { ips.grpcServer.Stop() }

func checkProcessIdentity(cntr domain.ContainerIface, data *ContainerData) error {
	if data.InitPid > 0 && cntr.InitPid() != 0 && int32(cntr.InitPid()) != data.InitPid {
		return grpcStatus.Errorf(grpcCodes.FailedPrecondition, "container %q PID changed", data.Id)
	}
	if identified, ok := cntr.(domain.ResourceIdentityContainer); ok && data.InitStartTime != 0 {
		if startTime := identified.ResourceIdentity().InitStartTime; startTime != 0 && startTime != data.InitStartTime {
			return grpcStatus.Errorf(grpcCodes.FailedPrecondition, "container %q process start time changed", data.Id)
		}
	}
	return nil
}
