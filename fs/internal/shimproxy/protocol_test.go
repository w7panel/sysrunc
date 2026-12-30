package shimproxy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateStart(t *testing.T) {
	id := strings.Repeat("a", 64)
	cwd := "/run/k3s/containerd/io.containerd.runtime.v2.task/k8s.io/" + id
	args := []string{"-namespace", "k8s.io", "-address", "/run/k3s/containerd/containerd.sock", "-publish-binary", "/bin/containerd", "-id", id, "start"}
	if got, err := ValidateStart(args, cwd); err != nil || got != id {
		t.Fatalf("valid inner shim rejected: id=%q err=%v", got, err)
	}
	for name, change := range map[string]func([]string) ([]string, string){
		"wrong namespace": func(a []string) ([]string, string) { a[1] = "default"; return a, cwd },
		"wrong bundle":    func(a []string) ([]string, string) { return a, "/tmp/" + id },
		"wrong id":        func(a []string) ([]string, string) { a[7] = strings.Repeat("b", 64); return a, cwd },
		"not start":       func(a []string) ([]string, string) { a[8] = "delete"; return a, cwd },
	} {
		t.Run(name, func(t *testing.T) {
			changed, path := change(append([]string(nil), args...))
			if _, err := ValidateStart(changed, path); err == nil {
				t.Fatal("unsafe shim request accepted")
			}
		})
	}
}

func TestReadBundleSpecRejectsSymlink(t *testing.T) {
	dir := t.TempDir()
	other := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(other, []byte(`{"annotations":{"sysrunc.io/fs":"true"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, filepath.Join(dir, "config.json")); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := ReadBundleSpec(file); err == nil {
		t.Fatal("symlinked OCI spec accepted")
	}
	if err := os.Remove(filepath.Join(dir, "config.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"annotations":{"sysrunc.io/fs":"true"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	spec, err := ReadBundleSpec(file)
	if err != nil || spec.Annotations["sysrunc.io/fs"] != "true" {
		t.Fatalf("regular OCI spec rejected: spec=%+v err=%v", spec, err)
	}
}
