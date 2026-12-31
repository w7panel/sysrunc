package oci

import (
	"testing"

	specs "github.com/opencontainers/runtime-spec/specs-go"
)

func TestPrepareNestedSysfs(t *testing.T) {
	for _, tc := range []struct {
		name, uidMap string
		options      []string
		wantBind     bool
	}{
		{"host runtime", "0 0 4294967295\n", []string{"rw"}, false},
		{"nested privileged sandbox", "0 301531136 65536\n", []string{"rw", "nosuid"}, true},
		{"nested ordinary sandbox", "0 301531136 65536\n", []string{"ro"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := &specs.Spec{Mounts: []specs.Mount{{Destination: "/sys", Source: "sysfs", Type: "sysfs", Options: tc.options}}}
			changed, err := prepareNestedSysfsWithUIDMap(spec, tc.uidMap)
			if err != nil || changed != tc.wantBind {
				t.Fatalf("changed=%t, err=%v", changed, err)
			}
			if tc.wantBind && (spec.Mounts[0].Type != "bind" || spec.Mounts[0].Source != "/sys") {
				t.Fatalf("nested sysfs mount = %+v", spec.Mounts[0])
			}
		})
	}
}
