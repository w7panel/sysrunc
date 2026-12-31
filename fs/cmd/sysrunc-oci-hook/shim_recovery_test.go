package main

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestRecoverInnerShimBeforeContainerdStarts(t *testing.T) {
	const oldRelease = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const newRelease = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	root := t.TempDir()
	for _, dir := range []string{"run/sysrunc/shim-proxy", "var/lib/rancher/k3s/sysrunc-inner", "usr/local/bin", "bin"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	listener, err := net.Listen("unix", filepath.Join(root, "run/sysrunc/shim-proxy/proxy.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if err := os.WriteFile(filepath.Join(root, "bin", shimName), []byte("native"), 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(root, "var/lib/rancher/k3s/sysrunc-inner/current")
	link := filepath.Join(root, "usr/local/bin", shimName)
	fd, err := unix.Open(root, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)

	// An old release lacks the proxy launcher. The native entry breaks the
	// circular dependency so the installer upgrade Job can be created.
	if err := os.WriteFile(marker, []byte(oldRelease+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := recoverInnerShimAt(fd, os.Getpid()); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.Readlink(link); got != nativeShim {
		t.Fatalf("old release shim = %q", got)
	}

	// Once a new release exists, a later K3s start restores the proxy entry.
	newBinary := filepath.Join(root, innerReleaseRoot, newRelease, "bin/generic/sysrunc-oci-shim")
	if err := os.MkdirAll(filepath.Dir(newBinary), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newBinary, []byte("proxy"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(marker, []byte(newRelease+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := recoverInnerShimAt(fd, os.Getpid()); err != nil {
		t.Fatal(err)
	}
	want := "/" + innerReleaseRoot + newRelease + "/bin/generic/sysrunc-oci-shim"
	if got, _ := os.Readlink(link); got != want {
		t.Fatalf("new release shim = %q, want %q", got, want)
	}
	if err := recoverInnerShimAt(fd, os.Getpid()); err != nil {
		t.Fatalf("idempotent recovery: %v", err)
	}

	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/unrelated/shim", link); err != nil {
		t.Fatal(err)
	}
	if err := recoverInnerShimAt(fd, os.Getpid()); err == nil || !strings.Contains(err.Error(), "unrelated") {
		t.Fatalf("unrelated link was accepted: %v", err)
	}
	if got, _ := os.Readlink(link); got != "/unrelated/shim" {
		t.Fatalf("unrelated link changed to %q", got)
	}
}

func TestRecoverInnerShimRequiresValidState(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "run/sysrunc/shim-proxy"), 0o755); err != nil {
		t.Fatal(err)
	}
	fd, err := unix.Open(root, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	if err := recoverInnerShimAt(fd, os.Getpid()); err == nil {
		t.Fatal("missing proxy socket was accepted")
	}
	listener, err := net.Listen("unix", filepath.Join(root, "run/sysrunc/shim-proxy/proxy.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if err := recoverInnerShimAt(fd, os.Getpid()); err != nil {
		t.Fatalf("fresh inner node should not need a link: %v", err)
	}
	marker := filepath.Join(root, "var/lib/rancher/k3s/sysrunc-inner/current")
	if err := os.MkdirAll(filepath.Dir(marker), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(marker, []byte("../../escape"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := recoverInnerShimAt(fd, os.Getpid()); err == nil || !strings.Contains(err.Error(), "invalid inner release") {
		t.Fatalf("invalid release was accepted: %v", err)
	}
}
