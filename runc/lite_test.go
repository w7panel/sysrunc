package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/opencontainers/runtime-spec/specs-go"
)

func TestRootfsAnnotation(t *testing.T) {
	spec := &specs.Spec{Annotations: map[string]string{liteRootfsAnnotation: "broken"}}
	if !liteRootfsEnabled(spec) {
		t.Fatal("rootfs annotation must enable runtime device setup")
	}
	if err := addLiteSpecialMounts(spec); err == nil || !strings.Contains(err.Error(), liteRootfsAnnotation) {
		t.Fatalf("invalid rootfs annotation: %v", err)
	}
	spec.Annotations[liteRootfsAnnotation] = "false"
	if liteRootfsEnabled(spec) {
		t.Fatal("disabled rootfs annotation enabled runtime device setup")
	}
}

func TestNestedSystemSpecRestoresSysboxSecurity(t *testing.T) {
	for _, uid := range []uint32{0, 1000} {
		spec := &specs.Spec{
			Process: &specs.Process{
				User:            specs.User{UID: uid},
				ApparmorProfile: "cri-default",
				Capabilities:    &specs.LinuxCapabilities{Bounding: []string{"CAP_CHOWN"}},
			},
			Linux: &specs.Linux{
				MaskedPaths:   []string{"/proc/kcore", "/proc/sys", "/other"},
				ReadonlyPaths: []string{"/proc/sys", "/other"},
			},
		}
		applyNestedSystemSecurity(spec, []string{"CAP_NET_ADMIN", "CAP_SYS_ADMIN", "CAP_SYS_PTRACE"})
		if spec.Process.ApparmorProfile != "" {
			t.Fatalf("uid %d: AppArmor profile retained", uid)
		}
		if got := spec.Process.Capabilities.Bounding; len(got) != 3 {
			t.Fatalf("uid %d: bounding capabilities = %v", uid, got)
		}
		if got := spec.Process.Capabilities.Effective; (uid == 0 && len(got) != 3) || (uid != 0 && len(got) != 0) {
			t.Fatalf("uid %d: effective capabilities = %v", uid, got)
		}
		if len(spec.Linux.MaskedPaths) != 1 || spec.Linux.MaskedPaths[0] != "/other" || len(spec.Linux.ReadonlyPaths) != 1 || spec.Linux.ReadonlyPaths[0] != "/other" {
			t.Fatalf("uid %d: proc restrictions retained: masked=%v readonly=%v", uid, spec.Linux.MaskedPaths, spec.Linux.ReadonlyPaths)
		}
	}
}

func TestNestedSystemUserNamespaceOmitsSysRawIO(t *testing.T) {
	runtimeCaps := []string{"CAP_SYS_ADMIN", "CAP_SYS_RAWIO", "CAP_NET_ADMIN"}
	for _, tc := range []struct {
		name      string
		userNS    bool
		wantRawIO bool
		wantCaps  int
	}{
		{name: "host users", wantRawIO: true, wantCaps: 3},
		{name: "user namespace", userNS: true, wantCaps: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := &specs.Spec{Process: &specs.Process{}, Linux: &specs.Linux{}}
			if tc.userNS {
				spec.Linux.Namespaces = []specs.LinuxNamespace{{Type: specs.UserNamespace}}
			}
			applyNestedSystemSecurity(spec, runtimeCaps)
			for _, caps := range [][]string{
				spec.Process.Capabilities.Bounding,
				spec.Process.Capabilities.Effective,
				spec.Process.Capabilities.Inheritable,
				spec.Process.Capabilities.Permitted,
				spec.Process.Capabilities.Ambient,
			} {
				if got := strings.Contains(strings.Join(caps, ","), "CAP_SYS_RAWIO"); got != tc.wantRawIO {
					t.Fatalf("CAP_SYS_RAWIO present = %t in %v; want %t", got, caps, tc.wantRawIO)
				}
				if len(caps) != tc.wantCaps {
					t.Fatalf("unexpected capabilities: %v", caps)
				}
			}
		})
	}
	if runtimeCaps[1] != "CAP_SYS_RAWIO" {
		t.Fatalf("runtime capabilities changed: %v", runtimeCaps)
	}
}

func TestDisabledRootfsAnnotationDoesNotCreateSpecialMounts(t *testing.T) {
	for _, raw := range []string{"", "false"} {
		spec := &specs.Spec{Annotations: map[string]string{liteRootfsAnnotation: raw}}
		if liteRootfsEnabled(spec) {
			t.Fatalf("annotation %q enabled rootfs", raw)
		}
		if err := addLiteSpecialMounts(spec); err != nil {
			t.Fatalf("annotation %q: %v", raw, err)
		}
		if len(spec.Mounts) != 0 {
			t.Fatalf("annotation %q created mounts", raw)
		}
	}
}

func TestLiteWritableCgroupOnlyChangesCgroupMount(t *testing.T) {
	spec := &specs.Spec{Mounts: []specs.Mount{
		{Type: "cgroup", Source: "cgroup", Destination: "/sys/fs/cgroup", Options: []string{"nosuid", "ro"}},
		{Type: "bind", Source: "/host", Destination: "/data", Options: []string{"ro"}},
	}}
	liteWritableCgroup(spec)
	if got := spec.Mounts[0].Options[1]; got != "rw" {
		t.Fatalf("cgroup mount remains %q", got)
	}
	if got := spec.Mounts[1].Options[0]; got != "ro" {
		t.Fatalf("unrelated bind mount changed to %q", got)
	}
}

func TestLiteWritableCgroupReplacesCRIImageVolume(t *testing.T) {
	volume := "/var/lib/rancher/k3s/agent/containerd/io.containerd.grpc.v1.cri/containers/abc/volumes/def"
	spec := &specs.Spec{Mounts: []specs.Mount{
		{Type: "bind", Source: volume, Destination: "/sys/fs/cgroup", Options: []string{"rbind", "rprivate", "rw"}, UIDMappings: []specs.LinuxIDMapping{{ContainerID: 0, HostID: 100000, Size: 65536}}},
		{Type: "bind", Source: "/host/cgroup", Destination: "/sys/fs/cgroup", Options: []string{"ro"}},
	}}
	liteWritableCgroup(spec)
	mount := spec.Mounts[0]
	if mount.Type != "cgroup" || mount.Source != "cgroup" || len(mount.UIDMappings) != 0 || strings.Contains(strings.Join(mount.Options, ","), "ro") {
		t.Fatalf("image volume still hides cgroup2: %#v", mount)
	}
	if spec.Mounts[1].Source != "/host/cgroup" || spec.Mounts[1].Options[0] != "ro" {
		t.Fatalf("unrelated mount changed: %#v", spec.Mounts[1])
	}

	for _, source := range []string{"/host/cgroup", "/volumes/def", "/io.containerd.grpc.v1.cri/containers/abc/volumes"} {
		if liteCRIAnonymousVolume(source) {
			t.Fatalf("mistook %q for a CRI image volume", source)
		}
	}
}

func TestSpecialMountConfigurationDelegatedToFS(t *testing.T) {
	spec := &specs.Spec{Mounts: []specs.Mount{
		{Source: "/kubelet/volume", Destination: "/var/lib/kubelet", Type: "bind", Options: []string{"rbind", "rprivate"}},
		{Source: "/other", Destination: "/other", Type: "bind"},
	}, Root: &specs.Root{Path: t.TempDir()}, Annotations: map[string]string{
		liteRootfsAnnotation: `[{"name":"app","volumeName":"rootfs","path":"containers/app","persistentSpecialMounts":true,"specialPath":["/srv/data"]}]`,
		liteContainerName:    "app", liteSandboxUID: "pod-uid",
	}}
	if err := addLiteSpecialMounts(spec); err != nil {
		t.Fatal(err)
	}
	if len(spec.Mounts) != 1 || spec.Mounts[0].Destination != "/other" {
		t.Fatalf("old special mount retained: %#v", spec.Mounts)
	}
	if spec.Annotations[liteSpecialAnnotation] == "" || spec.Annotations[liteNestedContainerAnnotation] != "true" {
		t.Fatalf("missing FS handoff annotation: %#v", spec.Annotations)
	}
}

func TestDirEmptyIgnoresLostFound(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "lost+found"), 0o700); err != nil {
		t.Fatal(err)
	}
	empty, err := dirEmpty(dir)
	if err != nil || !empty {
		t.Fatalf("dirEmpty() = %v, %v; want true, nil", empty, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "marker"), []byte("x"), 0o640); err != nil {
		t.Fatal(err)
	}
	empty, err = dirEmpty(dir)
	if err != nil || empty {
		t.Fatalf("dirEmpty() = %v, %v; want false, nil", empty, err)
	}
}

func TestInitLiteVolumesWithoutAnnotation(t *testing.T) {
	podsDir, rootfs := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(rootfs, "data", "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootfs, "data", "nested", "image.txt"), []byte("image"), 0o640); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(podsDir, "pod-uid", "volumes", "kubernetes.io~csi", "data", "mount")
	if err := os.MkdirAll(source, 0o755); err != nil {
		t.Fatal(err)
	}
	spec := &specs.Spec{
		Root: &specs.Root{Path: rootfs},
		Annotations: map[string]string{
			liteContainerName: "app",
			liteSandboxUID:    "pod-uid",
		},
		Mounts: []specs.Mount{{Source: source, Destination: "/data", Type: "bind", Options: []string{"rw"}}},
	}
	if err := initLiteVolumesAt(spec, podsDir); err != nil {
		t.Fatal(err)
	}
	if got := string(mustRead(t, filepath.Join(source, "nested", "image.txt"))); got != "image" {
		t.Fatalf("initialized content = %q", got)
	}
	if err := os.WriteFile(filepath.Join(source, "nested", "image.txt"), []byte("persistent"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := initLiteVolumesAt(spec, podsDir); err != nil {
		t.Fatal(err)
	}
	if got := string(mustRead(t, filepath.Join(source, "nested", "image.txt"))); got != "persistent" {
		t.Fatalf("existing content overwritten: %q", got)
	}
}

func TestDetectLitePVCSourceSkipsNonPVCAndValidatesSubPath(t *testing.T) {
	podsDir := t.TempDir()
	emptyDir := filepath.Join(podsDir, "pod-uid", "volumes", "kubernetes.io~empty-dir", "cache")
	if err := os.MkdirAll(emptyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, ok := detectLitePVCSourceAt(emptyDir, "pod-uid", "app", podsDir); ok {
		t.Fatal("emptyDir must not be treated as PVC")
	}
	if err := os.MkdirAll(filepath.Join(podsDir, "pod-uid", "volumes", "kubernetes.io~csi", "data", "mount"), 0o755); err != nil {
		t.Fatal(err)
	}
	subpath := filepath.Join(podsDir, "pod-uid", "volume-subpaths", "data", "app", "0")
	if err := os.MkdirAll(subpath, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, ok := detectLitePVCSourceAt(subpath, "pod-uid", "app-123", podsDir); !ok {
		t.Fatal("CSI subPath must be detected")
	}
}

func TestDetectLitePVCSourceAcceptsK3sLocalPath(t *testing.T) {
	podsDir := t.TempDir()
	source := filepath.Join(podsDir, "pod-uid", "volumes", "kubernetes.io~local-volume", "pvc-uid")
	if err := os.MkdirAll(source, 0o755); err != nil {
		t.Fatal(err)
	}
	if got, ok := detectLitePVCSourceAt(source, "pod-uid", "app", podsDir); !ok || got != source {
		t.Fatalf("local-path PVC = %q, %v; want %q, true", got, ok, source)
	}
}

func TestCopyDirPreservesSymlinkAndMode(t *testing.T) {
	src, dst := t.TempDir(), filepath.Join(t.TempDir(), "dst")
	if err := os.Mkdir(filepath.Join(src, "nested"), 0o750); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(src, "nested", "file")
	if err := os.WriteFile(file, []byte("payload"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("nested/file", filepath.Join(src, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := copyDir(src, dst); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	copied, err := os.Stat(filepath.Join(dst, "nested", "file"))
	if err != nil {
		t.Fatal(err)
	}
	if string(mustRead(t, filepath.Join(dst, "nested", "file"))) != "payload" || copied.Mode().Perm() != info.Mode().Perm() {
		t.Fatalf("copied file content or mode mismatch: %q %o", mustRead(t, filepath.Join(dst, "nested", "file")), copied.Mode().Perm())
	}
	link, err := os.Readlink(filepath.Join(dst, "link"))
	if err != nil || link != "nested/file" {
		t.Fatalf("copied link = %q, %v", link, err)
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
