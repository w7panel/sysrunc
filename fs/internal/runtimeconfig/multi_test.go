package runtimeconfig

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMultiHandlerRoutesAndRestore(t *testing.T) {
	dir := t.TempDir()
	runc := binary(t, filepath.Join(dir, "runc"))
	crun := binary(t, filepath.Join(dir, "crun"))
	config := "version=3\n[plugins.'" + V3 + "'.containerd]\ndefault_runtime_name='runc'\n" +
		"[plugins.'" + V3 + "'.containerd.runtimes.runc]\nruntime_type='io.containerd.runc.v2'\n" +
		"[plugins.'" + V3 + "'.containerd.runtimes.runc.options]\nBinaryName='" + runc + "'\nRoot='/state'\n" +
		"[plugins.'" + V3 + "'.containerd.runtimes.vendor]\nruntime_type='io.containerd.runc.v2'\n" +
		"[plugins.'" + V3 + "'.containerd.runtimes.vendor.options]\nBinaryName='" + crun + "'\nIoUid=7\n" +
		"[plugins.'" + V3 + "'.containerd.runtimes.kata]\nruntime_type='io.containerd.kata.v2'\n" +
		"[proxy_plugins.sysrunc]\ntype='snapshot'\naddress='/run/original.sock'\n"
	m, err := ParseEffective([]byte(config))
	if err != nil {
		t.Fatal(err)
	}
	state, err := PlanRoutes(m, RouteState{}, "/usr/bin/sysrunc-oci-runtime", "", "")
	if err != nil || len(state.Routes) != 2 {
		t.Fatalf("routes=%+v error=%v", state, err)
	}
	if state.Routes[0].Wrapper == state.Routes[1].Wrapper || state.Routes[1].Upstream != crun {
		t.Fatalf("incorrect per-handler delegates: %+v", state.Routes)
	}
	data, err := ApplyRoutes(m, state, "/run/snapshotter.sock")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "kata") || strings.Contains(string(data), "runtimes.sysrunc") {
		t.Fatal("unrelated handler lost or unexpected sysrunc alias added")
	}
	if strings.Count(string(data), "containerd.runtimes.runc]") != 1 || strings.Count(string(data), "containerd.runtimes.vendor]") != 1 {
		t.Fatalf("effective K3s template contains duplicate handler tables: %s", data)
	}
	installed, err := ParseEffective(data)
	if err != nil {
		t.Fatal(err)
	}
	serialized, _ := json.Marshal(state)
	var prior RouteState
	if err := json.Unmarshal(serialized, &prior); err != nil {
		t.Fatal(err)
	}
	_, installedRuntimes, _ := RuntimeTables(installed)
	table(installedRuntimes["runc"].(map[string]any), "options")["Root"] = "/updated-state"
	again, err := PlanRoutes(installed, prior, "/usr/bin/sysrunc-oci-runtime", "", "")
	if err != nil || len(again.Routes) != 2 {
		t.Fatalf("repeat route plan failed: %+v %v", again, err)
	}
	if table(again.Routes[0].Original, "options")["Root"] != "/updated-state" {
		t.Fatal("unmanaged handler option was lost during upgrade")
	}
	restored, err := RestoreRoutes(installed, prior)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(restored), "sysrunc-oci-runtime-") || !strings.Contains(string(restored), "IoUid = 7") || !strings.Contains(string(restored), "/run/original.sock") {
		t.Fatalf("restore lost original values: %s", restored)
	}
	if _, err := os.Stat(crun); err != nil {
		t.Fatal(err)
	}
}

func TestMultiHandlerKeepsExistingSnapshotter(t *testing.T) {
	dir := t.TempDir()
	runc := binary(t, filepath.Join(dir, "runc"))
	sysbox := binary(t, filepath.Join(dir, "sysbox-runc"))
	config := "version=3\n[plugins.'" + V3 + "'.containerd]\ndefault_runtime_name='runc'\n" +
		"[plugins.'" + V3 + "'.containerd.runtimes.runc]\nruntime_type='io.containerd.runc.v2'\n" +
		"[plugins.'" + V3 + "'.containerd.runtimes.runc.options]\nBinaryName='" + runc + "'\n" +
		"[plugins.'" + V3 + "'.containerd.runtimes.crun]\nruntime_type='io.containerd.runc.v2'\nsnapshotter='overlayfs'\n" +
		"[plugins.'" + V3 + "'.containerd.runtimes.crun.options]\nBinaryName='" + runc + "'\n" +
		"[plugins.'io.containerd.cri.v1.images'.runtime_platforms.crun]\nsnapshotter='overlayfs'\n" +
		"[plugins.'" + V3 + "'.containerd.runtimes.native]\nruntime_type='io.containerd.runc.v2'\nsnapshotter='native'\n" +
		"[plugins.'" + V3 + "'.containerd.runtimes.native.options]\nBinaryName='" + runc + "'\n" +
		"[plugins.'" + V3 + "'.containerd.runtimes.sysbox-runc]\nruntime_type='io.containerd.runc.v2'\nsnapshotter='sysbox'\n" +
		"[plugins.'" + V3 + "'.containerd.runtimes.sysbox-runc.options]\nBinaryName='" + sysbox + "'\n" +
		"[plugins.'io.containerd.cri.v1.images'.runtime_platforms.sysbox-runc]\nsnapshotter='sysbox'\n"
	m, err := ParseEffective([]byte(config))
	if err != nil {
		t.Fatal(err)
	}
	state, err := PlanRoutes(m, RouteState{}, "/usr/bin/sysrunc-oci-runtime", "", "")
	if err != nil || len(state.Routes) != 4 {
		t.Fatalf("routes=%+v error=%v", state, err)
	}
	for _, render := range []func(map[string]any, RouteState, string) ([]byte, error){ApplyRoutes} {
		data, err := render(m, state, "/run/sysrunc-snapshotter.sock")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(string(data), "version") {
			data = append([]byte("version=3\n"), data...)
		}
		got, err := ParseEffective(data)
		if err != nil {
			t.Fatal(err)
		}
		_, runtimes, err := RuntimeTables(got)
		if err != nil {
			t.Fatal(err)
		}
		if runtimes["runc"].(map[string]any)["snapshotter"] != "sysrunc" || runtimes["sysbox-runc"].(map[string]any)["snapshotter"] != "sysbox" {
			t.Fatalf("snapshotter changed: %s", data)
		}
		platforms := table(table(table(got, "plugins"), "io.containerd.cri.v1.images"), "runtime_platforms")
		if table(platforms, "sysbox-runc")["snapshotter"] != "sysbox" {
			t.Fatalf("platform snapshotter changed: %s", data)
		}
		for _, name := range []string{"crun", "native"} {
			if table(runtimes, name)["snapshotter"] != map[string]string{"crun": "overlayfs", "native": "native"}[name] {
				t.Fatalf("ordinary snapshotter bypassed persistent rootfs: %s", data)
			}
		}
	}
	data, err := ApplyRoutes(m, state, "")
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseEffective(data)
	if err != nil {
		t.Fatal(err)
	}
	_, runtimes, _ := RuntimeTables(got)
	if table(runtimes, "crun")["snapshotter"] != "overlayfs" || table(runtimes, "native")["snapshotter"] != "native" {
		t.Fatalf("disabled snapshotter changed source handler: %s", data)
	}
	platforms := table(table(table(got, "plugins"), "io.containerd.cri.v1.images"), "runtime_platforms")
	if table(platforms, "crun")["snapshotter"] != "overlayfs" || platforms["native"] != nil || table(got, "proxy_plugins")["sysrunc"] != nil {
		t.Fatalf("disabled snapshotter retained managed platform or proxy: %s", data)
	}
}

func TestRouteTemplatePreservesOtherSections(t *testing.T) {
	original := "{{ template \"base\" . }}\n[plugins.custom]\nvalue=1\n[plugins.'io.containerd.cri.v1.runtime'.containerd.runtimes.runc]\nruntime_type='io.containerd.runc.v2'\n"
	state := RouteState{Routes: []HandlerRoute{{Handler: "runc", Wrapper: "/usr/bin/wrapper"}}}
	first, err := TemplateRoutes(original, []byte("[plugins.runtimes.runc]\n"), state)
	if err != nil {
		t.Fatal(err)
	}
	second, err := TemplateRoutes(first, []byte("[plugins.runtimes.crun]\n"), state)
	if err != nil || !strings.Contains(second, "[plugins.custom]") || strings.Contains(second, "\n[plugins.runtimes.runc]") || !strings.Contains(second, savedTemplateLine) {
		t.Fatalf("template replacement: %s %v", second, err)
	}
	if strings.Count(second, savedTemplateLine) != strings.Count(first, savedTemplateLine) {
		t.Fatalf("upgrade duplicated saved source sections: %s", second)
	}
	restored, err := RemoveRouteTemplate(second)
	if err != nil || restored != original {
		t.Fatalf("template restore: %q %v", restored, err)
	}
}

func TestExistingThirdPartyAdapterDelegate(t *testing.T) {
	dir := t.TempDir()
	runc := binary(t, filepath.Join(dir, "runc"))
	crun := binary(t, filepath.Join(dir, "crun"))
	adapter := binary(t, filepath.Join(dir, "sysrunc-oci-runtime-crun"))
	if err := os.WriteFile(adapter+".runtime", []byte(crun+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	m, err := ParseEffective([]byte("version=3\n[plugins.'" + V3 + "'.containerd]\ndefault_runtime_name='runc'\n" +
		"[plugins.'" + V3 + "'.containerd.runtimes.runc]\nruntime_type='io.containerd.runc.v2'\n" +
		"[plugins.'" + V3 + "'.containerd.runtimes.runc.options]\nBinaryName='" + runc + "'\n" +
		"[plugins.'" + V3 + "'.containerd.runtimes.vendor]\nruntime_type='io.containerd.runc.v2'\n" +
		"[plugins.'" + V3 + "'.containerd.runtimes.vendor.options]\nBinaryName='" + adapter + "'\n"))
	if err != nil {
		t.Fatal(err)
	}
	state, err := PlanRoutes(m, RouteState{}, "/usr/bin/sysrunc-oci-runtime", "", "")
	if err != nil || len(state.Routes) != 2 || state.Routes[1].Upstream != crun {
		t.Fatalf("existing delegate: %+v %v", state, err)
	}
}

func TestK3sTemplateDoesNotDuplicateCustomHandler(t *testing.T) {
	dir := t.TempDir()
	runc := binary(t, filepath.Join(dir, "runc"))
	crun := binary(t, filepath.Join(dir, "crun"))
	config := "version=3\n[plugins.'" + V3 + "'.containerd]\ndefault_runtime_name='runc'\n" +
		"[plugins.'" + V3 + "'.containerd.runtimes.runc]\nruntime_type='io.containerd.runc.v2'\n" +
		"[plugins.'" + V3 + "'.containerd.runtimes.runc.options]\nBinaryName='" + runc + "'\n" +
		"[plugins.'" + V3 + "'.containerd.runtimes.vendor]\nruntime_type='io.containerd.runc.v2'\n" +
		"[plugins.'" + V3 + "'.containerd.runtimes.vendor.options]\nBinaryName='" + crun + "'\n"
	m, err := ParseEffective([]byte(config))
	if err != nil {
		t.Fatal(err)
	}
	state, err := PlanRoutes(m, RouteState{}, "/usr/bin/sysrunc-oci-runtime", "", "")
	if err != nil {
		t.Fatal(err)
	}
	fragment, err := RouteFragment(m, state, "/run/snap")
	if err != nil {
		t.Fatal(err)
	}
	result, err := TemplateRoutes(config, fragment, state)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseEffective([]byte(result)); err != nil {
		t.Fatalf("rendered template has duplicate tables: %v\n%s", err, result)
	}
	updated, err := TemplateRoutes(result, fragment, state)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseEffective([]byte(updated)); err != nil {
		t.Fatalf("updated template has duplicate tables: %v\n%s", err, updated)
	}
	result = updated
	restored, err := RemoveRouteTemplate(result)
	if err != nil || restored != config {
		t.Fatalf("custom handler was not restored: %v\n%s", err, restored)
	}
}

func TestSystemContainerOptInForwardedByEveryWrappedHandler(t *testing.T) {
	for _, binary := range []string{"/usr/bin/runc", "/usr/bin/crun"} {
		handler, err := ForwardedHandler(map[string]any{"runtime_type": "io.containerd.runc.v2", "options": map[string]any{"BinaryName": binary}, "pod_annotations": []any{"vendor.example/setting"}}, "/usr/bin/wrapper")
		if err != nil {
			t.Fatal(err)
		}
		annotations := handler["pod_annotations"].([]any)
		found := false
		for _, key := range annotations {
			found = found || key == "sysrunc.io/*"
		}
		if !found {
			t.Fatalf("%s lost explicit opt-in", binary)
		}
		if annotations[0] != "vendor.example/setting" {
			t.Fatal("existing annotations lost")
		}
	}
}

func TestDefaultDispatcherRestoresLegacyThirdParty(t *testing.T) {
	dir := t.TempDir()
	runc := binary(t, filepath.Join(dir, "runc"))
	crun := binary(t, filepath.Join(dir, "crun"))
	m, _ := ParseEffective([]byte("version=3\n[plugins.'" + V3 + "'.containerd]\ndefault_runtime_name='native'\n[plugins.'" + V3 + "'.containerd.runtimes.native]\nruntime_type='io.containerd.runc.v2'\n[plugins.'" + V3 + "'.containerd.runtimes.native.options]\nBinaryName='" + runc + "'\n[plugins.'" + V3 + "'.containerd.runtimes.vendor]\nruntime_type='io.containerd.runc.v2'\npod_annotations=['vendor/*']\ncontainer_annotations=['vendor/container']\nsnapshotter='native'\n[plugins.'" + V3 + "'.containerd.runtimes.vendor.options]\nBinaryName='" + crun + "'\n"))
	_, runtimes, _ := RuntimeTables(m)
	original, _ := cloneTable(runtimes["vendor"].(map[string]any))
	old := RouteState{DefaultHandler: "native"}
	for _, name := range []string{"native", "vendor"} {
		source, _ := cloneTable(runtimes[name].(map[string]any))
		upstream := runc
		if name == "vendor" {
			upstream = crun
		}
		wrapper := filepath.Join(dir, "legacy-"+name)
		old.Routes = append(old.Routes, HandlerRoute{Handler: name, Original: source, OriginalPresent: true, Wrapper: wrapper, Upstream: upstream})
		runtimes[name], _ = ForwardedHandler(source, wrapper)
		runtimes[name].(map[string]any)["snapshotter"] = "sysrunc"
	}
	state, err := PlanRoutes(m, old, "/usr/bin/sysrunc-oci-runtime", "", "")
	if err != nil {
		t.Fatal(err)
	}
	data, err := ApplyRoutes(m, state, "/run/snapshot.sock")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := ParseEffective(data)
	c, rt, _ := RuntimeTables(got)
	a, _ := json.Marshal(original)
	b, _ := json.Marshal(rt["vendor"])
	if string(a) != string(b) {
		t.Fatalf("third party configuration changed: %s != %s", a, b)
	}
	if c["default_runtime_name"] != "native" || table(rt, "native")["snapshotter"] != "sysrunc" {
		t.Fatal("default changed")
	}
	frag, err := RouteFragment(m, state, "/run/snapshot.sock")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(frag), "runtimes.vendor") {
		t.Fatalf("third party injected in template: %s", frag)
	}
	for _, route := range state.Routes {
		if route.Handler == "vendor" && (!route.Eligible || route.Wrapper != "") {
			t.Fatalf("invalid delegate: %+v", route)
		}
	}
	again, err := PlanRoutes(got, state, "/usr/bin/sysrunc-oci-runtime", "", "")
	if err != nil {
		t.Fatal(err)
	}
	next, _ := ApplyRoutes(got, again, "/run/snapshot.sock")
	if string(data) != string(next) {
		t.Fatal("repeat installation not idempotent")
	}
}

func TestWildcardAnnotationsPreserveVendor(t *testing.T) {
	handler, err := ForwardedHandler(map[string]any{"pod_annotations": []any{"vendor/*", "sysrunc.io/fs", "sysrunc.io/*"}, "container_annotations": []any{"vendor/container", "sysrunc.io/ticker"}}, "/wrapper")
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"pod_annotations", "container_annotations"} {
		list := handler[field].([]any)
		if len(list) != 2 || list[1] != "sysrunc.io/*" {
			t.Fatalf("bad forwarding: %v", handler)
		}
	}
}
