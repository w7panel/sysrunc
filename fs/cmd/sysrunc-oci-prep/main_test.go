package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	specs "github.com/opencontainers/runtime-spec/specs-go"
)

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
	if spec.Linux.Seccomp == nil || spec.Linux.Seccomp.ListenerPath != "/run/sysrunc/sysfs-seccomp.sock" {
		t.Fatalf("seccomp = %+v", spec.Linux.Seccomp)
	}
	if len(spec.Linux.Seccomp.Syscalls) == 0 {
		t.Fatal("seccomp notification rules missing")
	}
}
