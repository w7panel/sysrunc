package oci

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	specs "github.com/opencontainers/runtime-spec/specs-go"
)

// PrepareNestedSysfs uses the enclosing container's sysfs for a privileged
// Pod sandbox inside a user namespace. The inner OCI runtime cannot create a
// writable sysfs there, even though it can bind the already mounted tree.
// Only a writable sysfs mount is rewritten; ordinary readonly mounts retain
// the upstream runtime's behavior.
func PrepareNestedSysfs(spec *specs.Spec) (bool, error) {
	data, err := os.ReadFile("/proc/self/uid_map")
	if err != nil {
		return false, fmt.Errorf("read runtime UID map: %w", err)
	}
	return prepareNestedSysfsWithUIDMap(spec, string(data))
}

func prepareNestedSysfsWithUIDMap(spec *specs.Spec, uidMap string) (bool, error) {
	fields := strings.Fields(uidMap)
	if len(fields) < 3 {
		return false, fmt.Errorf("invalid runtime UID map %q", uidMap)
	}
	inside, err := strconv.ParseUint(fields[0], 10, 32)
	if err != nil {
		return false, fmt.Errorf("parse runtime UID map: %w", err)
	}
	outside, err := strconv.ParseUint(fields[1], 10, 32)
	if err != nil {
		return false, fmt.Errorf("parse runtime UID map: %w", err)
	}
	if inside == 0 && outside == 0 {
		return false, nil
	}
	changed := false
	for i := range spec.Mounts {
		mount := &spec.Mounts[i]
		if mount.Type != "sysfs" || filepath.Clean(mount.Destination) != "/sys" {
			continue
		}
		readonly := false
		for _, option := range mount.Options {
			if option == "ro" {
				readonly = true
			}
		}
		if readonly {
			continue
		}
		*mount = specs.Mount{
			Destination: "/sys", Source: "/sys", Type: "bind",
			Options: []string{"rbind", "ro", "nosuid", "nodev", "noexec"},
		}
		changed = true
	}
	return changed, nil
}
