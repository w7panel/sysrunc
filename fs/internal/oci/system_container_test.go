package oci

import (
	"encoding/json"
	"testing"

	specs "github.com/opencontainers/runtime-spec/specs-go"
)

func isolatedSystemLinux() *specs.Linux {
	return &specs.Linux{Namespaces: []specs.LinuxNamespace{{Type: specs.UserNamespace}, {Type: specs.CgroupNamespace}}, UIDMappings: []specs.LinuxIDMapping{{ContainerID: 0, HostID: 100000, Size: 65536}}, GIDMappings: []specs.LinuxIDMapping{{ContainerID: 0, HostID: 100000, Size: 65536}}}
}

func TestSystemContainerPolicy(t *testing.T) {
	for _, name := range []string{"explicit", "ordinary-systemd", "missing-userns", "host-root-map", "missing-gid-map", "host-cgroup", "forged-internal", "invalid-boolean", "host-userns-path", "empty-boolean"} {
		t.Run(name, func(t *testing.T) {
			score := 999
			spec := &specs.Spec{Annotations: map[string]string{FSAnnotation: "true"}, Process: &specs.Process{Args: []string{"/sbin/init"}, ApparmorProfile: "cri-default", NoNewPrivileges: true, OOMScoreAdj: &score, Capabilities: &specs.LinuxCapabilities{Bounding: []string{"CAP_CHOWN"}, Effective: []string{"CAP_CHOWN"}}}, Linux: isolatedSystemLinux()}
			spec.Linux.MaskedPaths = []string{"/proc/kcore"}
			spec.Linux.ReadonlyPaths = []string{"/proc/sys"}
			spec.Linux.Seccomp = &specs.LinuxSeccomp{DefaultAction: specs.ActErrno}
			wantErr := true
			switch name {
			case "explicit":
				wantErr = false
			case "ordinary-systemd":
				delete(spec.Annotations, FSAnnotation)
				wantErr = false
			case "missing-userns":
				wantErr = false
				spec.Linux.Namespaces = spec.Linux.Namespaces[1:]
				spec.Linux.UIDMappings = nil
				spec.Linux.GIDMappings = nil
			case "host-root-map":
				spec.Linux.UIDMappings[0].HostID = 0
			case "missing-gid-map":
				spec.Linux.GIDMappings = nil
			case "host-cgroup":
				spec.Linux.Namespaces[1].Path = "/proc/1/ns/cgroup"
			case "forged-internal":
				spec.Annotations["sysrunc.io/nested-system-container"] = "true"
			case "host-userns-path":
				spec.Linux.Namespaces[0].Path = "/proc/self/ns/user"
			case "empty-boolean":
				spec.Annotations[FSAnnotation] = ""
			case "invalid-boolean":
				spec.Annotations[FSAnnotation] = "yes"
			}
			before, _ := json.Marshal(spec)
			err := ValidateSystemContainer(spec)
			if (err != nil) != wantErr {
				t.Fatalf("error=%v wantErr=%v", err, wantErr)
			}
			after, _ := json.Marshal(spec)
			if string(before) != string(after) {
				t.Fatal("validation changed security settings")
			}
			if !wantErr {
				process, _ := json.Marshal(spec.Process)
				linux, _ := json.Marshal(spec.Linux)
				if err := PrepareSystemdSecurity(spec, t.TempDir()); err != nil {
					t.Fatal(err)
				}
				gotProcess, _ := json.Marshal(spec.Process)
				gotLinux, _ := json.Marshal(spec.Linux)
				if string(process) != string(gotProcess) || string(linux) != string(gotLinux) {
					t.Fatal("system-container preparation changed security settings")
				}
			}
		})
	}
}

func TestSystemdWithoutOptInPreservesMounts(t *testing.T) {
	spec := &specs.Spec{Process: &specs.Process{Args: []string{"/sbin/init"}}, Linux: isolatedSystemLinux(), Mounts: []specs.Mount{{Destination: "/sys/fs/cgroup", Type: "bind", Source: "/var/lib/containerd/io.containerd.grpc.v1.cri/containers/a/volumes/b", Options: []string{"rw"}}}}
	before, _ := json.Marshal(spec)
	if PrepareSystemdCgroup(spec) {
		t.Fatal("implicit systemd preparation")
	}
	after, _ := json.Marshal(spec)
	if string(before) != string(after) {
		t.Fatal("ordinary systemd spec changed")
	}
	spec.Annotations = map[string]string{FSAnnotation: "true"}
	spec.Mounts[0].Options = []string{"ro"}
	if PrepareSystemdCgroup(spec) {
		t.Fatal("read-only mount broadened")
	}
}

func TestSystemContainerSandboxAllowsOptionalUserNamespace(t *testing.T) {
	spec := &specs.Spec{Annotations: map[string]string{FSAnnotation: "true", "io.kubernetes.cri.container-type": "sandbox"}, Process: &specs.Process{Args: []string{"/pause"}}, Linux: isolatedSystemLinux()}
	spec.Linux.Namespaces = spec.Linux.Namespaces[:1]
	if err := ValidateSystemContainer(spec); err != nil {
		t.Fatal(err)
	}
	if SystemContainerEnabled(spec) {
		t.Fatal("pause sandbox received application system-container support")
	}
	before, _ := json.Marshal(spec)
	if err := PrepareSystemdSecurity(spec, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	after, _ := json.Marshal(spec)
	if string(before) != string(after) {
		t.Fatal("pause sandbox security or mounts changed")
	}
	spec.Linux.UIDMappings = nil
	if err := ValidateSystemContainer(spec); err == nil {
		t.Fatal("sandbox without user mappings accepted")
	}
	spec.Linux = isolatedSystemLinux()
	spec.Linux.Namespaces = nil
	spec.Linux.UIDMappings = nil
	spec.Linux.GIDMappings = nil
	if err := ValidateSystemContainer(spec); err != nil {
		t.Fatalf("sandbox without user namespace rejected: %v", err)
	}
	delete(spec.Annotations, "io.kubernetes.cri.container-type")
	spec.Linux = isolatedSystemLinux()
	spec.Linux.Namespaces = spec.Linux.Namespaces[:1]
	if err := ValidateSystemContainer(spec); err == nil {
		t.Fatal("application without cgroup namespace accepted")
	}
}
