package oci

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	specs "github.com/opencontainers/runtime-spec/specs-go"
)

func TestPrepareSystemdCgroupOnlyReplacesCRIImageVolume(t *testing.T) {
	volume := "/var/lib/rancher/k3s/agent/containerd/io.containerd.grpc.v1.cri/containers/abc/volumes/def"
	for _, tc := range []struct {
		name, command, source string
		want                  bool
	}{
		{"systemd image volume", "/sbin/init", volume, true},
		{"ordinary command", "/bin/sleep", volume, false},
		{"explicit pod volume", "/sbin/init", "/var/lib/kubelet/pods/abc/volumes/data", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := &specs.Spec{Annotations: map[string]string{FSAnnotation: "true"}, Process: &specs.Process{Args: []string{tc.command}}, Linux: isolatedSystemLinux(), Mounts: []specs.Mount{{Destination: "/sys/fs/cgroup", Source: tc.source, Type: "bind", Options: []string{"rbind", "rw"}}}}
			if got := PrepareSystemdCgroup(spec); got != tc.want {
				t.Fatalf("prepared = %v, want %v", got, tc.want)
			}
			if tc.want {
				if spec.Mounts[0].Type != "cgroup" || !SystemdCgroupPrepared(spec) || !PrepareSystemdCgroup(spec) {
					t.Fatalf("cgroup conversion not idempotent: %+v", spec)
				}
			} else if spec.Mounts[0].Type != "bind" || SystemdCgroupPrepared(spec) {
				t.Fatalf("unrelated mount changed: %+v", spec)
			}
		})
	}
}

func TestStartsSystemdShellCommand(t *testing.T) {
	if !startsSystemd([]string{"/bin/sh", "-ec", "echo config; exec /sbin/init\n"}) {
		t.Fatal("oowy shell command should start systemd")
	}
	if startsSystemd([]string{"/bin/sh", "-ec", "echo exec /sbin/init; sleep 1"}) {
		t.Fatal("shell command does not end with systemd")
	}
}

func TestPrepareLiteSpecSeedsPVCAndHandsSpecialMountsToFS(t *testing.T) {
	if _, err := exec.LookPath("rsync"); err != nil {
		t.Skip("PVC seeding requires rsync")
	}
	bundle, podsDir := t.TempDir(), t.TempDir()
	rootfs := filepath.Join(bundle, "rootfs")
	imageDir := filepath.Join(rootfs, "data", "nested")
	if err := os.MkdirAll(imageDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(imageDir, "image.txt"), []byte("image"), 0644); err != nil {
		t.Fatal(err)
	}
	pvc := filepath.Join(podsDir, "pod-uid", "volumes", "kubernetes.io~csi", "pvc-data", "mount")
	if err := os.MkdirAll(pvc, 0755); err != nil {
		t.Fatal(err)
	}
	burstableOOM := 999
	spec := &specs.Spec{
		Root:    &specs.Root{Path: "rootfs"},
		Process: &specs.Process{User: specs.User{UID: 0}, ApparmorProfile: "cri-default", OOMScoreAdj: &burstableOOM},
		Linux:   &specs.Linux{MaskedPaths: []string{"/proc/kcore", "/hidden"}, ReadonlyPaths: []string{"/proc/sys", "/other"}},
		Annotations: map[string]string{
			liteRootfsAnnotation: `[{"name":"app","volumeName":"rootfs","path":"containers/app","persistentSpecialMounts":true,"specialPath":["/srv/data"]}]`,
			liteContainerName:    "app", liteSandboxUID: "pod-uid",
		},
		Mounts: []specs.Mount{
			{Source: pvc, Destination: "/data", Type: "bind", Options: []string{"rw"}},
			{Source: "/old-kubelet", Destination: "/var/lib/kubelet", Type: "bind"},
			{Source: "cgroup", Destination: "/sys/fs/cgroup", Type: "cgroup", Options: []string{"ro"}},
		},
	}
	if err := prepareLiteSpecAt(spec, bundle, podsDir); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(pvc, "nested", "image.txt"))
	if err != nil || string(data) != "image" {
		t.Fatalf("PVC seed = %q, %v", data, err)
	}
	var special liteSpecialConfig
	if err := json.Unmarshal([]byte(SpecialMounts(spec)), &special); err != nil {
		t.Fatal(err)
	}
	if special.ImageRoot != rootfs || special.PodUID != "pod-uid" || len(special.Paths) < 8 {
		t.Fatalf("special FS handoff = %+v", special)
	}
	for _, path := range special.Paths {
		info, err := os.Lstat(filepath.Join(rootfs, strings.TrimPrefix(path, "/")))
		if err != nil || !info.IsDir() {
			t.Fatalf("special target %q was not prepared in rootfs: %v", path, err)
		}
	}
	for _, mount := range spec.Mounts {
		if mount.Destination == "/var/lib/kubelet" {
			t.Fatal("old kubelet mount would shadow persistent layer")
		}
	}
	if spec.Process.ApparmorProfile != "cri-default" || spec.Process.Capabilities != nil || len(spec.Linux.MaskedPaths) != 2 || len(spec.Linux.ReadonlyPaths) != 2 {
		t.Fatalf("nested OCI security was not prepared: process=%+v linux=%+v", spec.Process, spec.Linux)
	}
	if spec.Process.OOMScoreAdj == nil || *spec.Process.OOMScoreAdj != 999 {
		t.Fatalf("nested containerd cannot lower inherited oom_score_adj: %v", spec.Process.OOMScoreAdj)
	}
	var kmsg, cgroup int
	for _, mount := range spec.Mounts {
		if mount.Destination == "/dev/kmsg" && mount.Source == "/dev/null" {
			kmsg++
		}
		if mount.Destination == "/sys/fs/cgroup" && mount.Type == "cgroup" && strings.Contains(strings.Join(mount.Options, ","), "rw") {
			cgroup++
		}
	}
	if kmsg != 0 || cgroup != 0 {
		t.Fatalf("kmsg/cgroup mounts = %d/%d", kmsg, cgroup)
	}
	if err := os.WriteFile(filepath.Join(pvc, "nested", "image.txt"), []byte("persistent"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := prepareLiteSpecAt(spec, bundle, podsDir); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(filepath.Join(pvc, "nested", "image.txt"))
	if err != nil || string(data) != "persistent" {
		t.Fatalf("repeated preparation overwrote PVC data: %q, %v", data, err)
	}
}

func TestEnsureLiteMountTargetRejectsSymlink(t *testing.T) {
	root := t.TempDir()
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "var")); err != nil {
		t.Fatal(err)
	}
	if err := ensureLiteMountTarget(root, "/var/lib/docker"); err == nil {
		t.Fatal("special target followed a symlink in the image")
	}
}

func TestSystemContainerDelegatesDefaultCgroupForK3s(t *testing.T) {
	for _, kind := range []string{"cgroup", "cgroup2", "bind"} {
		spec := &specs.Spec{Annotations: map[string]string{FSAnnotation: "true"}, Process: &specs.Process{Args: []string{"/bin/k3s", "server"}}, Linux: isolatedSystemLinux(), Mounts: []specs.Mount{{Destination: "/sys/fs/cgroup", Type: kind, Source: "cgroup", Options: []string{"nosuid", "ro"}}}}
		got := PrepareSystemdCgroup(spec)
		if got != (kind != "bind") {
			t.Fatalf("%s: prepared=%v", kind, got)
		}
		if kind != "bind" && (liteMountReadOnly(spec.Mounts[0]) || !SystemdCgroupPrepared(spec)) {
			t.Fatal("default cgroup not delegated")
		}
		delete(spec.Annotations, FSAnnotation)
		delete(spec.Annotations, liteSystemdCgroupAnnotation)
		if PrepareSystemdCgroup(spec) {
			t.Fatal("ordinary container cgroup changed")
		}
	}
}
