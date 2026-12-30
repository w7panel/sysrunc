package main

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	specs "github.com/opencontainers/runtime-spec/specs-go"
	"github.com/w7panel/sysrunc/fs/internal/oci"
	pb "github.com/w7panel/sysrunc/pkg/ipc/api/fs/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type checkFSStateServer struct {
	pb.UnimplementedSysruncLifecycleV1Server
}

func TestRootfsOnlyEnvironmentRejectsFSBeforeBundleChanges(t *testing.T) {
	t.Setenv("SYSRUNC_ROOTFS_ONLY", "true")
	bundle := t.TempDir()
	spec := specs.Spec{Annotations: map[string]string{oci.FSAnnotation: "true"}}
	data, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(bundle, "config.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := prepare(bundle, "/opt/bin/sysrunc-oci-hook"); err == nil || !strings.Contains(err.Error(), "rootfs only") {
		t.Fatalf("inner FS result: %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(data) {
		t.Fatalf("bundle changed on rejection: %v", err)
	}
}

func TestAddShimProxyDirectoryRequiresSocketAndUniqueDestination(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "proxy.sock")
	spec := &specs.Spec{}
	if err := addShimProxyDirectory(spec, dir); err == nil {
		t.Fatal("directory without a live proxy socket accepted")
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := addShimProxyDirectory(spec, dir); err == nil {
		t.Fatal("regular file accepted as shim proxy socket")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if err := addShimProxyDirectory(spec, dir); err != nil {
		t.Fatal(err)
	}
	if len(spec.Mounts) != 1 || spec.Mounts[0].Source != dir || spec.Mounts[0].Type != "bind" {
		t.Fatalf("unexpected proxy mount: %+v", spec.Mounts)
	}
	if err := addShimProxyDirectory(spec, dir); err == nil {
		t.Fatal("duplicate proxy mount accepted")
	}
}

func TestRootfsOnlyReleaseMarker(t *testing.T) {
	dir := t.TempDir()
	executable := filepath.Join(dir, "sysrunc-oci-prep")
	only, err := rootfsOnlyRelease(executable)
	if err != nil || only {
		t.Fatalf("unmarked release: only=%v err=%v", only, err)
	}
	marker := filepath.Join(dir, "sysrunc-oci-prep.rootfs-only")
	if err := os.WriteFile(marker, []byte("rootfs-only\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	only, err = rootfsOnlyRelease(executable)
	if err != nil || !only {
		t.Fatalf("marked release: only=%v err=%v", only, err)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(executable, marker); err != nil {
		t.Fatal(err)
	}
	if _, err := rootfsOnlyRelease(executable); err == nil {
		t.Fatal("symlink marker accepted")
	}
}

func TestPrepareCanonicalizesVarRunMountOnPlainBundle(t *testing.T) {
	for _, tc := range []struct {
		name, link, want string
		runIsLink        bool
	}{
		{name: "relative link", link: "../run", want: "/run/secrets/kubernetes.io/serviceaccount"},
		{name: "absolute link", link: "/run", want: "/run/secrets/kubernetes.io/serviceaccount"},
		{name: "other link", link: "../tmp", want: "/var/run/secrets/kubernetes.io/serviceaccount"},
		{name: "directory", want: "/var/run/secrets/kubernetes.io/serviceaccount"},
		{name: "run is a link", link: "../run", runIsLink: true, want: "/var/run/secrets/kubernetes.io/serviceaccount"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bundle := t.TempDir()
			root := filepath.Join(bundle, "rootfs")
			if err := os.MkdirAll(filepath.Join(root, "var"), 0o755); err != nil {
				t.Fatal(err)
			}
			if tc.runIsLink {
				if err := os.Symlink("/tmp", filepath.Join(root, "run")); err != nil {
					t.Fatal(err)
				}
			} else if err := os.MkdirAll(filepath.Join(root, "run"), 0o755); err != nil {
				t.Fatal(err)
			}
			if tc.link == "" {
				if err := os.Mkdir(filepath.Join(root, "var/run"), 0o755); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Symlink(tc.link, filepath.Join(root, "var/run")); err != nil {
				t.Fatal(err)
			}
			spec := specs.Spec{Root: &specs.Root{Path: "rootfs"}, Mounts: []specs.Mount{
				{Destination: "/var/run/secrets/kubernetes.io/serviceaccount", Type: "bind", Source: "/tmp/source"},
				{Destination: "/etc/hosts", Type: "bind", Source: "/tmp/hosts"},
			}}
			data, err := json.Marshal(spec)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(bundle, "config.json")
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 2; i++ {
				if err := prepare(bundle, "/opt/bin/sysrunc-oci-hook"); err != nil {
					t.Fatal(err)
				}
			}
			data, err = os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(data, &spec); err != nil {
				t.Fatal(err)
			}
			if spec.Mounts[0].Destination != tc.want || spec.Mounts[1].Destination != "/etc/hosts" || spec.Hooks != nil {
				t.Fatalf("prepared plain mounts = %+v, hooks = %+v", spec.Mounts, spec.Hooks)
			}
		})
	}
}

func TestPrepareExplicitSystemdVolume(t *testing.T) {
	bundle := t.TempDir()
	hook := "/opt/bin/sysrunc-oci-hook"
	spec := specs.Spec{
		Annotations: map[string]string{oci.FSAnnotation: "true"},
		Process:     &specs.Process{Args: []string{"/sbin/init"}}, Linux: &specs.Linux{Namespaces: []specs.LinuxNamespace{{Type: specs.UserNamespace}, {Type: specs.CgroupNamespace}}, UIDMappings: []specs.LinuxIDMapping{{ContainerID: 0, HostID: 100000, Size: 65536}}, GIDMappings: []specs.LinuxIDMapping{{ContainerID: 0, HostID: 100000, Size: 65536}}},
		Mounts: []specs.Mount{{Destination: "/sys/fs/cgroup", Type: "bind", Source: "/var/lib/rancher/k3s/agent/containerd/io.containerd.grpc.v1.cri/containers/abc/volumes/def"}},
	}
	data, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(bundle, "config.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := prepare(bundle, hook); err != nil {
			t.Fatal(err)
		}
	}
	data, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &spec); err != nil {
		t.Fatal(err)
	}
	// Unified FS opts into the system-container policy and mount hooks.
	if spec.Annotations["sysrunc.io/systemd-cgroup-prepared"] != "true" || spec.Hooks == nil || len(spec.Hooks.Prestart) != 1 || len(spec.Hooks.Poststart) != 1 || spec.Process.Capabilities == nil {
		t.Fatalf("prepared default-runc systemd spec = %+v", spec)
	}
	var kmsg, journald bool
	for _, mount := range spec.Mounts {
		if mount.Destination == "/dev/kmsg" && mount.Source == "/dev/null" {
			kmsg = true
		}
		if mount.Destination == "/etc/systemd/journald.conf.d/90-sysrunc-kmsg.conf" && mount.Source == filepath.Join(bundle, "sysrunc-journald.conf.d", "90-sysrunc-kmsg.conf") && strings.Contains(strings.Join(mount.Options, ","), "ro") {
			journald = true
		}
	}
	config, err := os.ReadFile(filepath.Join(bundle, "sysrunc-journald.conf.d", "90-sysrunc-kmsg.conf"))
	if !kmsg || !journald || err != nil || string(config) != "[Journal]\nReadKMsg=no\n" {
		t.Fatalf("systemd kmsg shim/config missing: shim=%v configMount=%v config=%q err=%v", kmsg, journald, config, err)
	}
}

func (checkFSStateServer) Mount(context.Context, *pb.MountRequest) (*pb.Response, error) {
	return nil, status.Error(codes.InvalidArgument, "invalid container mount identity")
}

func TestCheckFSService(t *testing.T) {
	for _, tc := range []struct {
		name, wantError string
		register        bool
	}{
		{name: "registered", register: true},
		{name: "empty server", wantError: "unknown service"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			socket := filepath.Join(t.TempDir(), "sysfs.sock")
			listener, err := net.Listen("unix", socket)
			if err != nil {
				t.Fatal(err)
			}
			server := grpc.NewServer()
			if tc.register {
				pb.RegisterSysruncLifecycleV1Server(server, checkFSStateServer{})
			}
			go server.Serve(listener)
			defer server.Stop()
			err = checkFSService(socket)
			if tc.wantError == "" && err != nil {
				t.Fatal(err)
			}
			if tc.wantError != "" && (err == nil || !strings.Contains(err.Error(), tc.wantError)) {
				t.Fatalf("error = %v, want %q", err, tc.wantError)
			}
		})
	}
}

func TestPrepareFSBundle(t *testing.T) {
	bundle := t.TempDir()
	hook := "/opt/bin/sysrunc-oci-hook"
	spec := specs.Spec{
		Annotations: map[string]string{"sysrunc.io/fs": "true"},
		Process:     &specs.Process{}, Linux: isolatedLinux(),
		Hooks: &specs.Hooks{Prestart: []specs.Hook{{Path: "/existing", Args: []string{"/existing"}}}},
	}
	data, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundle, "config.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := prepare(bundle, hook); err != nil {
		t.Fatal(err)
	}
	// A bundle prepared by an older adapter still needs the FUSE device rule.
	data, err = os.ReadFile(filepath.Join(bundle, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &spec); err != nil {
		t.Fatal(err)
	}
	spec.Linux.Resources.Devices = nil
	data, err = json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundle, "config.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := prepare(bundle, hook); err != nil {
		t.Fatalf("repeated prepare failed: %v", err)
	}
	data, err = os.ReadFile(filepath.Join(bundle, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &spec); err != nil {
		t.Fatal(err)
	}
	if len(spec.Hooks.Prestart) != 2 || spec.Hooks.Prestart[0].Path != "/existing" || spec.Hooks.Prestart[1].Path != hook {
		t.Fatalf("hooks = %+v", spec.Hooks.Prestart)
	}
	if len(spec.Hooks.Poststart) != 1 || spec.Hooks.Poststart[0].Path != hook || len(spec.Hooks.Poststart[0].Args) != 2 || spec.Hooks.Poststart[0].Args[1] != "--mount" {
		t.Fatalf("poststart hooks = %+v", spec.Hooks.Poststart)
	}
	if spec.Linux.Seccomp == nil || spec.Linux.Seccomp.ListenerPath != "/run/sysrunc/sysfs-seccomp.sock" {
		t.Fatalf("seccomp = %+v", spec.Linux.Seccomp)
	}
	if len(spec.Linux.Seccomp.Syscalls) == 0 {
		t.Fatal("seccomp notification rules missing")
	}
	var fuseRules int
	for _, rule := range spec.Linux.Resources.Devices {
		if rule.Allow && rule.Type == "c" && rule.Major != nil && rule.Minor != nil && *rule.Major == 10 && *rule.Minor == 229 && rule.Access == "rwm" {
			fuseRules++
		}
	}
	if fuseRules != 1 {
		t.Fatalf("FUSE device rules = %d, want one", fuseRules)
	}
}

func TestPrepareSysinfoOnlyBundle(t *testing.T) {
	for _, scenario := range []string{"normal", "sysinfo-only"} {
		t.Run(scenario, func(t *testing.T) {
			bundle := t.TempDir()
			spec := specs.Spec{
				Annotations: map[string]string{
					"sysrunc.io/fs":               "true",
					"sysrunc.io/seccomp-scenario": scenario,
				},
				Process: &specs.Process{}, Linux: isolatedLinux(),
			}
			data, err := json.Marshal(spec)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(bundle, "config.json")
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := prepare(bundle, "/opt/bin/sysrunc-oci-hook"); err != nil {
				t.Fatal(err)
			}
			data, err = os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(data, &spec); err != nil {
				t.Fatal(err)
			}
			if spec.Linux.Seccomp == nil || spec.Linux.Seccomp.ListenerPath != oci.ListenerPath {
				t.Fatalf("missing FS listener: %+v", spec.Linux.Seccomp)
			}
			want := map[string]bool{"sysinfo": true}
			for _, rule := range spec.Linux.Seccomp.Syscalls {
				if rule.Action != specs.ActNotify {
					continue
				}
				for _, name := range rule.Names {
					if !want[name] {
						t.Fatalf("unexpected notification for %s", name)
					}
					delete(want, name)
				}
			}
			if len(want) != 0 {
				t.Fatalf("missing notifications: %v", want)
			}
		})
	}
}

func TestPrepareRejectsObsoleteMountSysinfo(t *testing.T) {
	bundle := t.TempDir()
	spec := specs.Spec{
		Annotations: map[string]string{
			"sysrunc.io/fs": "true", "sysrunc.io/seccomp-scenario": "mount-sysinfo",
		},
		Process: &specs.Process{}, Linux: isolatedLinux(),
	}
	data, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundle, "config.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := prepare(bundle, "/opt/bin/sysrunc-oci-hook"); err == nil {
		t.Fatal("obsolete mount-sysinfo scenario accepted")
	}
}

func TestPrepareRootfsOnlyBundle(t *testing.T) {
	bundle := t.TempDir()
	if err := os.Mkdir(filepath.Join(bundle, "rootfs"), 0755); err != nil {
		t.Fatal(err)
	}
	hook := "/opt/bin/sysrunc-oci-hook"
	spec := specs.Spec{
		Root: &specs.Root{Path: "rootfs"}, Process: &specs.Process{}, Linux: &specs.Linux{
			Devices: []specs.LinuxDevice{{Path: "/dev/fuse", Type: "c", Major: 10, Minor: 229}},
		},
		Annotations: map[string]string{
			"sysrunc.io/rootfs-rw-layer":       `[{"name":"app","volumeName":"rootfs","path":"containers/app","persistentSpecialMounts":true}]`,
			"io.kubernetes.cri.container-name": "app", "io.kubernetes.cri.sandbox-uid": "pod-uid",
		},
	}
	data, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(bundle, "config.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		// /dev/null is only a character-device fixture for this spec test.
		if err := prepareWithFuse(bundle, hook, "/dev/null"); err != nil {
			t.Fatal(err)
		}
	}
	data, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	spec = specs.Spec{}
	if err := json.Unmarshal(data, &spec); err != nil {
		t.Fatal(err)
	}
	if spec.Linux.Seccomp != nil || len(spec.Hooks.Prestart) != 1 || spec.Hooks.Prestart[0].Path != hook || len(spec.Hooks.Poststart) != 1 || spec.Hooks.Poststart[0].Path != hook || len(spec.Hooks.Poststart[0].Args) != 2 || spec.Hooks.Poststart[0].Args[1] != "--mount" || spec.Annotations["sysrunc.io/persistent-special"] == "" {
		t.Fatalf("rootfs-only OCI spec = %+v", spec)
	}
	var fuseMounts, kmsgMounts int
	for _, mount := range spec.Mounts {
		if mount.Destination == "/dev/fuse" && mount.Source == "/dev/null" {
			fuseMounts++
		}
		if mount.Destination == "/dev/kmsg" && mount.Source == "/dev/null" {
			kmsgMounts++
		}
	}
	if fuseMounts != 1 || kmsgMounts != 0 {
		t.Fatalf("FUSE/kmsg mounts = %d/%d", fuseMounts, kmsgMounts)
	}
	for _, device := range spec.Linux.Devices {
		if device.Path == "/dev/fuse" {
			t.Fatalf("bind-mounted /dev/fuse must not also appear in linux.devices: %+v", spec.Linux.Devices)
		}
	}
}

func TestPrepareCreateBundleMountsBeforeStart(t *testing.T) {
	bundle := t.TempDir()
	hook := "/opt/bin/sysrunc-oci-hook"
	spec := specs.Spec{Annotations: map[string]string{"sysrunc.io/fs": "true"}, Process: &specs.Process{}, Linux: isolatedLinux()}
	data, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(bundle, "config.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := prepareWithFuseAndMountMode(bundle, hook, "/dev/null", false); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &spec); err != nil {
		t.Fatal(err)
	}
	if len(spec.Hooks.Prestart) != 1 || len(spec.Hooks.Poststart) != 0 {
		t.Fatalf("create hooks = %+v", spec.Hooks)
	}
}

func TestPrepareRejectsUnisolatedSystemContainerBeforeWriting(t *testing.T) {
	for _, annotations := range []map[string]string{
		{oci.FSAnnotation: "true"},
		{"sysrunc.io/nested-system-container": "true"},
		{"sysrunc.io/systemd-cgroup-prepared": "true"},
	} {
		bundle := t.TempDir()
		spec := specs.Spec{Annotations: annotations, Process: &specs.Process{Args: []string{"/sbin/init"}}, Linux: &specs.Linux{}}
		original, _ := json.Marshal(spec)
		path := filepath.Join(bundle, "config.json")
		if err := os.WriteFile(path, original, 0600); err != nil {
			t.Fatal(err)
		}
		if err := prepare(bundle, "/opt/bin/sysrunc-oci-hook"); err == nil {
			t.Fatal("unsafe bundle accepted")
		}
		after, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(original) != string(after) {
			t.Fatal("rejected bundle was rewritten")
		}
	}
}

func TestPrepareDiscardsForgedSpecialMountHandoff(t *testing.T) {
	bundle := t.TempDir()
	path := filepath.Join(bundle, "config.json")
	spec := specs.Spec{Annotations: map[string]string{"sysrunc.io/persistent-special": "forged"}, Process: &specs.Process{Args: []string{"/bin/true"}}, Linux: &specs.Linux{}}
	data, _ := json.Marshal(spec)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := prepare(bundle, "/opt/bin/sysrunc-oci-hook"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	spec = specs.Spec{}
	if err := json.Unmarshal(data, &spec); err != nil {
		t.Fatal(err)
	}
	if spec.Annotations["sysrunc.io/persistent-special"] != "" || spec.Hooks != nil {
		t.Fatal("forged handoff reached mount hook")
	}
}

func isolatedLinux() *specs.Linux {
	return &specs.Linux{Namespaces: []specs.LinuxNamespace{{Type: specs.UserNamespace}, {Type: specs.CgroupNamespace}}, UIDMappings: []specs.LinuxIDMapping{{ContainerID: 0, HostID: 100000, Size: 65536}}, GIDMappings: []specs.LinuxIDMapping{{ContainerID: 0, HostID: 100000, Size: 65536}}}
}

func TestViewOnlyPreservesSecurityAndDoesNotInstallListener(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(filepath.Dir(executable), "sysrunc-oci-prep.view-only")
	if err := os.WriteFile(marker, []byte("view-only\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(marker) })
	bundle := t.TempDir()
	spec := specs.Spec{
		Annotations: map[string]string{oci.FSAnnotation: "true"},
		Process:     &specs.Process{Args: []string{"sleep", "60"}, NoNewPrivileges: true, ApparmorProfile: "user-profile", Capabilities: &specs.LinuxCapabilities{Bounding: []string{"CAP_CHOWN"}}},
		Linux:       isolatedLinux(),
	}
	spec.Linux.Seccomp = &specs.LinuxSeccomp{DefaultAction: specs.ActErrno, Syscalls: []specs.LinuxSyscall{{Names: []string{"read", "write"}, Action: specs.ActAllow}}}
	spec.Linux.MaskedPaths = []string{"/proc/kcore"}
	spec.Linux.ReadonlyPaths = []string{"/proc/sys"}
	beforeProcess, _ := json.Marshal(spec.Process)
	beforeSeccomp, _ := json.Marshal(spec.Linux.Seccomp)
	data, _ := json.Marshal(spec)
	path := filepath.Join(bundle, "config.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := prepare(bundle, "/opt/bin/sysrunc-oci-hook"); err != nil {
			t.Fatal(err)
		}
	}
	data, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &spec); err != nil {
		t.Fatal(err)
	}
	afterProcess, _ := json.Marshal(spec.Process)
	afterSeccomp, _ := json.Marshal(spec.Linux.Seccomp)
	if string(beforeProcess) != string(afterProcess) || string(beforeSeccomp) != string(afterSeccomp) {
		t.Fatalf("视图模式改变用户权限或 seccomp: %s", data)
	}
	if oci.SystemContainerEnabled(&spec) || spec.Annotations[oci.ViewOnlyAnnotation] != "true" || len(spec.Hooks.Prestart) != 1 || len(spec.Hooks.Poststart) != 1 {
		t.Fatalf("视图模式/挂载 hook 无效: %s", data)
	}
	if len(spec.Linux.MaskedPaths) != 1 || len(spec.Linux.ReadonlyPaths) != 1 {
		t.Fatal("视图模式改变 proc 保护")
	}
	for _, scenario := range []string{"mount-sysinfo", "sysinfo-only"} {
		spec.Annotations["sysrunc.io/seccomp-scenario"] = scenario
		data, err = json.Marshal(spec)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		if err := prepare(bundle, "/opt/bin/sysrunc-oci-hook"); err == nil {
			t.Fatalf("view-only release accepted %s notifications", scenario)
		}
	}
}

func TestViewOnlyRejectsNotificationProfile(t *testing.T) {
	for _, profile := range []*specs.LinuxSeccomp{
		{ListenerPath: "/user/listener"}, {DefaultAction: specs.ActNotify},
		{Syscalls: []specs.LinuxSyscall{{Names: []string{"read"}, Action: specs.ActNotify}}},
	} {
		if err := validateViewOnlyProfile(&specs.Spec{Linux: &specs.Linux{Seccomp: profile}}); err == nil {
			t.Fatal("视图模式接受 notification profile")
		}
	}
}

func TestViewOnlySandboxDoesNotCreateFuseSession(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(filepath.Dir(executable), "sysrunc-oci-prep.view-only")
	if err := os.WriteFile(marker, []byte("view-only\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(marker) })
	bundle := t.TempDir()
	spec := specs.Spec{Annotations: map[string]string{oci.FSAnnotation: "true", "io.kubernetes.cri.container-type": "sandbox"}, Process: &specs.Process{}, Linux: &specs.Linux{}}
	data, _ := json.Marshal(spec)
	path := filepath.Join(bundle, "config.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := prepare(bundle, "/opt/bin/sysrunc-oci-hook"); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &spec); err != nil {
		t.Fatal(err)
	}
	if oci.Enabled(&spec) || spec.Hooks != nil || spec.Linux.Seccomp != nil || spec.Annotations[oci.ViewOnlyAnnotation] != "true" {
		t.Fatalf("pause 不应创建 FUSE 或 listener: %s", data)
	}
}
