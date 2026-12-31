package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	specs "github.com/opencontainers/runtime-spec/specs-go"
)

func TestHookIgnoresOrdinaryOCIContainer(t *testing.T) {
	bundle := t.TempDir()
	data, err := json.Marshal(specs.Spec{Annotations: map[string]string{"sysrunc.io/fs": "false"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundle, "config.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	state, err := json.Marshal(specs.State{ID: "container", Pid: os.Getpid(), Bundle: bundle})
	if err != nil {
		t.Fatal(err)
	}
	input, err := os.CreateTemp(t.TempDir(), "state")
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	if _, err := input.Write(state); err != nil {
		t.Fatal(err)
	}
	if _, err := input.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	if err := run(input); err != nil {
		t.Fatal(err)
	}
}

func TestHookRegistersThenMountsAfterOCIProcessStarts(t *testing.T) {
	bundle := t.TempDir()
	spec := specs.Spec{
		Annotations: map[string]string{"sysrunc.io/fs": "true", "sysrunc.io/ticker": "true"},
		Hostname:    "nested",
		Process:     &specs.Process{},
		Root:        &specs.Root{Readonly: true},
		Linux: &specs.Linux{
			Namespaces:    []specs.LinuxNamespace{{Type: specs.UserNamespace}, {Type: specs.CgroupNamespace}},
			UIDMappings:   []specs.LinuxIDMapping{{HostID: 100000, Size: 65536}},
			GIDMappings:   []specs.LinuxIDMapping{{HostID: 100000, Size: 65536}},
			ReadonlyPaths: []string{"/proc/sys"},
		},
	}
	data, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundle, "config.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	state, err := json.Marshal(specs.State{ID: "container", Pid: os.Getpid(), Bundle: bundle})
	if err != nil {
		t.Fatal(err)
	}
	var calls []string
	ops := fsOps{
		preRegister: func(spec *specs.Spec, id string) error {
			calls = append(calls, "pre-register")
			if id != "container" || spec.Hostname != "nested" {
				t.Fatalf("pre-register = (%q, %q)", id, spec.Hostname)
			}
			return nil
		},
		register: func(spec *specs.Spec, id string, pid int, start uint64) error {
			calls = append(calls, "register")
			if id != "container" || pid != os.Getpid() || start == 0 || spec.Hostname != "nested" || spec.Annotations["sysrunc.io/ticker"] != "true" || len(spec.Linux.ReadonlyPaths) != 1 {
				t.Fatalf("unexpected registration: id=%q pid=%d start=%d spec=%+v", id, pid, start, spec)
			}
			return nil
		},
		mount: func(spec *specs.Spec, id string, pid int) error {
			calls = append(calls, "mount")
			if id != "container" || pid != os.Getpid() || spec.Root == nil || !spec.Root.Readonly {
				t.Fatalf("unexpected mount: id=%q pid=%d spec=%+v", id, pid, spec.Root)
			}
			return nil
		},
		unregister: func(string, int, uint64) error {
			t.Fatal("successful hook unregistered the container")
			return nil
		},
	}
	if err := runWithOps(bytes.NewReader(state), ops); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || calls[0] != "pre-register" || calls[1] != "register" {
		t.Fatalf("registration calls = %v", calls)
	}
	if err := runWithOps(bytes.NewReader(state), ops, "--mount"); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 3 || calls[0] != "pre-register" || calls[1] != "register" || calls[2] != "mount" {
		t.Fatalf("calls = %v", calls)
	}
}

func TestHookRecoversOptedInK3sShimAfterCreate(t *testing.T) {
	bundle := t.TempDir()
	spec := specs.Spec{
		Annotations: map[string]string{
			"sysrunc.io/fs": "true", "sysrunc.io/inner-shim-proxy": "true",
			"io.kubernetes.cri.container-name": "k3s-server",
		},
		Process: &specs.Process{}, Root: &specs.Root{}, Linux: &specs.Linux{
			Namespaces:  []specs.LinuxNamespace{{Type: specs.UserNamespace}, {Type: specs.CgroupNamespace}},
			UIDMappings: []specs.LinuxIDMapping{{HostID: 100000, Size: 65536}},
			GIDMappings: []specs.LinuxIDMapping{{HostID: 100000, Size: 65536}},
		},
	}
	data, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundle, "config.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	state, err := json.Marshal(specs.State{ID: "k3s", Pid: os.Getpid(), Bundle: bundle})
	if err != nil {
		t.Fatal(err)
	}
	var calls []string
	if err := runWithOps(bytes.NewReader(state), fsOps{
		registerProxy: func(pid int) error {
			if pid != os.Getpid() {
				t.Fatal("wrong proxy identity")
			}
			calls = append(calls, "proxy")
			return nil
		},
		recoverShim: func(_ *specs.Spec, _ int) error { calls = append(calls, "recover"); return nil },
		preRegister: func(_ *specs.Spec, _ string) error { calls = append(calls, "pre-register"); return nil },
		register:    func(_ *specs.Spec, _ string, _ int, _ uint64) error { calls = append(calls, "register"); return nil },
		unregister:  func(_ string, _ int, _ uint64) error { return nil },
	}); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(calls); got != "[pre-register register proxy]" {
		t.Fatalf("hook order = %s", got)
	}
	if err := runWithOps(bytes.NewReader(state), fsOps{
		recoverShim: func(_ *specs.Spec, _ int) error { calls = append(calls, "recover"); return nil },
	}, "--recover-shim"); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(calls); got != "[pre-register register proxy recover]" {
		t.Fatalf("hook order = %s", got)
	}
	var rolledBack bool
	if err := runWithOps(bytes.NewReader(state), fsOps{
		preRegister:   func(*specs.Spec, string) error { return nil },
		register:      func(*specs.Spec, string, int, uint64) error { return nil },
		registerProxy: func(int) error { return fmt.Errorf("identity storage unavailable") },
		unregister:    func(string, int, uint64) error { rolledBack = true; return nil },
	}); err == nil || !rolledBack {
		t.Fatalf("proxy registration failure did not roll back FS registration: %v, %v", err, rolledBack)
	}
	delete(spec.Annotations, "sysrunc.io/inner-shim-proxy")
	data, err = json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundle, "config.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := runWithOps(bytes.NewReader(state), fsOps{
		recoverShim: func(_ *specs.Spec, _ int) error { t.Fatal("unopted container recovered"); return nil },
	}, "--recover-shim"); err == nil {
		t.Fatal("unopted container accepted shim recovery")
	}
}

func TestHookSendsRootfsOnlySpecialMountWithoutFSRegistration(t *testing.T) {
	bundle := t.TempDir()
	spec := specs.Spec{Annotations: map[string]string{"sysrunc.io/persistent-special": `{"containerName":"app"}`}}
	data, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundle, "config.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	state, err := json.Marshal(specs.State{ID: "container", Pid: os.Getpid(), Bundle: bundle})
	if err != nil {
		t.Fatal(err)
	}
	called := false
	unexpected := func(*specs.Spec, string) error { t.Fatal("rootfs-only container pre-registered with FS"); return nil }
	if err := runWithOps(bytes.NewReader(state), fsOps{
		preRegister: unexpected,
		register: func(*specs.Spec, string, int, uint64) error {
			t.Fatal("rootfs-only container registered with FS")
			return nil
		},
		mount: func(got *specs.Spec, id string, pid int) error {
			called = true
			if id != "container" || pid != os.Getpid() || got.Annotations["sysrunc.io/persistent-special"] == "" {
				t.Fatalf("wrong special mount request: id=%q pid=%d", id, pid)
			}
			return nil
		},
		unregister: func(string, int, uint64) error { t.Fatal("rootfs-only container unregistered from FS"); return nil },
	}, "--mount"); err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Fatal("rootfs-only special mount was skipped")
	}
}
