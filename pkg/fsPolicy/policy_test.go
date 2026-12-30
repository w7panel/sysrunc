package fsPolicy

import (
	specs "github.com/opencontainers/runtime-spec/specs-go"
	"reflect"
	"testing"
)

func TestAddTrapsPreservesRestrictions(t *testing.T) {
	for _, name := range trapNames {
		for _, action := range []specs.LinuxSeccompAction{specs.ActErrno, specs.ActKill, specs.ActAllow} {
			t.Run(name+"/"+string(action), func(t *testing.T) {
				rule := specs.LinuxSyscall{Names: []string{name}, Action: action}
				if action == specs.ActAllow {
					rule.Args = []specs.LinuxSeccompArg{{Index: 0, Value: 1, Op: specs.OpEqualTo}}
				}
				profile := &specs.LinuxSeccomp{DefaultAction: specs.ActAllow, Syscalls: []specs.LinuxSyscall{rule}}
				spec := &specs.Spec{Linux: &specs.Linux{Seccomp: profile}}
				if err := AddTraps(spec); err != nil {
					t.Fatal(err)
				}
				found := false
				for _, got := range profile.Syscalls {
					for _, n := range got.Names {
						if n == name {
							if !reflect.DeepEqual(got, rule) {
								t.Fatalf("restriction replaced: %+v", got)
							}
							found = true
						}
					}
				}
				if !found {
					t.Fatal("restriction removed")
				}
			})
		}
	}
}

func TestAddTrapsPreservesDefaultDeny(t *testing.T) {
	profile := &specs.LinuxSeccomp{DefaultAction: specs.ActErrno, Syscalls: []specs.LinuxSyscall{{Names: []string{"openat", "read"}, Action: specs.ActAllow}}}
	spec := &specs.Spec{Linux: &specs.Linux{Seccomp: profile}}
	if err := AddTraps(spec); err != nil {
		t.Fatal(err)
	}
	if profile.DefaultAction != specs.ActErrno {
		t.Fatal("default restriction changed")
	}
	for _, rule := range profile.Syscalls {
		if rule.Action == specs.ActNotify && !reflect.DeepEqual(rule.Names, []string{"sysinfo"}) {
			t.Fatalf("default-denied syscall became notify: %+v", rule)
		}
	}
}

func TestAddTrapsPlainAndForeignListener(t *testing.T) {
	spec := &specs.Spec{}
	if err := AddTraps(spec); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(spec.Linux.Seccomp, NotifyProfile()) {
		t.Fatal("missing notification policy")
	}
	spec.Linux.Seccomp.ListenerPath = "/other.sock"
	if err := AddTraps(spec); err == nil {
		t.Fatal("accepted conflicting listener")
	}
}

func TestMountSysinfoScenarioRejected(t *testing.T) {
	spec := &specs.Spec{}
	if err := AddTrapsForScenario(spec, MountSysinfoScenario); err == nil {
		t.Fatal("accepted obsolete mount-sysinfo scenario")
	}
	if err := AddTrapsForScenario(&specs.Spec{}, "unknown"); err == nil {
		t.Fatal("accepted unsupported scenario")
	}
}

func TestSysinfoOnlyScenario(t *testing.T) {
	spec := &specs.Spec{}
	if err := AddTrapsForScenario(spec, SysinfoOnlyScenario); err != nil {
		t.Fatal(err)
	}
	want := &specs.LinuxSeccomp{
		DefaultAction: specs.ActAllow,
		ListenerPath:  ListenerPath,
		Syscalls:      []specs.LinuxSyscall{{Names: []string{"sysinfo"}, Action: specs.ActNotify}},
	}
	if !reflect.DeepEqual(spec.Linux.Seccomp, want) {
		t.Fatalf("unexpected sysinfo-only policy: %+v", spec.Linux.Seccomp)
	}
	if err := AddTrapsForScenario(spec, SysinfoOnlyScenario); err != nil {
		t.Fatalf("scenario is not idempotent: %v", err)
	}
	if err := AddTrapsForScenario(spec, MountSysinfoScenario); err == nil {
		t.Fatal("accepted conflicting scenario")
	}
	if !reflect.DeepEqual(NotifyProfile(), want) {
		t.Fatal("default profile must only notify sysinfo")
	}
}

func TestAddTrapsRejectsForeignNotification(t *testing.T) {
	for _, profile := range []*specs.LinuxSeccomp{
		{DefaultAction: specs.ActNotify},
		{DefaultAction: specs.ActAllow, Syscalls: []specs.LinuxSyscall{{Names: []string{"mount"}, Action: specs.ActNotify}}},
	} {
		spec := &specs.Spec{Linux: &specs.Linux{Seccomp: profile}}
		if err := AddTraps(spec); err == nil {
			t.Fatalf("accepted foreign notification: %+v", profile)
		}
	}
}
