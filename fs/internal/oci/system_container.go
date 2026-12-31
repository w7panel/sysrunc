package oci

import (
	"fmt"
	"os"

	specs "github.com/opencontainers/runtime-spec/specs-go"
	"golang.org/x/sys/unix"
)

// ViewOnlyAnnotation 是 OCI prep 从可信安装标记生成的内部模式。
const ViewOnlyAnnotation = "sysrunc.io/fs-view-only"

func SystemContainerEnabled(spec *specs.Spec) bool {
	return spec.Annotations[FSAnnotation] == "true" && spec.Annotations[ViewOnlyAnnotation] != "true" && !systemContainerSandbox(spec)
}

// ValidateSystemContainer fails closed before any bundle or host-side changes.
// 用户命名空间可选；显式配置时仍校验其映射，应用保持私有 cgroup namespace。
func ValidateSystemContainer(spec *specs.Spec) error {
	if _, ok := spec.Annotations["sysrunc.io/system-container"]; ok {
		return fmt.Errorf("use sysrunc.io/fs instead of removed system-container annotation")
	}
	if _, ok := spec.Annotations["sysrunc.io/nested-system-container"]; ok {
		return fmt.Errorf("obsolete internal nested-system-container annotation is forbidden")
	}
	raw, exists := spec.Annotations[FSAnnotation]
	if exists && raw != "false" && raw != "true" {
		return fmt.Errorf("%s must be true or false", FSAnnotation)
	}
	if raw != "true" {
		if spec.Annotations[liteSystemdCgroupAnnotation] != "" {
			return fmt.Errorf("systemd cgroup preparation requires explicit system-container opt-in")
		}
		return nil
	}
	if spec.Process == nil || spec.Linux == nil {
		return fmt.Errorf("system-container requires process and linux specs")
	}
	userns, cgroupns := false, false
	for _, ns := range spec.Linux.Namespaces {
		if ns.Type == specs.UserNamespace {
			userns = true
			if ns.Path != "" {
				f, err := os.Open(ns.Path)
				if err != nil {
					return fmt.Errorf("open user namespace: %w", err)
				}
				defer f.Close()
				kind, err := unix.IoctlRetInt(int(f.Fd()), unix.NS_GET_NSTYPE)
				if err != nil || kind != unix.CLONE_NEWUSER {
					return fmt.Errorf("invalid user namespace path")
				}
				target, err := f.Stat()
				if err != nil {
					return err
				}
				for _, host := range []string{"/proc/self/ns/user", "/proc/1/ns/user"} {
					current, err := os.Stat(host)
					if err != nil {
						return err
					}
					if os.SameFile(target, current) {
						return fmt.Errorf("system-container cannot reuse runtime or host user namespace")
					}
				}
			}
		}
		if ns.Type == specs.CgroupNamespace && ns.Path == "" {
			cgroupns = true
		}
	}
	if (!cgroupns && spec.Annotations[ViewOnlyAnnotation] != "true" && !systemContainerSandbox(spec)) || (userns && (!isolatedMappings(spec.Linux.UIDMappings) || !isolatedMappings(spec.Linux.GIDMappings))) {
		return fmt.Errorf("system-container requires a private cgroup namespace and valid isolated mappings when a user namespace is configured")
	}
	return nil
}

func isolatedMappings(mappings []specs.LinuxIDMapping) bool {
	if len(mappings) == 0 {
		return false
	}
	root := false
	for _, m := range mappings {
		if m.Size == 0 || m.HostID == 0 || uint64(m.HostID)+uint64(m.Size) > 1<<32 {
			return false
		}
		if m.ContainerID == 0 {
			root = true
		}
	}
	return root
}

// CRI applies Pod annotations to pause sandboxes too. They establish the Pod
// user namespace but do not run system workloads or receive cgroup delegation.
func systemContainerSandbox(spec *specs.Spec) bool {
	return spec.Annotations["io.kubernetes.cri.container-type"] == "sandbox"
}
