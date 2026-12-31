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

func TestNestedInitScopePath(t *testing.T) {
	for _, tc := range []struct {
		cgroup string
		want   string
	}{
		{"0::/system.slice/test-container/init.scope\n", "/sys/fs/cgroup/system.slice/test-container/init.scope"},
		{"0::/system.slice/test-container\n", ""},
		{"0::/system.slice/../other/init.scope\n", ""},
		{"0::/system.slice/test-container/init.scope\n0::/other\n", ""},
		{"1:name=/system.slice/test-container/init.scope\n", ""},
	} {
		if got := nestedInitScopePath(tc.cgroup); got != tc.want {
			t.Errorf("nestedInitScopePath(%q) = %q, want %q", tc.cgroup, got, tc.want)
		}
	}
}

func TestDeleteWithNestedScopeRetry(t *testing.T) {
	runtimePath := filepath.Join(t.TempDir(), "runtime")
	if err := os.WriteFile(runtimePath, []byte("#!/bin/sh\n[ -d \"$TEST_SCOPE\" ] && exit 42\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name         string
		keepNonempty bool
		wantCode     int
	}{
		{name: "empty scope removed"},
		{name: "nonempty scope retained", keepNonempty: true, wantCode: 42},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scope := filepath.Join(t.TempDir(), "init.scope")
			if err := os.Mkdir(scope, 0700); err != nil {
				t.Fatal(err)
			}
			if tc.keepNonempty {
				if err := os.WriteFile(filepath.Join(scope, "busy"), nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("TEST_SCOPE", scope)
			err := deleteWithNestedScopeRetry(runtimePath, []string{"delete", "--force", "id"}, scope)
			if tc.wantCode == 0 && err != nil {
				t.Fatalf("delete retry: %v", err)
			}
			if tc.wantCode != 0 {
				exit, ok := err.(containerExitError)
				if !ok || exit.code != tc.wantCode {
					t.Fatalf("delete error = %v, want exit %d", err, tc.wantCode)
				}
			}
			_, statErr := os.Stat(scope)
			if gotRetained := statErr == nil; gotRetained != tc.keepNonempty {
				t.Fatalf("scope retained = %t, want %t", gotRetained, tc.keepNonempty)
			}
		})
	}
}
