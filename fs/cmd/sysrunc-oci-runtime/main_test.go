package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSelectedRuntimePath(t *testing.T) {
	self := filepath.Join(t.TempDir(), "sysrunc-oci-runtime")
	t.Setenv("SYSRUNC_OCI_RUNTIME", "")
	if err := os.WriteFile(self+".runtime", []byte("/usr/sbin/runc\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := selectedRuntimePath(self); err != nil || got != "/usr/sbin/runc" {
		t.Fatalf("configured runtime = %q, %v", got, err)
	}
	t.Setenv("SYSRUNC_OCI_RUNTIME", "/opt/bin/crun")
	if got, err := selectedRuntimePath(self); err != nil || got != "/opt/bin/crun" {
		t.Fatalf("environment runtime = %q, %v", got, err)
	}
	t.Setenv("SYSRUNC_OCI_RUNTIME", "relative/runc")
	if _, err := selectedRuntimePath(self); err == nil {
		t.Fatal("relative runtime path was accepted")
	}
}

func TestBundleForRuntimeCreate(t *testing.T) {
	for _, tc := range []struct {
		args    []string
		want    string
		prepare bool
	}{
		{[]string{"--root", "/tmp/state", "create", "-b", "/tmp/bundle", "id"}, "/tmp/bundle", true},
		{[]string{"run", "id", "--bundle=/tmp/other"}, "/tmp/other", true},
		{[]string{"exec", "id", "/bin/sh"}, "", false},
		{[]string{"exec", "id", "run"}, "", false},
	} {
		bundle, prepare, err := bundleFor(tc.args)
		if err != nil || bundle != tc.want || prepare != tc.prepare {
			t.Fatalf("bundleFor(%v) = (%q, %t, %v), want (%q, %t)", tc.args, bundle, prepare, err, tc.want, tc.prepare)
		}
	}
	cwd, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	bundle, prepare, err := bundleFor([]string{"run", "id"})
	if err != nil || !prepare || bundle != cwd {
		t.Fatalf("default bundle = (%q, %t, %v)", bundle, prepare, err)
	}
}
