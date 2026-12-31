package lifecycle

import "time"

// ContainerData is the lifecycle service's internal request state. The RPC
// boundary uses phase-specific messages from ipc/api/fs/v1.
type ContainerData struct {
	CgroupData    string
	Pidns         string
	InitStartTime uint64
	Id            string
	Netns         string
	InitPid       int32
	Ctime         time.Time
	UidFirst      int32
	UidSize       int32
	GidFirst      int32
	GidSize       int32
	ProcRoPaths   []string
	ProcMaskPaths []string
	Ticker        bool
	RootReadonly  bool
	Sysctl        map[string]string
	SpecialMounts string
	FuseEnabled   bool
}
