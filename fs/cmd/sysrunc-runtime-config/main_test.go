package main

import (
	"os"
	"path/filepath"
	"testing"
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
