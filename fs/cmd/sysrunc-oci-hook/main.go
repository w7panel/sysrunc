// sysrunc-oci-hook is an OCI prestart hook for unmodified runtimes. It reads
// the OCI state on stdin and registers the paused container with Sysrunc FS.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	specs "github.com/opencontainers/runtime-spec/specs-go"
	"github.com/w7panel/sysrunc/fs/internal/oci"
	"github.com/w7panel/sysrunc/fs/internal/shimproxy"
	"golang.org/x/sys/unix"
)

func main() {
	if err := run(os.Stdin, os.Args[1:]...); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type fsOps struct {
	registerProxy func(int) error
	recoverShim   func(*specs.Spec, int) error
	preRegister   func(*specs.Spec, string) error
	register      func(*specs.Spec, string, int, uint64) error
	mount         func(*specs.Spec, string, int) error
	unregister    func(string, int, uint64) error
}

func run(input io.Reader, args ...string) error {
	return runWithOps(input, fsOps{
		recoverShim:   recoverInnerShim,
		registerProxy: shimproxy.RegisterOuter,
		preRegister:   oci.PreRegister,
		register:      oci.Register,
		mount:         oci.Mount,
		unregister:    oci.Unregister,
	}, args...)
}

func runWithOps(input io.Reader, ops fsOps, args ...string) error {
	var state specs.State
	if err := json.NewDecoder(input).Decode(&state); err != nil {
		return fmt.Errorf("read OCI state: %w", err)
	}
	if state.ID == "" || state.Pid <= 0 || !filepath.IsAbs(state.Bundle) {
		return fmt.Errorf("invalid OCI hook state")
	}
	data, err := os.ReadFile(filepath.Join(state.Bundle, "config.json"))
	if err != nil {
		return fmt.Errorf("read OCI spec: %w", err)
	}
	var spec specs.Spec
	if err := json.Unmarshal(data, &spec); err != nil {
		return fmt.Errorf("decode OCI spec: %w", err)
	}
	if err := oci.ValidateSystemContainer(&spec); err != nil {
		return err
	}
	fsEnabled := oci.Enabled(&spec)
	if !fsEnabled && oci.SpecialMounts(&spec) == "" && !oci.SystemdCgroupPrepared(&spec) {
		return nil
	}
	if fsEnabled && spec.Linux == nil {
		return fmt.Errorf("FS container requires Linux spec")
	}
	if len(args) == 1 && args[0] == "--recover-shim" {
		if spec.Annotations[shimproxy.Annotation] != "true" ||
			spec.Annotations["io.kubernetes.cri.container-name"] != "k3s-server" || !fsEnabled {
			return fmt.Errorf("shim recovery requires an opted-in K3s FS container")
		}
		if ops.recoverShim == nil {
			return fmt.Errorf("shim recovery unavailable")
		}
		return ops.recoverShim(&spec, state.Pid)
	}
	if len(args) == 1 && args[0] == "--mount" {
		if err := ops.mount(&spec, state.ID, state.Pid); err != nil {
			return fmt.Errorf("mount FS into OCI container: %w", err)
		}
		return nil
	}
	if len(args) != 0 {
		return fmt.Errorf("unknown OCI hook arguments: %v", args)
	}
	if oci.SystemdCgroupPrepared(&spec) {
		if err := delegateNestedCgroup(&spec, state.Pid); err != nil {
			return fmt.Errorf("delegate nested cgroup: %w", err)
		}
	}
	if !fsEnabled {
		return nil
	}
	registered := false
	if fsEnabled {
		startTime, err := oci.ProcessStartTime(state.Pid)
		if err != nil {
			return fmt.Errorf("read OCI init identity: %w", err)
		}
		if err := ops.preRegister(&spec, state.ID); err != nil {
			return err
		}
		defer func() {
			if !registered {
				_ = ops.unregister(state.ID, state.Pid, startTime)
			}
		}()
		if err := ops.register(&spec, state.ID, state.Pid, startTime); err != nil {
			return fmt.Errorf("register OCI container with FS: %w", err)
		}
	}
	if spec.Annotations[shimproxy.Annotation] == "true" && spec.Annotations[oci.ViewOnlyAnnotation] != "true" && spec.Annotations["io.kubernetes.cri.container-name"] == "k3s-server" {
		if ops.registerProxy != nil {
			if err := ops.registerProxy(state.Pid); err != nil {
				return fmt.Errorf("register proxy identity: %w", err)
			}
		}
	}
	registered = true
	return nil
}

// A nested K3s process must leave the delegated cgroup before it enables
// domain controllers below /sys/fs/cgroup. The bundled runtime does this in
// libcontainer; the adapter performs the same operation from its prestart hook.
func delegateNestedCgroup(spec *specs.Spec, pid int) error {
	if spec.Linux == nil || spec.Process == nil {
		return fmt.Errorf("nested container lacks Linux or process configuration")
	}
	hasCgroupNS, hasWritableCgroup := false, false
	for _, ns := range spec.Linux.Namespaces {
		if ns.Type == specs.CgroupNamespace {
			hasCgroupNS = true
		}
	}
	for _, mount := range spec.Mounts {
		if (mount.Type != "cgroup" && mount.Type != "cgroup2") || filepath.Clean(mount.Destination) != "/sys/fs/cgroup" {
			continue
		}
		hasWritableCgroup = true
		for _, option := range mount.Options {
			if option == "ro" {
				hasWritableCgroup = false
			}
		}
	}
	if !hasCgroupNS || !hasWritableCgroup {
		return nil
	}
	var fs unix.Statfs_t
	if err := unix.Statfs("/sys/fs/cgroup", &fs); err != nil {
		return err
	}
	if fs.Type != unix.CGROUP2_SUPER_MAGIC {
		return nil
	}
	owner := int(spec.Process.User.UID)
	if len(spec.Linux.UIDMappings) != 0 {
		mapped := false
		for _, mapping := range spec.Linux.UIDMappings {
			if spec.Process.User.UID >= mapping.ContainerID && spec.Process.User.UID-mapping.ContainerID < mapping.Size {
				owner = int(mapping.HostID + spec.Process.User.UID - mapping.ContainerID)
				mapped = true
				break
			}
		}
		if !mapped {
			return fmt.Errorf("container UID %d has no host mapping", spec.Process.User.UID)
		}
	}
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", pid))
	if err != nil {
		return err
	}
	path := strings.TrimSpace(string(data))
	if !strings.HasPrefix(path, "0::/") || strings.Contains(path, "\n") {
		return fmt.Errorf("unexpected unified cgroup %q", path)
	}
	rel := strings.TrimPrefix(path, "0::/")
	if rel == "" || filepath.Clean(rel) != rel || strings.HasPrefix(rel, "../") {
		return fmt.Errorf("invalid container cgroup %q", path)
	}
	return createNestedInitScope(filepath.Join("/sys/fs/cgroup", rel, "init.scope"), owner, pid)
}

func createNestedInitScope(path string, owner, pid int) error {
	if err := os.Mkdir(path, 0o755); err != nil && !os.IsExist(err) {
		return err
	}
	if err := os.Chown(path, owner, -1); err != nil {
		return err
	}
	for _, name := range []string{"cgroup.procs", "cgroup.threads", "cgroup.subtree_control"} {
		if err := os.Chown(filepath.Join(path, name), owner, -1); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return os.WriteFile(filepath.Join(path, "cgroup.procs"), []byte(strconv.Itoa(pid)), 0o644)
}
