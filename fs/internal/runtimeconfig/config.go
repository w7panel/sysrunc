// Package runtimeconfig 从节点的 containerd 配置生成独立 Sysrunc handler。
package runtimeconfig

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

const V2 = "io.containerd.grpc.v1.cri"
const V3 = "io.containerd.cri.v1.runtime"

func table(m map[string]any, key string) map[string]any {
	if v, ok := m[key].(map[string]any); ok {
		return v
	}
	v := map[string]any{}
	m[key] = v
	return v
}

// ParseEffective 解析目标 containerd 自身 config dump 的有效配置。
// 导入由同版本 containerd 处理；输出移除 imports，避免加载时重复合并。
func ParseEffective(data []byte) (map[string]any, error) {
	var m map[string]any
	if err := toml.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	if _, err := Plugin(m); err != nil {
		return nil, err
	}
	delete(m, "imports")
	return m, nil
}
func Plugin(m map[string]any) (string, error) {
	switch m["version"] {
	case int64(2):
		return V2, nil
	case int64(3), int64(4):
		return V3, nil
	}
	return "", fmt.Errorf("only containerd config versions 2, 3 and 4 are supported")
}
func Source(m map[string]any) (map[string]any, error) {
	plugin, err := Plugin(m)
	if err != nil {
		return nil, err
	}
	plugins, _ := m["plugins"].(map[string]any)
	cri, _ := plugins[plugin].(map[string]any)
	containerd, _ := cri["containerd"].(map[string]any)
	runtimes, _ := containerd["runtimes"].(map[string]any)
	source, _ := runtimes["runc"].(map[string]any)
	if len(source) == 0 {
		source = map[string]any{"runtime_type": "io.containerd.runc.v2"}
	}
	if source["runtime_type"] != "io.containerd.runc.v2" {
		return nil, fmt.Errorf("source runc handler must use io.containerd.runc.v2")
	}
	if p, _ := source["runtime_path"].(string); p != "" {
		return nil, fmt.Errorf("custom runtime_path needs explicit support")
	}
	return source, nil
}

// Resolve 必须在目标节点的文件系统视图中调用；PATH 来自目标 containerd。
func Resolve(source map[string]any, override, runtimePATH string) (string, string, error) {
	options, _ := source["options"].(map[string]any)
	binary, _ := options["BinaryName"].(string)
	if strings.Contains(filepath.Base(binary), "sysrunc-oci-runtime") {
		return "", "", fmt.Errorf("default runc still points to adapter; restore original configuration first")
	}
	origin := "runc.options.BinaryName"
	if override != "" {
		binary = override
		origin = "ociAdapter.upstreamRuntimePath"
	}
	if binary == "" {
		binary = "runc"
		origin = "containerd PATH"
	}
	if strings.ContainsAny(binary, "\r\n\x00") {
		return "", "", fmt.Errorf("invalid runtime path")
	}
	if override != "" && !filepath.IsAbs(override) {
		return "", "", fmt.Errorf("override must be absolute")
	}
	if !filepath.IsAbs(binary) {
		if strings.Contains(binary, "/") {
			return "", "", fmt.Errorf("relative runtime path is ambiguous")
		}
		resolved := ""
		for _, dir := range filepath.SplitList(runtimePATH) {
			if !filepath.IsAbs(dir) {
				continue
			}
			candidate := filepath.Join(dir, binary)
			if executable(candidate) {
				resolved = candidate
				break
			}
		}
		if resolved == "" {
			return "", "", fmt.Errorf("cannot resolve %s in containerd PATH; set upstreamRuntimePath", binary)
		}
		binary = resolved
	}
	resolved, err := filepath.EvalSymlinks(binary)
	if err != nil {
		return "", "", err
	}
	if !executable(resolved) {
		return "", "", fmt.Errorf("runtime is not executable: %s", resolved)
	}
	if strings.HasPrefix(filepath.Base(resolved), "sysrunc-oci-") {
		return "", "", fmt.Errorf("source points to Sysrunc adapter; restore original runc before installing")
	}
	// 符号链接改名也不可把 adapter 选为上游。
	self, _ := os.Executable()
	adapter := filepath.Join(filepath.Dir(self), "sysrunc-oci-runtime")
	a, aerr := os.Stat(adapter)
	b, berr := os.Stat(resolved)
	if aerr == nil && berr == nil && os.SameFile(a, b) {
		return "", "", fmt.Errorf("recursive adapter delegate")
	}
	return resolved, origin, nil
}
func executable(path string) bool {
	s, e := os.Stat(path)
	return e == nil && s.Mode().IsRegular() && s.Mode().Perm()&0111 != 0
}

// Generate 只覆盖独立 sysrunc handler；源 runc 表保持不变。
func Generate(m map[string]any, wrapper, snapshotterSocket string, handlerOnly bool) ([]byte, error) {
	source, err := Source(m)
	if err != nil {
		return nil, err
	}
	// TOML round trip 深拷贝，避免改写源 handler 的 options。
	raw, err := toml.Marshal(source)
	if err != nil {
		return nil, err
	}
	var handler map[string]any
	if err = toml.Unmarshal(raw, &handler); err != nil {
		return nil, err
	}
	table(handler, "options")["BinaryName"] = wrapper
	annotations, _ := handler["pod_annotations"].([]any)
	for _, key := range []string{"sysrunc.io/system-container", "sysrunc.io/rootfs-rw-layer", "sysrunc.io/rootfs-specialmounts", "sysrunc.io/fs", "sysrunc.io/ticker"} {
		found := false
		for _, a := range annotations {
			if a == key {
				found = true
			}
		}
		if !found {
			annotations = append(annotations, key)
		}
	}
	handler["pod_annotations"] = annotations
	if snapshotterSocket != "" {
		handler["snapshotter"] = "sysrunc"
	}
	plugin, _ := Plugin(m)
	if handlerOnly {
		m = map[string]any{}
	}
	table(table(table(table(m, "plugins"), plugin), "containerd"), "runtimes")["sysrunc"] = handler
	if snapshotterSocket != "" {
		table(m, "proxy_plugins")["sysrunc"] = map[string]any{"type": "snapshot", "address": snapshotterSocket, "capabilities": []string{"remap-ids"}}
		if plugin == V3 {
			table(table(table(table(m, "plugins"), "io.containerd.cri.v1.images"), "runtime_platforms"), "sysrunc")["snapshotter"] = "sysrunc"
		}
	}
	data, err := toml.Marshal(m)
	if err != nil || !handlerOnly {
		return data, err
	}
	lines := []string{}
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") && !ownedHeader(trimmed) {
			continue
		}
		lines = append(lines, line)
	}
	return []byte(strings.Join(lines, "\n")), nil
}
func ownedHeader(header string) bool {
	normalized := strings.NewReplacer("\"", "", "'", "", " ", "").Replace(header)
	return strings.Contains(normalized, ".containerd.runtimes.sysrunc]") || strings.Contains(normalized, ".containerd.runtimes.sysrunc.") || strings.HasPrefix(normalized, "[proxy_plugins.sysrunc]") || strings.Contains(normalized, ".runtime_platforms.sysrunc]")
}

// Template 保留原 K3s 模板，只替换 Sysrunc 自己的表；不修改源 runc。
func Template(original string, fragment []byte) string {
	if original == "" {
		original = "# Managed by Sysrunc nested runtime.\n{{ template \"base\" . }}\n"
	}
	lines := strings.Split(original, "\n")
	out := []string{}
	skip := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") {
			skip = ownedHeader(trimmed)
		}
		if !skip || strings.HasPrefix(trimmed, "{{") {
			out = append(out, line)
		}
	}
	return strings.TrimSpace(strings.Join(out, "\n")) + "\n\n" + string(fragment)
}
