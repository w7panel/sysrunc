package oci

import (
	"encoding/json"
	specs "github.com/opencontainers/runtime-spec/specs-go"
	"testing"
)

func TestUnifiedFSGrantsOnlyAfterValidation(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		spec := &specs.Spec{Annotations: map[string]string{}, Process: &specs.Process{Args: []string{"/sbin/init"}, ApparmorProfile: "cri-default"}, Linux: isolatedSystemLinux()}
		spec.Linux.MaskedPaths = []string{"/proc/sys", "/keep"}
		if enabled {
			spec.Annotations[FSAnnotation] = "true"
		} else {
			spec.Annotations[liteRootfsAnnotation] = "[]"
		}
		before, _ := json.Marshal(spec)
		if err := PrepareSystemContainer(spec); err != nil {
			t.Fatal(err)
		}
		after, _ := json.Marshal(spec)
		if !enabled && string(before) != string(after) {
			t.Fatal("rootfs-only received system policy")
		}
		if enabled && (spec.Process.ApparmorProfile != "" || spec.Process.Capabilities == nil || len(spec.Mounts) != 2 || len(spec.Linux.MaskedPaths) != 1) {
			t.Fatal("system policy missing")
		}
		spec.Linux.UIDMappings = nil
		before, _ = json.Marshal(spec)
		err := PrepareSystemContainer(spec)
		if enabled && err == nil {
			t.Fatal("explicit user namespace without mappings accepted")
		}
		after, _ = json.Marshal(spec)
		if string(before) != string(after) {
			t.Fatal("failed validation mutated spec")
		}
	}
}

func TestSystemSeccompRetainsUnrelatedDenialsAndListener(t *testing.T) {
	p := &specs.LinuxSeccomp{DefaultAction: specs.ActErrno, ListenerPath: ListenerPath, Syscalls: []specs.LinuxSyscall{
		{Names: []string{"mount", "not_a_system_call"}, Action: specs.ActErrno},
		{Names: []string{"openat"}, Action: specs.ActNotify},
	}}
	if err := prepareSystemSeccomp(p); err != nil {
		t.Fatal(err)
	}
	var deny, notify, allow bool
	for _, r := range p.Syscalls {
		for _, n := range r.Names {
			if n == "not_a_system_call" && r.Action == specs.ActErrno {
				deny = true
			}
			if n == "openat" && r.Action == specs.ActNotify {
				notify = true
			}
			if n == "mount" && r.Action == specs.ActAllow {
				allow = true
			}
		}
	}
	if !deny || !notify || !allow || p.ListenerPath != ListenerPath {
		t.Fatal("seccomp policy lost")
	}
	before, _ := json.Marshal(p)
	if err := prepareSystemSeccomp(p); err != nil {
		t.Fatal(err)
	}
	after, _ := json.Marshal(p)
	if string(before) != string(after) {
		t.Fatal("policy is not idempotent")
	}
}

func TestSystemProcessNonRootAndRawIO(t *testing.T) {
	for _, uid := range []uint32{0, 1000} {
		p := &specs.Process{User: specs.User{UID: uid}, NoNewPrivileges: true}
		applySystemProcess(p, []string{"CAP_SYS_ADMIN", "CAP_SYS_RAWIO"})
		if len(p.Capabilities.Bounding) != 1 || !p.NoNewPrivileges {
			t.Fatal("capability boundary lost")
		}
		if (len(p.Capabilities.Effective) > 0) != (uid == 0) {
			t.Fatal("non-root capabilities wrong")
		}
	}
}

func TestSystemContainerWithoutUserNamespace(t *testing.T) {
	spec := &specs.Spec{Annotations: map[string]string{FSAnnotation: "true"}, Process: &specs.Process{Args: []string{"/sbin/init"}, ApparmorProfile: "cri-default", Env: []string{"container=private-users"}}, Linux: &specs.Linux{Namespaces: []specs.LinuxNamespace{{Type: specs.CgroupNamespace}}}}
	if err := PrepareSystemContainer(spec); err != nil {
		t.Fatal(err)
	}
	if spec.Process.ApparmorProfile != "" || spec.Process.Capabilities == nil {
		t.Fatal("explicit FS policy missing")
	}
	if len(spec.Linux.Namespaces) != 1 || len(spec.Linux.UIDMappings) != 0 || len(spec.Linux.GIDMappings) != 0 {
		t.Fatal("user namespace was injected")
	}
	if len(spec.Process.Env) != 1 || spec.Process.Env[0] != "container=oci" {
		t.Fatalf("incorrect container environment: %v", spec.Process.Env)
	}
}
