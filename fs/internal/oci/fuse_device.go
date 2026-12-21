package oci

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/opencontainers/runtime-spec/specs-go"
)

const fuseDevicePath = "/dev/fuse"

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
	// A bind mount supplies the device node. Declaring the same path in
	// linux.devices makes youki attempt mknod over that mount and fail EEXIST.
	devices := spec.Linux.Devices[:0]
	for _, device := range spec.Linux.Devices {
		if filepath.Clean(device.Path) != fuseDevicePath {
			devices = append(devices, device)
		}
	}
	spec.Linux.Devices = devices
	AllowFuseDevice(spec)
	return nil
}

// PrepareRootfsDevice makes /dev/fuse available to rootfs-only containers.
// FS-enabled containers receive the device from the FS mount helper instead.
func PrepareRootfsDevice(spec *specs.Spec, source string) error {
	return ensureFuseDevice(spec, source)
}
