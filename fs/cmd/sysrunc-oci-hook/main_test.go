package main

import (
	"bytes"
	"encoding/json"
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

func TestHookRegistersAndMountsBeforeOCIProcessStarts(t *testing.T) {
	bundle := t.TempDir()
	spec := specs.Spec{
		Annotations: map[string]string{"sysrunc.io/fs": "true", "sysrunc.io/ticker": "true"},
		Hostname:    "nested",
		Root:        &specs.Root{Readonly: true},
		Linux: &specs.Linux{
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
		unregister: func(string) error {
			t.Fatal("successful hook unregistered the container")
			return nil
		},
	}
	if err := runWithOps(bytes.NewReader(state), ops); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 3 || calls[0] != "pre-register" || calls[1] != "register" || calls[2] != "mount" {
		t.Fatalf("calls = %v", calls)
	}
}
