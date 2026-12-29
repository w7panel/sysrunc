// Package oci contains the runtime-independent side of the Sysrunc FS OCI
// integration. It only consumes the OCI spec, process identity, and FS RPC.
package oci

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	specs "github.com/opencontainers/runtime-spec/specs-go"
	fsPolicy "github.com/w7panel/sysrunc/pkg/fsPolicy"
	pb "github.com/w7panel/sysrunc/pkg/ipc/api/fs/v1"
	grpc "github.com/w7panel/sysrunc/pkg/ipc/sysruncFsGrpc"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	FSAnnotation     = "sysrunc.io/fs"
	TickerAnnotation = "sysrunc.io/ticker"
	ListenerPath     = fsPolicy.ListenerPath
)

func FSNotifyProfile() *specs.LinuxSeccomp { return fsPolicy.NotifyProfile() }

func Enabled(spec *specs.Spec) bool {
	// pause 不运行应用；视图模式不为 sandbox 创建额外 FUSE 会话。
	return spec.Annotations[FSAnnotation] == "true" &&
		!(spec.Annotations[ViewOnlyAnnotation] == "true" && systemContainerSandbox(spec))
}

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

// AddSeccompTraps applies the shared FS notification policy.
func AddSeccompTraps(spec *specs.Spec) error { return fsPolicy.AddTraps(spec) }

func AddSeccompTrapsForScenario(spec *specs.Spec, scenario string) error {
	return fsPolicy.AddTrapsForScenario(spec, scenario)
}

func PreRegister(spec *specs.Spec, id string) error {
	data := &pb.PreRegisterRequest{Id: id}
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
	data := &pb.RegisterRequest{
		Id: id, InitPid: int32(pid), InitStartTime: startTime,
		UidFirst: int32(uid), UidSize: int32(size), GidFirst: int32(gid), GidSize: int32(size),
		Ticker: spec.Annotations[TickerAnnotation] == "true", Ctime: timestamppb.New(time.Now().UTC()),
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
	special, err := grpc.DecodeSpecialMounts(SpecialMounts(spec))
	if err != nil {
		return err
	}
	data := &pb.MountRequest{Id: id, InitPid: int32(pid), FuseEnabled: fuseEnabled, SpecialMounts: special}
	if !fuseEnabled && special == nil {
		return nil
	}
	startTime, err := ProcessStartTime(pid)
	if err != nil {
		return fmt.Errorf("read OCI init identity before FS mount: %w", err)
	}
	data.InitStartTime = startTime
	if fuseEnabled && spec.Linux != nil {
		data.Sysctl = spec.Linux.Sysctl
	}
	if err := grpc.SendContainerMount(data); err != nil {
		return err
	}
	if fuseEnabled && spec.Root != nil && spec.Root.Readonly {
		data.RootReadonly = true
		data.SpecialMounts = nil
		data.Sysctl = nil
		return grpc.SendContainerMount(data)
	}
	return nil
}

func Unregister(id string, pid int, startTime uint64) error {
	return grpc.SendContainerUnregistration(&pb.UnregisterRequest{Id: id, InitPid: int32(pid), InitStartTime: startTime})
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
