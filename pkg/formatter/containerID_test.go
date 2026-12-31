package formatter

import (
	"fmt"
	"testing"
)

// 保持日志中短 ID 的既有行为，包括摘要前缀及不足 12 字节的 ID。
func TestContainerIDFormatting(t *testing.T) {
	for _, tc := range []struct{ id, want string }{
		{"", ""}, {"abc", "abc"}, {"0123456789ab", "0123456789ab"},
		{"0123456789abcdef", "0123456789ab"},
		{"sha256:0123456789abcdef", "0123456789ab"}, {"sha256:", ""},
		{"prefix:a:b", "a:b"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			id := ContainerID{ID: tc.id}
			if got := id.ShortID(); got != tc.want {
				t.Fatalf("ShortID = %q, want %q", got, tc.want)
			}
			if got := fmt.Sprint(id); got != tc.want {
				t.Fatalf("formatted ID = %q, want %q", got, tc.want)
			}
		})
	}
}
