package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/w7panel/sysrunc/fs/internal/runtimeconfig"
)

func process(t *testing.T, root, pid, exe, comm, args string) {
	t.Helper()
	node := filepath.Join(root, "node")
	if err := os.MkdirAll(node, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "self"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(node, filepath.Join(root, "self/root")); err != nil && !os.IsExist(err) {
		t.Fatal(err)
	}
	dir := filepath.Join(root, pid)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(node, filepath.Join(dir, "root")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(exe, filepath.Join(dir, "exe")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "comm"), []byte(comm), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cmdline"), []byte(args), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestRenderUsesStagedRoutesDuringWrapperUpgrade(t *testing.T) {
	m, err := runtimeconfig.ParseEffective([]byte("version=3\n[plugins.'io.containerd.cri.v1.runtime'.containerd]\ndefault_runtime_name='runc'\n[plugins.'io.containerd.cri.v1.runtime'.containerd.runtimes.runc]\nruntime_type='io.containerd.runc.v2'\n[plugins.'io.containerd.cri.v1.runtime'.containerd.runtimes.runc.options]\nBinaryName='/usr/bin/sysrunc-oci-runtime-old'\n"))
	if err != nil {
		t.Fatal(err)
	}
	state := runtimeconfig.RouteState{DefaultHandler: "runc", Routes: []runtimeconfig.HandlerRoute{{Handler: "runc", Wrapper: "/usr/bin/sysrunc-oci-runtime-new", Upstream: "/usr/bin/runc", Original: map[string]any{"runtime_type": "io.containerd.runc.v2", "options": map[string]any{"BinaryName": "/usr/bin/runc"}}, OriginalPresent: true}}}
	statePath := filepath.Join(t.TempDir(), "routes.json")
	data, _ := json.Marshal(state)
	if err := os.WriteFile(statePath, data, 0600); err != nil {
		t.Fatal(err)
	}
	out, err := os.CreateTemp(t.TempDir(), "render-*")
	if err != nil {
		t.Fatal(err)
	}
	oldStdout := os.Stdout
	os.Stdout = out
	defer func() { os.Stdout = oldStdout; out.Close() }()
	if err := runMulti(m, os.Getpid(), "", "/usr/bin/sysrunc-oci-runtime", "", "config", "", statePath); err != nil {
		t.Fatal(err)
	}
	rendered, err := os.ReadFile(out.Name())
	if err != nil || !strings.Contains(string(rendered), "sysrunc-oci-runtime-new") {
		t.Fatalf("staged wrapper missing: %s %v", rendered, err)
	}
	if err := out.Truncate(0); err != nil {
		t.Fatal(err)
	}
	if _, err := out.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	if err := runMulti(m, os.Getpid(), "", "/usr/bin/sysrunc-oci-runtime", "", "wrappers", "", statePath); err != nil {
		t.Fatal(err)
	}
	rows, err := os.ReadFile(out.Name())
	if err != nil || string(rows) != "/usr/bin/sysrunc-oci-runtime-new\t/usr/bin/runc\n" {
		t.Fatalf("unexpected staged wrappers: %q %v", rows, err)
	}
}

func TestContainerdSelection(t *testing.T) {
	root := t.TempDir()
	process(t, root, "10", "/usr/bin/containerd", "containerd", "containerd\x00--config\x00/custom/config.toml\x00")
	process(t, root, "20", "/usr/bin/containerd", "containerd", "containerd\x00-c=/other/config.toml\x00")
	if _, _, err := findContainerdIn(root, 0, ""); err == nil {
		t.Fatal("ambiguous process accepted")
	}
	pid, path, err := findContainerdIn(root, 0, "/custom/config.toml")
	if err != nil || pid != 10 || path != "/custom/config.toml" {
		t.Fatalf("%d %s %v", pid, path, err)
	}
	pid, _, err = findContainerdIn(root, 20, "")
	if err != nil || pid != 20 {
		t.Fatalf("%d %v", pid, err)
	}
}

func TestEmbeddedK3sSelection(t *testing.T) {
	root := t.TempDir()
	process(t, root, "1", "/bin/k3s", "k3s-server", "/bin/k3s server    ")
	process(t, root, "42", "/bin/k3s", "containerd\n", "containerd     ")
	if _, _, err := findContainerdIn(root, 0, ""); err == nil {
		t.Fatal("embedded config cannot be inferred from rewritten argv")
	}
	pid, path, err := findContainerdIn(root, 0, "/var/lib/rancher/k3s/agent/etc/containerd/config.toml")
	if err != nil || pid != 42 || path == "" {
		t.Fatalf("%d %s %v", pid, path, err)
	}
}

func TestIgnoresNestedContainerd(t *testing.T) {
	root := t.TempDir()
	process(t, root, "10", "/bin/k3s", "containerd", "containerd   ")
	process(t, root, "20", "/bin/k3s", "containerd", "containerd   ")
	if err := os.Remove(filepath.Join(root, "20/root")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "20/root")); err != nil {
		t.Fatal(err)
	}
	pid, _, err := findContainerdIn(root, 0, "/var/lib/rancher/k3s/agent/etc/containerd/config.toml")
	if err != nil || pid != 10 {
		t.Fatalf("%d %v", pid, err)
	}
}
