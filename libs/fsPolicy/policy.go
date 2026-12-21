package fsPolicy

import (
	"fmt"
	"reflect"

	specs "github.com/opencontainers/runtime-spec/specs-go"
)

const (
	ListenerPath = "/run/sysrunc/sysfs-seccomp.sock"
	ProfileName  = "sysrunc-fs.json"
)

var trapNames = []string{"mount", "umount2", "sysinfo", "openat", "openat2", "statx", "getdents64"}

// NotifyProfile is the localhost profile installed under the kubelet root.
func NotifyProfile() *specs.LinuxSeccomp {
	profile := &specs.LinuxSeccomp{DefaultAction: specs.ActAllow, ListenerPath: ListenerPath}
	for _, name := range trapNames {
		profile.Syscalls = append(profile.Syscalls, specs.LinuxSyscall{Names: []string{name}, Action: specs.ActNotify})
	}
	return profile
}

// AddTraps preserves restrictions from an existing OCI profile while routing
// supported syscalls to the FS notification listener.
func AddTraps(spec *specs.Spec) error {
	if spec.Linux == nil {
		spec.Linux = &specs.Linux{}
	}
	if spec.Linux.Seccomp == nil {
		spec.Linux.Seccomp = &specs.LinuxSeccomp{DefaultAction: specs.ActAllow}
	}
	profile := spec.Linux.Seccomp
	if profile.ListenerPath != "" {
		if reflect.DeepEqual(profile, NotifyProfile()) {
			return nil
		}
		return fmt.Errorf("FS conflicts with OCI seccomp listener %q", profile.ListenerPath)
	}
	traps := map[string]bool{"mount": true, "umount2": true, "sysinfo": true}
	for _, name := range []string{"openat", "openat2", "statx", "getdents64"} {
		traps[name] = canNotifyReadSyscall(profile, name)
	}
	var rules []specs.LinuxSyscall
	for _, rule := range profile.Syscalls {
		var keep []string
		for _, name := range rule.Names {
			if !traps[name] {
				keep = append(keep, name)
			}
		}
		if len(keep) != 0 {
			rule.Names = keep
			rules = append(rules, rule)
		}
	}
	for _, name := range trapNames {
		if traps[name] {
			rules = append(rules, specs.LinuxSyscall{Names: []string{name}, Action: specs.ActNotify})
		}
	}
	profile.Syscalls = rules
	profile.ListenerPath = ListenerPath
	return nil
}

func canNotifyReadSyscall(profile *specs.LinuxSeccomp, name string) bool {
	found := false
	for _, rule := range profile.Syscalls {
		for _, syscallName := range rule.Names {
			if syscallName != name {
				continue
			}
			found = true
			if rule.Action != specs.ActAllow || len(rule.Args) != 0 {
				return false
			}
		}
	}
	return found || profile.DefaultAction == specs.ActAllow
}
