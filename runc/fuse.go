package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/opencontainers/runtime-spec/specs-go"
)

const (
	fuseDevicePath  = "/dev/fuse"
	fuseDeviceMajor = int64(10)
	fuseDeviceMinor = int64(229)
)

// ensureFuseDevice keeps the rootfs-only container path working when FS is
// disabled. FS-enabled containers receive the device at FS's pre-mount stage.
func ensureFuseDevice(spec *specs.Spec, source string) error {
	if spec.Linux == nil {
		spec.Linux = &specs.Linux{}
	}
	hasMount := false
	for _, mount := range spec.Mounts {
		if filepath.Clean(mount.Destination) == fuseDevicePath {
			hasMount = true
			break
		}
	}
	if !hasMount {
		info, err := os.Stat(source)
		if err != nil {
			return fmt.Errorf("FS mode requires host %s: %w", source, err)
		}
		if info.Mode()&os.ModeCharDevice == 0 {
			return fmt.Errorf("FS mode requires host %s to be a character device", source)
		}
		spec.Mounts = append(spec.Mounts, specs.Mount{
			Destination: fuseDevicePath,
			Source:      source,
			Type:        "bind",
			Options:     []string{"rbind", "rprivate"},
		})
	}
	hasDevice := false
	for _, device := range spec.Linux.Devices {
		if filepath.Clean(device.Path) == fuseDevicePath {
			hasDevice = true
			break
		}
	}
	if !hasDevice {
		mode := os.FileMode(0o666)
		spec.Linux.Devices = append(spec.Linux.Devices, specs.LinuxDevice{
			Path: fuseDevicePath, Type: "c", Major: fuseDeviceMajor, Minor: fuseDeviceMinor,
			FileMode: &mode,
		})
	}
	allowFuseDevice(spec)
	return nil
}

// allowFuseDevice configures the device cgroup before the container starts.
// FS creates and mounts /dev/fuse after the container's rootfs is ready.
func allowFuseDevice(spec *specs.Spec) {
	if spec.Linux == nil {
		spec.Linux = &specs.Linux{}
	}
	if spec.Linux.Resources == nil {
		spec.Linux.Resources = &specs.LinuxResources{}
	}
	for _, rule := range spec.Linux.Resources.Devices {
		if rule.Allow && rule.Type == "c" && rule.Major != nil && rule.Minor != nil &&
			*rule.Major == fuseDeviceMajor && *rule.Minor == fuseDeviceMinor &&
			strings.Contains(rule.Access, "r") && strings.Contains(rule.Access, "w") {
			return
		}
	}
	major, minor := fuseDeviceMajor, fuseDeviceMinor
	spec.Linux.Resources.Devices = append(spec.Linux.Resources.Devices, specs.LinuxDeviceCgroup{
		Allow: true, Type: "c", Major: &major, Minor: &minor, Access: "rwm",
	})
}
