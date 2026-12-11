// Package oci contains the runtime-independent side of the Sysrunc FS OCI
// integration. It only consumes the OCI spec, process identity, and FS RPC.
package oci

import (
	"fmt"
	"os"
	"reflect"
	"strconv"
	"strings"
	"time"

	specs "github.com/opencontainers/runtime-spec/specs-go"
	grpc "github.com/w7panel/sysrunc/ipc/sysruncFsGrpc"
)

const (
	FSAnnotation       = "sysrunc.io/fs"
	TickerAnnotation   = "sysrunc.io/ticker"
	ListenerPath       = "/run/sysrunc/sysfs-seccomp.sock"
	SeccompProfileName = "sysrunc-fs.json"
)

var fsTrapNames = []string{"mount", "umount2", "sysinfo", "openat", "openat2", "statx", "getdents64"}

// FSNotifyProfile is the opt-in localhost profile written by sysrunc-fs.
// Its allow default makes every read-path syscall safe to notify.
func FSNotifyProfile() *specs.LinuxSeccomp {
	profile := &specs.LinuxSeccomp{DefaultAction: specs.ActAllow, ListenerPath: ListenerPath}
	for _, name := range fsTrapNames {
		profile.Syscalls = append(profile.Syscalls, specs.LinuxSyscall{Names: []string{name}, Action: specs.ActNotify})
	}
	return profile
}

func Enabled(spec *specs.Spec) bool { return spec.Annotations[FSAnnotation] == "true" }

// AllowFuseDevice permits the device FS attaches after the OCI runtime has
// already configured the container's device cgroup.
func AllowFuseDevice(spec *specs.Spec) {
	if spec.Linux == nil {
		spec.Linux = &specs.Linux{}
	}
	if spec.Linux.Resources == nil {
		spec.Linux.Resources = &specs.LinuxResources{}
	}
	for _, rule := range spec.Linux.Resources.Devices {
		if rule.Allow && rule.Type == "c" && rule.Major != nil && rule.Minor != nil &&
			*rule.Major == 10 && *rule.Minor == 229 &&
			strings.Contains(rule.Access, "r") && strings.Contains(rule.Access, "w") {
			return
		}
	}
	major, minor := int64(10), int64(229)
	spec.Linux.Resources.Devices = append(spec.Linux.Resources.Devices, specs.LinuxDeviceCgroup{
		Allow: true, Type: "c", Major: &major, Minor: &minor, Access: "rwm",
	})
}

// AddSeccompTraps keeps OCI allow rules for read operations intact and routes
// only the syscalls supported by FS through standard seccomp notification.
func AddSeccompTraps(spec *specs.Spec) error {
	if spec.Linux == nil {
		spec.Linux = &specs.Linux{}
	}
	if spec.Linux.Seccomp == nil {
		spec.Linux.Seccomp = &specs.LinuxSeccomp{DefaultAction: specs.ActAllow}
	}
	profile := spec.Linux.Seccomp
	if profile.ListenerPath != "" {
		if reflect.DeepEqual(profile, FSNotifyProfile()) {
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
	for _, name := range fsTrapNames {
		enabled := traps[name]
		if enabled {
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

func PreRegister(spec *specs.Spec, id string) error {
	data := &grpc.ContainerData{Id: id}
	for _, ns := range spec.Linux.Namespaces {
		if ns.Type == specs.NetworkNamespace && ns.Path != "" {
			data.Netns = ns.Path
		}
	}
	return grpc.SendContainerPreRegistration(data)
}

func Register(spec *specs.Spec, id string, pid int, startTime uint64) error {
	uid, gid, size := 0, 0, 1<<16
	if len(spec.Linux.UIDMappings) != 0 || len(spec.Linux.GIDMappings) != 0 {
		if len(spec.Linux.UIDMappings) == 0 || len(spec.Linux.GIDMappings) == 0 {
			return fmt.Errorf("FS requires both UID and GID mappings")
		}
		uid, gid, size = int(spec.Linux.UIDMappings[0].HostID), int(spec.Linux.GIDMappings[0].HostID), int(spec.Linux.UIDMappings[0].Size)
	}
	data := &grpc.ContainerData{
		Id: id, InitPid: int32(pid), InitStartTime: startTime, Hostname: spec.Hostname,
		UidFirst: int32(uid), UidSize: int32(size), GidFirst: int32(gid), GidSize: int32(size),
		Ticker: spec.Annotations[TickerAnnotation] == "true", Ctime: time.Now().UTC(),
	}
	for _, path := range spec.Linux.ReadonlyPaths {
		if strings.HasPrefix(path, "/proc") {
			data.ProcRoPaths = append(data.ProcRoPaths, path)
		}
	}
	for _, path := range spec.Linux.MaskedPaths {
		if path == "/proc" || strings.HasPrefix(path, "/proc/") || path == "/sys" || strings.HasPrefix(path, "/sys/") {
			data.ProcMaskPaths = append(data.ProcMaskPaths, path)
		}
	}
	cgroup, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", pid))
	if err != nil {
		return err
	}
	data.CgroupData = string(cgroup)
	data.Pidns, err = os.Readlink(fmt.Sprintf("/proc/%d/ns/pid", pid))
	if err != nil {
		return err
	}
	return grpc.SendContainerRegistration(data)
}

func Mount(spec *specs.Spec, id string, pid int) error {
	fuseEnabled := Enabled(spec)
	data := &grpc.ContainerData{Id: id, InitPid: int32(pid), FuseEnabled: fuseEnabled, SpecialMounts: SpecialMounts(spec)}
	if !fuseEnabled && data.SpecialMounts == "" {
		return nil
	}
	if fuseEnabled && spec.Linux != nil {
		data.Sysctl = spec.Linux.Sysctl
	}
	if err := grpc.SendContainerMount(data); err != nil {
		return err
	}
	if fuseEnabled && spec.Root != nil && spec.Root.Readonly {
		data.RootReadonly = true
		data.SpecialMounts = ""
		data.Sysctl = nil
		return grpc.SendContainerMount(data)
	}
	return nil
}

func Unregister(id string) error {
	return grpc.SendContainerUnregistration(&grpc.ContainerData{Id: id})
}

// ProcessStartTime is field 22 in /proc/pid/stat. The parenthesized process
// name may contain spaces and ')' characters, so split only after its last ')'.
func ProcessStartTime(pid int) (uint64, error) {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0, err
	}
	end := strings.LastIndexByte(string(data), ')')
	if end < 0 {
		return 0, fmt.Errorf("malformed process stat for pid %d", pid)
	}
	fields := strings.Fields(string(data[end+1:]))
	if len(fields) <= 19 {
		return 0, fmt.Errorf("short process stat for pid %d", pid)
	}
	return strconv.ParseUint(fields[19], 10, 64)
}
