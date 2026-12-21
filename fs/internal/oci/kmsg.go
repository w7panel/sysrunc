package oci

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/opencontainers/runtime-spec/specs-go"
)

// Nested kubelet probes /dev/kmsg even when running in a user namespace.
// The host kernel log is not exposed to the container; sys-container Pods
// receive the harmless /dev/null device at that path, as with Sysbox.
func ensureKmsgShim(spec *specs.Spec) {
	for _, mount := range spec.Mounts {
		if filepath.Clean(mount.Destination) == "/dev/kmsg" {
			return
		}
	}
	spec.Mounts = append(spec.Mounts, specs.Mount{
		Destination: "/dev/kmsg",
		Source:      "/dev/null",
		Type:        "bind",
		Options:     []string{"bind", "rprivate"},
	})
}

// The /dev/null kmsg shim lets nested kubelet open the path without exposing
// the host log, but journald cannot add /dev/null to epoll. Keep the shim for
// kubelet writers and tell systemd not to read kernel messages from it.
func prepareJournaldKmsgConfig(spec *specs.Spec, bundle string) error {
	directory := filepath.Join(bundle, "sysrunc-journald.conf.d")
	config := filepath.Join(directory, "90-sysrunc-kmsg.conf")
	destination := "/etc/systemd/journald.conf.d/90-sysrunc-kmsg.conf"
	shim := false
	for _, mount := range spec.Mounts {
		mountDestination := filepath.Clean(mount.Destination)
		if mountDestination == destination {
			if filepath.Clean(mount.Source) == filepath.Clean(config) {
				return nil
			}
			return fmt.Errorf("cannot configure journald: OCI spec already mounts %s", destination)
		}
		if mountDestination == "/dev/kmsg" && filepath.Clean(mount.Source) == "/dev/null" {
			shim = true
		}
	}
	if !shim {
		return nil
	}
	if err := os.MkdirAll(directory, 0755); err != nil {
		return fmt.Errorf("create journald config directory: %w", err)
	}
	if err := os.WriteFile(config, []byte("[Journal]\nReadKMsg=no\n"), 0644); err != nil {
		return fmt.Errorf("write journald config: %w", err)
	}
	spec.Mounts = append(spec.Mounts, specs.Mount{
		Destination: destination,
		Source:      config,
		Type:        "bind",
		Options:     []string{"bind", "ro", "rprivate"},
	})
	return nil
}
