package seccomp

import (
	"os"
	"testing"
)

func TestInnerPodCgroup(t *testing.T) {
	outer := "/kubepods.slice/podouter.slice/cri-containerd-outer.scope/init.scope"
	for _, cgroup := range []string{
		"/kubepods.slice/podouter.slice/cri-containerd-outer.scope/kubepods/pod11111111-2222-3333-4444-555555555555/container",
		"/kubepods.slice/podouter.slice/cri-containerd-outer.scope/kubepods/burstable/pod11111111-2222-3333-4444-555555555555/container",
		"/kubepods.slice/podouter.slice/cri-containerd-outer.scope/kubepods/besteffort/pod11111111-2222-3333-4444-555555555555/container",
	} {
		if !innerPodCgroup(outer, cgroup) {
			t.Errorf("inner Pod cgroup not recognized: %s", cgroup)
		}
	}
	for _, cgroup := range []string{
		"/kubepods.slice/podouter.slice/cri-containerd-outer.scope/init.scope",
		"/kubepods.slice/podouter.slice/cri-containerd-outer.scope/kubepods/pod11111111-2222-3333-4444-555555555555",
		"/kubepods.slice/podouter.slice/cri-containerd-outer.scope/other/pod11111111-2222-3333-4444-555555555555/container",
		"/kubepods.slice/podother.slice/cri-containerd-other.scope/kubepods/pod11111111-2222-3333-4444-555555555555/container",
	} {
		if innerPodCgroup(outer, cgroup) {
			t.Errorf("non-Pod cgroup recognized: %s", cgroup)
		}
	}
}

func TestClassifyNotifyOriginCurrentProcess(t *testing.T) {
	pid := uint32(os.Getpid())
	if got := classifyNotifyOrigin(pid, pid); got != notifyOuter {
		t.Fatalf("own process origin = %s, want outer", notifyOriginNames[got])
	}
	if got := classifyNotifyOrigin(0, pid); got != notifyUnknown {
		t.Fatalf("missing tracee origin = %s, want unknown", notifyOriginNames[got])
	}
}

func TestOnlyOuterSysinfoUsesVirtualView(t *testing.T) {
	for origin := notifyOuter; origin < notifyOriginCount; origin++ {
		if got := handleSysinfoOrigin(origin); got != (origin == notifyOuter) {
			t.Errorf("origin %s: handle = %t", notifyOriginNames[origin], got)
		}
	}
}
