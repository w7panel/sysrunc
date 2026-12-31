package runtimeconfig

import (
	"fmt"
	"testing"
)

func TestInnerOOMConfigAndHostPreservation(t *testing.T) {
	for _, version := range []int{2, 3, 4} {
		for _, original := range []string{"", "restrict_oom_score_adj = false", "restrict_oom_score_adj = true"} {
			for _, inner := range []bool{false, true} {
				t.Run(fmt.Sprintf("v%d/%s/inner=%t", version, original, inner), func(t *testing.T) {
					plugin := V3
					if version == 2 {
						plugin = V2
					}
					m, err := ParseEffective([]byte(fmt.Sprintf("version = %d\n[plugins.'%s']\n%s\nenable_selinux = false\n", version, plugin, original)))
					if err != nil {
						t.Fatal(err)
					}
					if inner {
						if err := ConfigureInnerRuntime(m); err != nil {
							t.Fatal(err)
						}
					}
					state := RouteState{DefaultHandler: "runc", Routes: []HandlerRoute{{Handler: "runc", Wrapper: "/usr/bin/adapter", Original: map[string]any{"runtime_type": "io.containerd.runc.v2"}}}}
					data, err := ApplyRoutes(m, state, "")
					if err != nil {
						t.Fatal(err)
					}
					rendered, err := ParseEffective(data)
					if err != nil {
						t.Fatal(err)
					}
					cri := table(table(rendered, "plugins"), plugin)
					got, present := cri["restrict_oom_score_adj"]
					wantPresent := inner || original != ""
					want := inner || original == "restrict_oom_score_adj = true"
					if present != wantPresent || (present && got != want) {
						t.Fatalf("OOM 配置错误：got=%v present=%t，want=%t present=%t", got, present, want, wantPresent)
					}
					if cri["enable_selinux"] != false {
						t.Fatal("修改了无关的 CRI 配置")
					}
				})
			}
		}
	}
}
