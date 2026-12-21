package ipc

import (
	"context"

	"github.com/w7panel/sysrunc/fs/internal/domain"
	grpc "github.com/w7panel/sysrunc/ipc/sysruncFsGrpc"
)

const maxUnregisterTombstones = 4096

type unregisterTombstone struct {
	pid        int32
	startTime  uint64
	generation uint64
}

type tombstoneEntry struct {
	id         string
	generation uint64
}

// Serialize lifecycle operations for one container. In particular, a retry
// must observe the first registration or teardown after it completes.
type containerOperation struct {
	ready chan struct{}
	users int
}

func (ips *ipcService) lockContainer(id string) func() {
	unlock, _ := ips.lockContainerContext(context.Background(), id)
	return unlock
}

func (ips *ipcService) lockContainerContext(ctx context.Context, id string) (func(), error) {
	ips.operationsMu.Lock()
	if ips.operations == nil {
		ips.operations = make(map[string]*containerOperation)
	}
	op := ips.operations[id]
	if op == nil {
		op = &containerOperation{ready: make(chan struct{}, 1)}
		op.ready <- struct{}{}
		ips.operations[id] = op
	}
	op.users++
	ips.operationsMu.Unlock()

	select {
	case <-ctx.Done():
		ips.releaseContainerUser(id, op)
		return nil, ctx.Err()
	case <-op.ready:
	}
	if err := ctx.Err(); err != nil {
		op.ready <- struct{}{}
		ips.releaseContainerUser(id, op)
		return nil, err
	}
	return func() {
		op.ready <- struct{}{}
		ips.releaseContainerUser(id, op)
	}, nil
}

func (ips *ipcService) releaseContainerUser(id string, op *containerOperation) {
	ips.operationsMu.Lock()
	op.users--
	if op.users == 0 {
		delete(ips.operations, id)
	}
	ips.operationsMu.Unlock()
}

func (ips *ipcService) rememberUnregister(cntr domain.ContainerIface) {
	identified, ok := cntr.(domain.ResourceIdentityContainer)
	if !ok || cntr.InitPid() == 0 || identified.ResourceIdentity().InitStartTime == 0 {
		return
	}
	ips.tombstonesMu.Lock()
	defer ips.tombstonesMu.Unlock()
	if ips.tombstones == nil {
		ips.tombstones = make(map[string]unregisterTombstone)
	}
	ips.nextTombstone++
	entry := tombstoneEntry{id: cntr.ID(), generation: ips.nextTombstone}
	ips.tombstones[cntr.ID()] = unregisterTombstone{pid: int32(cntr.InitPid()), startTime: identified.ResourceIdentity().InitStartTime, generation: entry.generation}
	ips.tombstoneOrder = append(ips.tombstoneOrder, entry)
	for len(ips.tombstoneOrder) > maxUnregisterTombstones {
		oldest := ips.tombstoneOrder[0]
		ips.tombstoneOrder = ips.tombstoneOrder[1:]
		if current, ok := ips.tombstones[oldest.id]; ok && current.generation == oldest.generation {
			delete(ips.tombstones, oldest.id)
		}
	}
}

func (ips *ipcService) wasUnregistered(data *grpc.ContainerData) bool {
	if data.InitPid <= 0 || data.InitStartTime == 0 {
		return false
	}
	ips.tombstonesMu.Lock()
	entry, ok := ips.tombstones[data.Id]
	ips.tombstonesMu.Unlock()
	return ok && entry.pid == data.InitPid && entry.startTime == data.InitStartTime
}

func (ips *ipcService) forgetUnregister(id string) {
	ips.tombstonesMu.Lock()
	delete(ips.tombstones, id)
	ips.tombstonesMu.Unlock()
}
