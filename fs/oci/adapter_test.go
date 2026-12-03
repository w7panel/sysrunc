package oci

import (
	"os"
	"testing"

	specs "github.com/opencontainers/runtime-spec/specs-go"
)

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
	var openatRestricted, mountNotify bool
	for _, rule := range spec.Linux.Seccomp.Syscalls {
		for _, name := range rule.Names {
			if name == "openat" && rule.Action == specs.ActAllow && len(rule.Args) == 1 {
				openatRestricted = true
			}
			if name == "mount" && rule.Action == specs.ActNotify {
				mountNotify = true
			}
		}
	}
	if !openatRestricted || !mountNotify {
		t.Fatalf("rules were not preserved and augmented: %+v", spec.Linux.Seccomp.Syscalls)
	}
}

func TestProcessStartTimeOfSelf(t *testing.T) {
	start, err := ProcessStartTime(os.Getpid())
	if err != nil || start == 0 {
		t.Fatalf("start time = %d, error = %v", start, err)
	}
}
