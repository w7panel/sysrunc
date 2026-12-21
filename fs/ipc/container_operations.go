package ipc

import "sync"

// Serialize lifecycle operations for one container. In particular, a retry
// must observe the first registration or teardown after it completes.
type containerOperation struct {
	sync.Mutex
	users int
}

func (ips *ipcService) lockContainer(id string) func() {
	ips.operationsMu.Lock()
	if ips.operations == nil {
		ips.operations = make(map[string]*containerOperation)
	}
	op := ips.operations[id]
	if op == nil {
		op = &containerOperation{}
		ips.operations[id] = op
	}
	op.users++
	ips.operationsMu.Unlock()

	op.Lock()
	return func() {
		op.Unlock()
		ips.operationsMu.Lock()
		op.users--
		if op.users == 0 {
			delete(ips.operations, id)
		}
		ips.operationsMu.Unlock()
	}
}
