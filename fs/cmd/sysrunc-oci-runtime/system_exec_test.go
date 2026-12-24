package main

import (
	"encoding/json"
	specs "github.com/opencontainers/runtime-spec/specs-go"
	"os"
	"path/filepath"
	"testing"
)

func TestCRIExecUsesSystemContainerPolicy(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(map[bool]string{false: "rootfs-only", true: "fs"}[enabled], func(t *testing.T) {
			dir := t.TempDir()
			spec := specs.Spec{Annotations: map[string]string{"sysrunc.io/rootfs-rw-layer": "[]"}, Process: &specs.Process{Capabilities: &specs.LinuxCapabilities{Bounding: []string{"CAP_SYS_ADMIN"}}}, Linux: &specs.Linux{Namespaces: []specs.LinuxNamespace{{Type: specs.UserNamespace}, {Type: specs.CgroupNamespace}}, UIDMappings: []specs.LinuxIDMapping{{HostID: 100000, Size: 65536}}, GIDMappings: []specs.LinuxIDMapping{{HostID: 100000, Size: 65536}}}}
			if enabled {
				spec.Annotations["sysrunc.io/fs"] = "true"
			}
			write := func(name string, value any) {
				t.Helper()
				data, err := json.Marshal(value)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			write("config.json", spec)
			write("state.json", specs.State{ID: "test", Pid: 1, Bundle: dir})
			write("process.json", specs.Process{ApparmorProfile: "cri-default", Capabilities: &specs.LinuxCapabilities{Bounding: []string{"CAP_CHOWN"}}})
			runtimePath := filepath.Join(dir, "runtime")
			if err := os.WriteFile(runtimePath, []byte("#!/bin/sh\ncat \"$TEST_STATE_FILE\"\n"), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("TEST_STATE_FILE", filepath.Join(dir, "state.json"))
			processPath := filepath.Join(dir, "process.json")
			before, _ := os.ReadFile(processPath)
			if err := prepareExecProcess(runtimePath, []string{"exec", "--process", processPath, "test"}, 0); err != nil {
				t.Fatal(err)
			}
			after, _ := os.ReadFile(processPath)
			if !enabled && string(before) != string(after) {
				t.Fatal("rootfs-only exec was changed")
			}
			var process specs.Process
			if err := json.Unmarshal(after, &process); err != nil {
				t.Fatal(err)
			}
			if enabled && (process.ApparmorProfile != "" || len(process.Capabilities.Effective) != 1 || process.Capabilities.Effective[0] != "CAP_SYS_ADMIN") {
				t.Fatal("exec policy missing")
			}
		})
	}
}
