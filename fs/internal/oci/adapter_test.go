package oci

import (
	"os"
	"reflect"
	"testing"

	specs "github.com/opencontainers/runtime-spec/specs-go"
)

func TestAddSeccompTrapsAcceptsExactNotificationPolicy(t *testing.T) {
	profile := FSNotifyProfile()
	spec := &specs.Spec{Linux: &specs.Linux{Seccomp: profile}}
	if err := AddSeccompTraps(spec); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(profile, FSNotifyProfile()) {
		t.Fatalf("generated profile changed: %+v", profile)
	}
	profile.Syscalls[0].Action = specs.ActErrno
	if err := AddSeccompTraps(spec); err == nil {
		t.Fatal("accepted a foreign listener profile")
	}
}

func TestAddSeccompTrapsKeepsRestrictedReadRule(t *testing.T) {
	spec := &specs.Spec{Linux: &specs.Linux{Seccomp: &specs.LinuxSeccomp{
		DefaultAction: specs.ActErrno,
		Syscalls: []specs.LinuxSyscall{
			{Names: []string{"openat"}, Action: specs.ActAllow, Args: []specs.LinuxSeccompArg{{Index: 0, Value: 1, Op: specs.OpEqualTo}}},
			{Names: []string{"mount", "read"}, Action: specs.ActErrno},
		},
	}}}
	if err := AddSeccompTraps(spec); err != nil {
		t.Fatal(err)
	}
	var openatRestricted, mountRestricted bool
	for _, rule := range spec.Linux.Seccomp.Syscalls {
		for _, name := range rule.Names {
			if name == "openat" && rule.Action == specs.ActAllow && len(rule.Args) == 1 {
				openatRestricted = true
			}
			if name == "mount" && rule.Action == specs.ActErrno {
				mountRestricted = true
			}
		}
	}
	if !openatRestricted || !mountRestricted {
		t.Fatalf("rules were not preserved and augmented: %+v", spec.Linux.Seccomp.Syscalls)
	}
}

func TestProcessStartTimeOfSelf(t *testing.T) {
	start, err := ProcessStartTime(os.Getpid())
	if err != nil || start == 0 {
		t.Fatalf("start time = %d, error = %v", start, err)
	}
}
