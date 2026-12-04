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
	pb "github.com/w7panel/sysrunc/ipc/sysruncFsGrpc/protocol"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type checkFSStateServer struct {
	pb.UnimplementedSysruncStateChannelServer
}

func (checkFSStateServer) ContainerMount(context.Context, *pb.ContainerData) (*pb.Response, error) {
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
				pb.RegisterSysruncStateChannelServer(server, checkFSStateServer{})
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
		Linux:       &specs.Linux{},
		Hooks:       &specs.Hooks{Prestart: []specs.Hook{{Path: "/existing", Args: []string{"/existing"}}}},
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

func TestPrepareRootfsOnlyBundle(t *testing.T) {
	bundle := t.TempDir()
	if err := os.Mkdir(filepath.Join(bundle, "rootfs"), 0755); err != nil {
		t.Fatal(err)
	}
	hook := "/opt/bin/sysrunc-oci-hook"
	spec := specs.Spec{
		Root: &specs.Root{Path: "rootfs"}, Process: &specs.Process{}, Linux: &specs.Linux{},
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
	if fuseMounts != 1 || kmsgMounts != 1 {
		t.Fatalf("FUSE/kmsg mounts = %d/%d", fuseMounts, kmsgMounts)
	}
}

func TestPrepareCreateBundleMountsBeforeStart(t *testing.T) {
	bundle := t.TempDir()
	hook := "/opt/bin/sysrunc-oci-hook"
	spec := specs.Spec{Annotations: map[string]string{"sysrunc.io/fs": "true"}, Linux: &specs.Linux{}}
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
