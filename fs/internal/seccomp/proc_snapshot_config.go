package seccomp

import "time"

const procSnapshotLifetime = 5 * time.Second

var prewarmProcSnapshots = []string{
	"/proc/sys/user/max_user_namespaces",
	"/proc/sys/kernel/threads-max",
}
