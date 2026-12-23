package runtimeconfig

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

func binary(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}
	return path
}
func TestResolveUsesTargetPATH(t *testing.T) {
	dir := t.TempDir()
	first := binary(t, filepath.Join(dir, "local/bin/runc"))
	second := binary(t, filepath.Join(dir, "bin/runc"))
	for _, test := range []struct{ path, want string }{{filepath.Dir(first) + ":" + filepath.Dir(second), first}, {filepath.Dir(second) + ":" + filepath.Dir(first), second}} {
		got, origin, err := Resolve(map[string]any{}, "", test.path)
		if err != nil || got != test.want || origin != "containerd PATH" {
			t.Fatalf("%q %q %v", got, origin, err)
		}
	}
	if _, _, err := Resolve(map[string]any{}, "", ""); err == nil {
		t.Fatal("installer PATH must not be used")
	}
}
func TestExplicitPathAndSymlinks(t *testing.T) {
	dir := t.TempDir()
	original := binary(t, filepath.Join(dir, "original"))
	override := binary(t, filepath.Join(dir, "override"))
	link := filepath.Join(dir, "runc")
	if err := os.Symlink(original, link); err != nil {
		t.Fatal(err)
	}
	source := map[string]any{"options": map[string]any{"BinaryName": link}}
	got, _, err := Resolve(source, "", "")
	if err != nil || got != original {
		t.Fatalf("%s %v", got, err)
	}
	got, _, err = Resolve(source, override, "")
	if err != nil || got != override {
		t.Fatalf("%s %v", got, err)
	}
	for _, bad := range []string{"relative", dir, filepath.Join(dir, "absent")} {
		if _, _, err := Resolve(source, bad, ""); err == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
	adapter := binary(t, filepath.Join(dir, "sysrunc-oci-runtime"))
	source["options"] = map[string]any{"BinaryName": adapter}
	if _, _, err := Resolve(source, override, ""); err == nil {
		t.Fatal("old default takeover must be restored, even with override")
	}
}
func TestEffectiveConfigAndPreserveSource(t *testing.T) {
	for _, version := range []string{"2", "3", "4"} {
		t.Run(version, func(t *testing.T) {
			plugin := V2
			if version != "2" {
				plugin = V3
			}
			// config dump 已完成导入；输出仍可带 imports，必须移除以防重复应用。
			m, err := ParseEffective([]byte("version = " + version + "\nimports = [\"extra.toml\"]\n[plugins.'" + plugin + "'.containerd]\ndefault_runtime_name='vendor'\n[plugins.'" + plugin + "'.containerd.runtimes.runc]\nruntime_type='io.containerd.runc.v2'\n[plugins.'" + plugin + "'.containerd.runtimes.runc.options]\nSystemdCgroup=false\nBinaryName='/custom/runc'\nRoot='/custom/state'\n"))
			if err != nil {
				t.Fatal(err)
			}
			if _, exists := m["imports"]; exists {
				t.Fatal("effective output must not import twice")
			}
			src, err := Source(m)
			if err != nil {
				t.Fatal(err)
			}
			before, _ := toml.Marshal(src)
			data, err := Generate(m, "/custom/adapter", "/run/snapshotter.sock", false)
			if err != nil {
				t.Fatal(err)
			}
			var output map[string]any
			if err = toml.Unmarshal(data, &output); err != nil {
				t.Fatal(err)
			}
			source, _ := Source(output)
			after, _ := toml.Marshal(source)
			if string(before) != string(after) {
				t.Fatalf("source changed: %s", after)
			}
			c := table(table(table(output, "plugins"), plugin), "containerd")
			if c["default_runtime_name"] != "vendor" {
				t.Fatal("default changed")
			}
			opts := table(table(table(c, "runtimes"), "sysrunc"), "options")
			if !reflect.DeepEqual(opts, map[string]any{"BinaryName": "/custom/adapter", "Root": "/custom/state", "SystemdCgroup": false}) {
				t.Fatal(opts)
			}
		})
	}
}
func TestTemplateIdempotent(t *testing.T) {
	original := "{{ template \"base\" . }}\n[plugins.'io.containerd.cri.v1.runtime'.containerd.runtimes.custom]\nruntime_type='custom'\n"
	m := map[string]any{"version": int64(3)}
	fragment, err := Generate(m, "/adapter", "/snap", true)
	if err != nil {
		t.Fatal(err)
	}
	one := Template(original, fragment)
	two := Template(one, fragment)
	if one != two || !strings.Contains(one, "runtime_type='custom'") {
		t.Fatalf("template not preserved/idempotent:\n%s\n%s", one, two)
	}
}
func TestInvalidConfigFails(t *testing.T) {
	if _, err := ParseEffective([]byte("invalid = [")); err == nil {
		t.Fatal("invalid TOML accepted")
	}
	if _, err := Source(map[string]any{"version": int64(5)}); err == nil {
		t.Fatal("future version accepted")
	}
}
