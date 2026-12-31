package nsenter

import (
	"golang.org/x/sys/unix"
	"testing"
)

func TestInheritedSysfsFlags(t *testing.T) {
	for _, tc := range []struct {
		name, view string
		readonly   bool
	}{
		{"runc readonly superblock", "1 0 0:1 / /sys ro,nosuid,nodev - sysfs sysfs ro\n", true},
		{"crun readonly mount", "1 0 0:1 / /sys ro,nosuid,nodev - sysfs sysfs rw\n", false},
		{"writable sysfs", "1 0 0:1 / /sys rw - sysfs sysfs rw\n", false},
		{"other filesystem", "1 0 0:1 / /sys ro - tmpfs tmpfs ro\n", false},
		{"optional fields", "1 0 0:1 / /sys ro shared:2 master:1 - sysfs sysfs ro,nosuid\n", true},
		{"unrelated mount", "1 0 0:1 / /other ro - sysfs sysfs ro\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			flags := uintptr(unix.MS_NOSUID | unix.MS_NOEXEC | unix.MS_NODEV | unix.MS_RELATIME)
			want := flags
			if tc.readonly {
				want |= unix.MS_RDONLY
			}
			if got := inheritedSysfsFlags([]byte(tc.view), flags); got != want {
				t.Fatalf("flags=%#x, want %#x", got, want)
			}
		})
	}
}
