package fsPolicy

import (
	"fmt"
	"reflect"

	specs "github.com/opencontainers/runtime-spec/specs-go"
)

const (
	ListenerPath = "/run/sysrunc/sysfs-seccomp.sock"
)

var trapNames = []string{"sysinfo"}

const MountSysinfoScenario = "mount-sysinfo"
const SysinfoOnlyScenario = "sysinfo-only"

func trapNamesForScenario(scenario string) ([]string, error) {
	switch scenario {
	case "", "normal", SysinfoOnlyScenario:
		return trapNames, nil
	default:
		return nil, fmt.Errorf("unsupported FS seccomp scenario %q", scenario)
	}
}

// NotifyProfile is the notification policy for an otherwise unrestricted OCI spec.
func NotifyProfile() *specs.LinuxSeccomp {
	profile, _ := NotifyProfileForScenario("normal")
	return profile
}

func NotifyProfileForScenario(scenario string) (*specs.LinuxSeccomp, error) {
	names, err := trapNamesForScenario(scenario)
	if err != nil {
		return nil, err
	}
	profile := &specs.LinuxSeccomp{DefaultAction: specs.ActAllow, ListenerPath: ListenerPath}
	for _, name := range names {
		profile.Syscalls = append(profile.Syscalls, specs.LinuxSyscall{Names: []string{name}, Action: specs.ActNotify})
	}
	return profile, nil
}

// AddTraps preserves restrictions from an existing OCI profile while routing
// supported syscalls to the FS notification listener.
func AddTraps(spec *specs.Spec) error {
	return AddTrapsForScenario(spec, "normal")
}

func AddTrapsForScenario(spec *specs.Spec, scenario string) error {
	names, err := trapNamesForScenario(scenario)
	if err != nil {
		return err
	}
	if spec.Linux == nil {
		spec.Linux = &specs.Linux{}
	}
	if spec.Linux.Seccomp == nil {
		spec.Linux.Seccomp = &specs.LinuxSeccomp{DefaultAction: specs.ActAllow}
	}
	profile := spec.Linux.Seccomp
	if profile.DefaultAction == specs.ActNotify {
		return fmt.Errorf("FS conflicts with OCI seccomp default notify action")
	}
	for _, rule := range profile.Syscalls {
		if rule.Action == specs.ActNotify && profile.ListenerPath == "" {
			return fmt.Errorf("FS conflicts with existing OCI seccomp notify rule")
		}
	}
	if profile.ListenerPath != "" {
		expected, _ := NotifyProfileForScenario(scenario)
		if reflect.DeepEqual(profile, expected) {
			return nil
		}
		return fmt.Errorf("FS conflicts with OCI seccomp listener %q", profile.ListenerPath)
	}
	traps := make(map[string]bool, len(names))
	for _, name := range names {
		traps[name] = canNotifySyscall(profile, name)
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
	for _, name := range names {
		if traps[name] {
			rules = append(rules, specs.LinuxSyscall{Names: []string{name}, Action: specs.ActNotify})
		}
	}
	profile.Syscalls = rules
	profile.ListenerPath = ListenerPath
	return nil
}

func canNotifySyscall(profile *specs.LinuxSeccomp, name string) bool {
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
