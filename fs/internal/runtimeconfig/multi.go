package runtimeconfig

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// HandlerRoute records the node-local OCI delegate. No binary path is published to Kubernetes.
type HandlerRoute struct {
	Eligible         bool           `json:"eligible"`
	Handler          string         `json:"handler"`
	Wrapper          string         `json:"wrapper"`
	Upstream         string         `json:"upstream"`
	Original         map[string]any `json:"original"`
	OriginalPlatform map[string]any `json:"originalPlatform,omitempty"`
	OriginalPresent  bool           `json:"originalPresent"`
}

type RouteState struct {
	Version        int            `json:"version"`
	DefaultHandler string         `json:"defaultHandler"`
	Routes         []HandlerRoute `json:"routes"`
	OriginalProxy  map[string]any `json:"originalProxy,omitempty"`
}

func RuntimeTables(m map[string]any) (map[string]any, map[string]any, error) {
	plugin, err := Plugin(m)
	if err != nil {
		return nil, nil, err
	}
	containerd := table(table(table(m, "plugins"), plugin), "containerd")
	return containerd, table(containerd, "runtimes"), nil
}

func routeWrapper(base, name, upstream string) string {
	sum := sha256.Sum256([]byte(name + "\x00" + upstream))
	return base + "-" + hex.EncodeToString(sum[:6])
}

func cloneTable(source map[string]any) (map[string]any, error) {
	source = normalizeJSONNumbers(source).(map[string]any)
	data, err := toml.Marshal(source)
	if err != nil {
		return nil, err
	}
	var result map[string]any
	if err := toml.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	return result, nil
}

func restoreManagedFields(current, original map[string]any) (map[string]any, error) {
	restored, err := cloneTable(current)
	if err != nil {
		return nil, err
	}
	options := table(restored, "options")
	priorOptions, _ := original["options"].(map[string]any)
	if binary, ok := priorOptions["BinaryName"]; ok {
		options["BinaryName"] = binary
	} else {
		delete(options, "BinaryName")
	}
	for _, field := range []string{"snapshotter", "pod_annotations", "container_annotations"} {
		if value, ok := original[field]; ok {
			restored[field] = value
		} else {
			delete(restored, field)
		}
	}
	return restored, nil
}

func normalizeJSONNumbers(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		result := make(map[string]any, len(typed))
		for key, item := range typed {
			result[key] = normalizeJSONNumbers(item)
		}
		return result
	case []any:
		result := make([]any, len(typed))
		for i, item := range typed {
			result[i] = normalizeJSONNumbers(item)
		}
		return result
	case float64:
		if math.Trunc(typed) == typed {
			return int64(typed)
		}
	}
	return value
}

// PlanRoutes chooses every runc-v2 handler, retaining its complete original table.
// Existing routes are used as the source on upgrades, so the adapter cannot delegate to itself.
func PlanRoutes(m map[string]any, previous RouteState, wrapper, override, runtimePATH string) (RouteState, error) {
	containerd, runtimes, err := RuntimeTables(m)
	if err != nil {
		return RouteState{}, err
	}
	defaultHandler, _ := containerd["default_runtime_name"].(string)
	if defaultHandler == "" {
		defaultHandler = "runc"
	}
	present := map[string]bool{}
	for name := range runtimes {
		present[name] = true
	}
	if _, ok := runtimes[defaultHandler]; !ok && defaultHandler == "runc" {
		runtimes["runc"] = map[string]any{"runtime_type": "io.containerd.runc.v2"}
	}
	prior := map[string]HandlerRoute{}
	for _, route := range previous.Routes {
		prior[route.Handler] = route
	}
	names := make([]string, 0, len(runtimes))
	for name := range runtimes {
		if name != "sysrunc" {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	state := RouteState{Version: 2, DefaultHandler: defaultHandler}
	if len(previous.Routes) > 0 {
		state.OriginalProxy = previous.OriginalProxy
	} else if proxy, ok := table(m, "proxy_plugins")["sysrunc"].(map[string]any); ok {
		state.OriginalProxy, err = cloneTable(proxy)
		if err != nil {
			return RouteState{}, err
		}
	}
	platforms := map[string]any{}
	if plugin, _ := Plugin(m); plugin == V3 {
		images := table(table(m, "plugins"), "io.containerd.cri.v1.images")
		platforms, _ = images["runtime_platforms"].(map[string]any)
	}
	for _, name := range names {
		current, ok := runtimes[name].(map[string]any)
		if !ok || current["runtime_type"] != "io.containerd.runc.v2" {
			continue
		}
		if p, _ := current["runtime_path"].(string); p != "" {
			continue
		}
		original := current
		if old, exists := prior[name]; exists && old.Wrapper != "" {
			binary, _ := table(current, "options")["BinaryName"].(string)
			originalBinary, _ := table(old.Original, "options")["BinaryName"].(string)
			if binary != old.Wrapper && binary != originalBinary {
				return RouteState{}, fmt.Errorf("handler %q changed while managed; restore or reconcile it first", name)
			}
			if binary == old.Wrapper {
				original, err = restoreManagedFields(current, old.Original)
				if err != nil {
					return RouteState{}, err
				}
			}
		}
		copy, err := cloneTable(original)
		if err != nil {
			return RouteState{}, err
		}
		selected := ""
		if name == defaultHandler {
			selected = override
		}
		resolveSource := copy
		binary, _ := table(copy, "options")["BinaryName"].(string)
		if name != defaultHandler && strings.Contains(filepath.Base(binary), "sysrunc-oci-runtime") {
			delegate, readErr := os.ReadFile(binary + ".runtime")
			if readErr != nil {
				return RouteState{}, fmt.Errorf("handler %q: read existing adapter delegate: %w", name, readErr)
			}
			resolveSource, err = cloneTable(copy)
			if err != nil {
				return RouteState{}, err
			}
			table(resolveSource, "options")["BinaryName"] = strings.TrimSpace(string(delegate))
		}
		upstream, _, err := Resolve(resolveSource, selected, runtimePATH)
		if err != nil && name == defaultHandler {
			return RouteState{}, fmt.Errorf("handler %q: %w", name, err)
		}
		route := HandlerRoute{Handler: name, Upstream: upstream, Original: copy, OriginalPresent: present[name]}
		if name == defaultHandler {
			route.Wrapper = routeWrapper(wrapper+"-dispatch", name, upstream)
		}
		if old, exists := prior[name]; exists && old.Wrapper != "" {
			route.OriginalPresent = old.OriginalPresent
			if currentPlatform, ok := platforms[name].(map[string]any); ok {
				route.OriginalPlatform, err = cloneTable(currentPlatform)
				if err != nil {
					return RouteState{}, err
				}
				if old.OriginalPlatform != nil {
					if snapshotter, present := old.OriginalPlatform["snapshotter"]; present {
						route.OriginalPlatform["snapshotter"] = snapshotter
					} else {
						delete(route.OriginalPlatform, "snapshotter")
					}
				} else {
					delete(route.OriginalPlatform, "snapshotter")
				}
				if len(route.OriginalPlatform) == 0 && old.OriginalPlatform == nil {
					route.OriginalPlatform = nil
				}
			} else {
				route.OriginalPlatform = old.OriginalPlatform
			}
		} else if platform, ok := platforms[name].(map[string]any); ok {
			route.OriginalPlatform, err = cloneTable(platform)
			if err != nil {
				return RouteState{}, err
			}
		}
		state.Routes = append(state.Routes, route)
	}
	for name := range prior {
		found := false
		for _, route := range state.Routes {
			found = found || route.Handler == name
		}
		if !found && prior[name].Wrapper != "" {
			return RouteState{}, fmt.Errorf("managed handler %q was removed or became incompatible; restore it before changing Sysrunc routes", name)
		}
	}
	if len(state.Routes) == 0 {
		return RouteState{}, fmt.Errorf("no compatible OCI handlers found")
	}
	defaultReady := false
	for _, route := range state.Routes {
		defaultReady = defaultReady || route.Handler == defaultHandler
	}
	if !defaultReady {
		return RouteState{}, fmt.Errorf("default handler %q is not a supported runc-v2 handler", defaultHandler)
	}

	var base HandlerRoute
	for _, route := range state.Routes {
		if route.Handler == defaultHandler {
			base = route
		}
	}
	for i := range state.Routes {
		state.Routes[i].Eligible = compatibleDelegate(base, state.Routes[i])
	}
	return state, nil
}

// 共享默认 shim 参数；不把第三方的特殊选项或快照语义静默丢弃。
func compatibleDelegate(base, route HandlerRoute) bool {
	if route.Upstream == "" {
		return false
	}
	if route.Handler == base.Handler {
		return true
	}
	a, _ := cloneTable(base.Original)
	b, _ := cloneTable(route.Original)
	for _, t := range []map[string]any{a, b} {
		delete(table(t, "options"), "BinaryName")
		if len(table(t, "options")) == 0 {
			delete(t, "options")
		}
		for _, key := range []string{"pod_annotations", "container_annotations", "snapshotter"} {
			delete(t, key)
		}
	}
	for _, t := range []map[string]any{route.Original, route.OriginalPlatform} {
		value, _ := t["snapshotter"].(string)
		if value != "" && value != "overlayfs" && value != "native" {
			return false
		}
	}
	// containerd dump 对内置 runc 输出零值，而第三方 options 常省略这些字段。
	for _, t := range []map[string]any{a, b} {
		if t["sandboxer"] == "podsandbox" {
			delete(t, "sandboxer")
		}
		stripZeroOptions(t)
	}
	return reflect.DeepEqual(a, b)
}

func stripZeroOptions(t map[string]any) {
	for key, value := range t {
		switch typed := value.(type) {
		case map[string]any:
			stripZeroOptions(typed)
			if len(typed) == 0 {
				delete(t, key)
			}
		case string:
			if typed == "" {
				delete(t, key)
			}
		case bool:
			if !typed {
				delete(t, key)
			}
		case int64:
			if typed == 0 {
				delete(t, key)
			}
		case float64:
			if typed == 0 {
				delete(t, key)
			}
		}
	}
}

func ForwardedHandler(original map[string]any, wrapper string) (map[string]any, error) {
	handler, err := cloneTable(original)
	if err != nil {
		return nil, err
	}
	table(handler, "options")["BinaryName"] = wrapper
	for _, field := range []string{"pod_annotations", "container_annotations"} {
		existing, _ := handler[field].([]any)
		values := make([]any, 0, len(existing)+1)
		for _, value := range existing {
			key, _ := value.(string)
			if !strings.HasPrefix(key, "sysrunc.io/") {
				values = append(values, value)
			}
		}
		handler[field] = append(values, "sysrunc.io/*")
	}

	return handler, nil
}

func routeSnapshotter(route HandlerRoute) string {
	snapshotter, _ := route.OriginalPlatform["snapshotter"].(string)
	if snapshotter == "" {
		snapshotter, _ = route.Original["snapshotter"].(string)
	}
	// 启用 Sysrunc snapshotter 时接管普通本地存储，使 rootfs PVC 生效；
	// 保留 Sysbox 等专用 snapshotter，避免破坏其已有存储语义。
	switch snapshotter {
	case "", "overlayfs", "native":
		return "sysrunc"
	default:
		return snapshotter
	}
}

func applyRoutePlatforms(m map[string]any, state RouteState, useSnapshotter bool) {
	plugin, _ := Plugin(m)
	if plugin != V3 {
		return
	}
	platforms := table(table(table(m, "plugins"), "io.containerd.cri.v1.images"), "runtime_platforms")
	for _, route := range state.Routes {
		if route.OriginalPlatform != nil {
			platforms[route.Handler] = normalizeJSONNumbers(route.OriginalPlatform)
		} else {
			delete(platforms, route.Handler)
		}
		if useSnapshotter && route.Wrapper != "" {
			table(platforms, route.Handler)["snapshotter"] = routeSnapshotter(route)
		}
	}
}

func ApplyRoutes(m map[string]any, state RouteState, snapshotterSocket string) ([]byte, error) {
	_, runtimes, err := RuntimeTables(m)
	if err != nil {
		return nil, err
	}
	for _, route := range state.Routes {
		if route.Wrapper == "" {
			runtimes[route.Handler], err = cloneTable(route.Original)
			if err != nil {
				return nil, err
			}
			continue
		}
		runtimes[route.Handler], err = ForwardedHandler(route.Original, route.Wrapper)
		if err != nil {
			return nil, err
		}
		if snapshotterSocket != "" {
			runtimes[route.Handler].(map[string]any)["snapshotter"] = routeSnapshotter(route)
		}
	}
	if snapshotterSocket != "" {
		table(m, "proxy_plugins")["sysrunc"] = map[string]any{"type": "snapshot", "address": snapshotterSocket, "capabilities": []string{"remap-ids"}}
	} else if state.OriginalProxy != nil {
		table(m, "proxy_plugins")["sysrunc"] = normalizeJSONNumbers(state.OriginalProxy)
	} else {
		delete(table(m, "proxy_plugins"), "sysrunc")
	}
	applyRoutePlatforms(m, state, snapshotterSocket != "")
	return toml.Marshal(m)
}

// RestoreRoutes only reverts fields still pointing at the adapter. Drift fails closed.
func RestoreRoutes(m map[string]any, state RouteState) ([]byte, error) {
	_, runtimes, err := RuntimeTables(m)
	if err != nil {
		return nil, err
	}
	for _, route := range state.Routes {
		if route.Wrapper == "" {
			continue
		}
		current, ok := runtimes[route.Handler].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("managed handler %q disappeared", route.Handler)
		}
		options := table(current, "options")
		if options["BinaryName"] != route.Wrapper {
			return nil, fmt.Errorf("managed handler %q changed", route.Handler)
		}
		originalOptions, _ := route.Original["options"].(map[string]any)
		if binary, ok := originalOptions["BinaryName"]; ok {
			options["BinaryName"] = binary
		} else {
			delete(options, "BinaryName")
		}
		for _, field := range []string{"snapshotter", "pod_annotations", "container_annotations"} {
			if value, ok := route.Original[field]; ok {
				current[field] = value
			} else {
				delete(current, field)
			}
		}
		if !route.OriginalPresent {
			delete(runtimes, route.Handler)
		}
	}
	plugin, _ := Plugin(m)
	if plugin == V3 {
		platforms := table(table(table(m, "plugins"), "io.containerd.cri.v1.images"), "runtime_platforms")
		for _, route := range state.Routes {
			if route.Wrapper == "" {
				continue
			}
			if route.OriginalPlatform != nil {
				platforms[route.Handler] = normalizeJSONNumbers(route.OriginalPlatform)
			} else {
				delete(platforms, route.Handler)
			}
		}
	}
	if state.OriginalProxy != nil {
		table(m, "proxy_plugins")["sysrunc"] = normalizeJSONNumbers(state.OriginalProxy)
	} else {
		delete(table(m, "proxy_plugins"), "sysrunc")
	}
	return toml.Marshal(m)
}

func RemoveRouteTemplate(original string) (string, error) {
	start, end := strings.Index(original, templateBegin), strings.Index(original, templateEnd)
	if start < 0 || end < start {
		return "", fmt.Errorf("Sysrunc managed K3s template block not found")
	}
	restored := original[:start] + original[end+len(templateEnd):]
	lines := strings.Split(restored, "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, savedTemplateLine) {
			lines[i] = strings.TrimPrefix(line, savedTemplateLine)
		}
	}
	return strings.TrimRight(strings.Join(lines, "\n"), "\n") + "\n", nil
}

func RouteFragment(m map[string]any, state RouteState, snapshotterSocket string) ([]byte, error) {
	_, err := Plugin(m)
	if err != nil {
		return nil, err
	}
	fragment := map[string]any{"version": m["version"]}
	_, runtimes, _ := RuntimeTables(fragment)
	for _, route := range state.Routes {
		if route.Wrapper == "" {
			continue
		}
		runtimes[route.Handler], err = ForwardedHandler(route.Original, route.Wrapper)
		if err != nil {
			return nil, err
		}
		if snapshotterSocket != "" {
			runtimes[route.Handler].(map[string]any)["snapshotter"] = routeSnapshotter(route)
		}
	}
	if snapshotterSocket != "" {
		table(fragment, "proxy_plugins")["sysrunc"] = map[string]any{"type": "snapshot", "address": snapshotterSocket, "capabilities": []string{"remap-ids"}}
	} else if state.OriginalProxy != nil {
		table(fragment, "proxy_plugins")["sysrunc"] = normalizeJSONNumbers(state.OriginalProxy)
	}
	managed := state
	managed.Routes = nil
	for _, route := range state.Routes {
		if route.Wrapper != "" {
			managed.Routes = append(managed.Routes, route)
		}
	}
	applyRoutePlatforms(fragment, managed, snapshotterSocket != "")
	data, err := toml.Marshal(fragment)
	if err != nil {
		return nil, err
	}
	lines := make([]string, 0)
	keep := false
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") {
			keep = managedTemplateHeader(trimmed, state) || ownedHeader(trimmed)
		}
		if keep {
			lines = append(lines, line)
		}
	}
	return []byte(strings.TrimSpace(strings.Join(lines, "\n")) + "\n"), nil
}

const templateBegin = "# BEGIN SYSRUNC MANAGED RUNTIME HANDLERS"
const templateEnd = "# END SYSRUNC MANAGED RUNTIME HANDLERS"
const savedTemplateLine = "# SYSRUNC SAVED "

func managedTemplateHeader(header string, state RouteState) bool {
	normalized := strings.NewReplacer("\"", "", "'", "", " ", "").Replace(header)
	for _, route := range state.Routes {
		if route.Wrapper == "" {
			continue
		}
		for _, part := range []string{".containerd.runtimes.", ".runtime_platforms."} {
			prefix := part + route.Handler
			if strings.Contains(normalized, prefix+"]") || strings.Contains(normalized, prefix+".") {
				return true
			}
		}
	}
	return false
}

// TemplateRoutes preserves the K3s base template and replaces only the prior managed block.
func TemplateRoutes(original string, fragment []byte, state RouteState) (string, error) {
	if original == "" {
		original = "{{ template \"base\" . }}\n"
	}
	start, end := strings.Index(original, templateBegin), strings.Index(original, templateEnd)
	if (start >= 0) != (end >= 0) || (start >= 0 && end < start) {
		return "", fmt.Errorf("incomplete Sysrunc managed K3s template block")
	}
	if start >= 0 {
		original = original[:start] + original[end+len(templateEnd):]
		original = strings.TrimRight(strings.ReplaceAll(original, savedTemplateLine, ""), "\n") + "\n"
	}
	lines := strings.Split(original, "\n")
	kept := make([]string, 0, len(lines))
	save, skip := false, false
	for _, line := range lines {
		// Saved source sections are already disabled. Keep them exactly once
		// across upgrades so restore can recover the original template.
		if strings.HasPrefix(line, savedTemplateLine) {
			kept = append(kept, line)
			continue
		}
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") {
			normalized := strings.NewReplacer("\"", "", "'", "", " ", "").Replace(trimmed)
			proxySection := strings.HasPrefix(normalized, "[proxy_plugins.sysrunc]") || strings.HasPrefix(normalized, "[proxy_plugins.sysrunc.")
			skip = ownedHeader(trimmed) && !proxySection
			save = !skip && (proxySection || managedTemplateHeader(trimmed, state))
		}
		if skip {
			continue
		}
		if save {
			kept = append(kept, savedTemplateLine+line)
		} else {
			kept = append(kept, line)
		}
	}
	original = strings.Join(kept, "\n")
	return strings.TrimRight(original, "\n") + "\n\n" + templateBegin + "\n" + string(fragment) + templateEnd + "\n", nil
}
