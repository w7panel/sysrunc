package linuxUtils

import (
	"os"
	"testing"
)

func TestShmSysctlProbeIntegration(t *testing.T) {
	if os.Getenv("SYSRUNC_LINUXUTILS_INTEGRATION") != "1" {
		t.Skip("set SYSRUNC_LINUXUTILS_INTEGRATION=1 in an isolated test environment")
	}
	before := map[string]string{}
	for _, path := range []string{"/proc/self/ns/user", "/proc/self/ns/ipc"} {
		value, err := os.Readlink(path)
		if err != nil {
			t.Fatal(err)
		}
		before[path] = value
	}
	for i := 0; i < 5; i++ {
		if _, err := ShmSysctlUserNamespaced(); err != nil {
			t.Fatalf("probe %d: %v", i, err)
		}
	}
	for path, want := range before {
		got, err := os.Readlink(path)
		if err != nil || got != want {
			t.Fatalf("parent namespace changed: %s: %q %v", path, got, err)
		}
	}
}
