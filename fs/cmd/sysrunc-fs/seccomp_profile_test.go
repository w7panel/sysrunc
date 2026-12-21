package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	specs "github.com/opencontainers/runtime-spec/specs-go"
	"github.com/w7panel/sysrunc/fs/internal/oci"
)

func TestWriteSeccompProfiles(t *testing.T) {
	if err := writeSeccompProfiles("relative/kubelet"); err == nil {
		t.Fatal("accepted a relative kubelet root")
	}
	root := t.TempDir()
	if err := writeSeccompProfiles(root); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "seccomp", oci.SeccompProfileName)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var profile specs.LinuxSeccomp
	if err := json.Unmarshal(data, &profile); err != nil {
		t.Fatal(err)
	}
	if profile.ListenerPath != oci.ListenerPath || profile.DefaultAction != specs.ActAllow {
		t.Fatalf("incorrect FS listener profile: %+v", profile)
	}
	notify := map[string]bool{}
	for _, rule := range profile.Syscalls {
		if rule.Action != specs.ActNotify || len(rule.Names) != 1 {
			t.Fatalf("incorrect FS syscall rule: %+v", rule)
		}
		notify[rule.Names[0]] = true
	}
	for _, name := range []string{"mount", "umount2", "sysinfo", "openat", "openat2", "statx", "getdents64"} {
		if !notify[name] {
			t.Fatalf("missing notification for %s", name)
		}
	}
	if err := writeSeccompProfiles(root); err != nil {
		t.Fatal("rewrite generated profile:", err)
	}
}
