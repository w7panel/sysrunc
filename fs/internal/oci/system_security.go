package oci

import (
	"fmt"
	"sort"
	"strings"

	specs "github.com/opencontainers/runtime-spec/specs-go"
	"github.com/w7panel/sysrunc/pkg/capability"
)

// PrepareSystemContainer 在显式 FS 开关和配置校验通过后应用系统容器策略。
// 用户命名空间可选；仅 rootfs 不开启此策略。
func PrepareSystemContainer(spec *specs.Spec) error {
	if err := ValidateSystemContainer(spec); err != nil {
		return err
	}
	if !SystemContainerEnabled(spec) {
		return nil
	}
	caps, err := capability.NewPid2(0)
	if err != nil {
		return err
	}
	if err := caps.Load(); err != nil {
		return err
	}
	names := strings.FieldsFunc(caps.StringCap(capability.EFFECTIVE, capability.OCI_STRING), func(r rune) bool { return r == ',' || r == ' ' })
	if err := prepareSystemSeccomp(spec.Linux.Seccomp); err != nil {
		return err
	}
	applySystemProcess(spec.Process, names)
	spec.Linux.MaskedPaths = removeSystemPaths(spec.Linux.MaskedPaths, "/proc", "/proc/sys", "/proc/kcore", "/proc/kallsyms", "/proc/kmsg")
	spec.Linux.ReadonlyPaths = removeSystemPaths(spec.Linux.ReadonlyPaths, "/proc", "/proc/sys")
	if startsSystemd(spec.Process.Args) {
		spec.Linux.MaskedPaths = removeSystemPaths(spec.Linux.MaskedPaths, "/run", "/run/lock", "/tmp", "/sys/kernel")
		spec.Linux.ReadonlyPaths = removeSystemPaths(spec.Linux.ReadonlyPaths, "/run", "/run/lock", "/tmp", "/sys/kernel")
		for _, mount := range []specs.Mount{
			{Destination: "/run", Source: "tmpfs", Type: "tmpfs", Options: []string{"rw", "nosuid", "nodev", "mode=755", "size=64m"}},
			{Destination: "/run/lock", Source: "tmpfs", Type: "tmpfs", Options: []string{"rw", "nosuid", "nodev", "noexec", "size=4m"}},
		} {
			found := false
			for _, existing := range spec.Mounts {
				if existing.Destination == mount.Destination {
					found = true
					break
				}
			}
			if !found {
				spec.Mounts = append(spec.Mounts, mount)
			}
		}
		// Parents must precede existing child mounts such as /run/k3s.
		sort.SliceStable(spec.Mounts, func(i, j int) bool {
			return strings.Count(spec.Mounts[i].Destination, "/") < strings.Count(spec.Mounts[j].Destination, "/")
		})
		env := spec.Process.Env[:0]
		for _, value := range spec.Process.Env {
			if !strings.HasPrefix(value, "container=") {
				env = append(env, value)
			}
		}
		containerEnv := "container=oci"
		for _, ns := range spec.Linux.Namespaces {
			if ns.Type == specs.UserNamespace {
				containerEnv = "container=private-users"
				break
			}
		}
		spec.Process.Env = append(env, containerEnv)
	}
	return nil
}

func applySystemProcess(p *specs.Process, runtimeCaps []string) {
	// 显式 FS 模式下 root 获得运行时的有效 capabilities；userns 由用户选择。
	// SYS_RAWIO is omitted so systemd skips filesystems unavailable in userns.
	caps := removeSystemPaths(append([]string(nil), runtimeCaps...), "CAP_SYS_RAWIO")
	p.Capabilities = &specs.LinuxCapabilities{Bounding: append([]string(nil), caps...)}
	if p.User.UID == 0 {
		p.Capabilities.Effective = append([]string(nil), caps...)
		p.Capabilities.Permitted = append([]string(nil), caps...)
		p.Capabilities.Inheritable = append([]string(nil), caps...)
		p.Capabilities.Ambient = append([]string(nil), caps...)
	}
	p.ApparmorProfile = ""
	// Leave SELinux, noNewPrivileges and kubelet's OOM score unchanged.
}

func removeSystemPaths(paths []string, remove ...string) []string {
	out := paths[:0]
	for _, path := range paths {
		found := false
		for _, candidate := range remove {
			if path == candidate {
				found = true
				break
			}
		}
		if !found {
			out = append(out, path)
		}
	}
	return out
}

// Match Sysbox's allowlist approach without dropping unrelated seccomp rules.
// This runs before FS notification rules are merged into the resulting policy.
func prepareSystemSeccomp(profile *specs.LinuxSeccomp) error {
	if profile == nil {
		return nil
	}
	if profile.DefaultAction != specs.ActAllow && profile.DefaultAction != specs.ActErrno && profile.DefaultAction != specs.ActKill {
		return fmt.Errorf("unsupported system-container seccomp default action %s", profile.DefaultAction)
	}
	allowed := make(map[string]bool, len(systemSyscalls))
	for _, name := range systemSyscalls {
		allowed[name] = true
	}
	rules := make([]specs.LinuxSyscall, 0, len(profile.Syscalls)+1)
	for _, rule := range profile.Syscalls {
		names := make([]string, 0, len(rule.Names))
		for _, name := range rule.Names {
			// Preserve personality's explicit argument restriction as Sysbox does.
			if rule.Action == specs.ActNotify || (name == "personality" && rule.Action == specs.ActAllow && len(rule.Args) > 0) {
				delete(allowed, name)
				names = append(names, name)
				continue
			}
			if !allowed[name] {
				names = append(names, name)
			}
		}
		if len(names) > 0 {
			rule.Names = names
			rules = append(rules, rule)
		}
	}
	names := make([]string, 0, len(allowed))
	for _, name := range systemSyscalls {
		if allowed[name] {
			names = append(names, name)
		}
	}
	rules = append(rules, specs.LinuxSyscall{Names: names, Action: specs.ActAllow})
	profile.Syscalls = rules
	return nil
}

// PrepareSystemExec uses the already prepared init's bounding capabilities so
// CRI exec gets the same user-namespace policy without consulting host caps.
func PrepareSystemExec(spec *specs.Spec, process *specs.Process) error {
	if err := ValidateSystemContainer(spec); err != nil {
		return err
	}
	if !SystemContainerEnabled(spec) {
		return nil
	}
	if spec.Process.Capabilities == nil {
		return fmt.Errorf("system-container init capabilities missing")
	}
	applySystemProcess(process, spec.Process.Capabilities.Bounding)
	return nil
}
