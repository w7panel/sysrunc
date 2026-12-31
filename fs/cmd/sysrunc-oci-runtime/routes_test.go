package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	specs "github.com/opencontainers/runtime-spec/specs-go"
	"github.com/w7panel/sysrunc/fs/internal/runtimeconfig"
)

func routeFixture(t *testing.T) (string, string, runtimeconfig.RouteState) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("SYSRUNC_OCI_ROUTE_DIR", filepath.Join(dir, "state"))
	self := filepath.Join(dir, "dispatcher")
	os.WriteFile(self, []byte("wrapper"), 0700)
	runc := filepath.Join(dir, "runc")
	crun := filepath.Join(dir, "crun")
	for _, p := range []string{runc, crun} {
		if err := os.WriteFile(p, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	state := runtimeconfig.RouteState{Version: 2, DefaultHandler: "native", Routes: []runtimeconfig.HandlerRoute{{Handler: "native", Upstream: runc, Eligible: true}, {Handler: "vendor", Upstream: crun, Eligible: true}}}
	writeRouteFixture(t, self, state)
	bundle := filepath.Join(dir, "bundle")
	os.Mkdir(bundle, 0700)
	data, _ := json.Marshal(specs.Spec{Annotations: map[string]string{originalClassAnnotation: "custom-crun", upstreamHandlerAnnotation: "vendor"}})
	os.WriteFile(filepath.Join(bundle, "config.json"), data, 0600)
	return self, bundle, state
}
func writeRouteFixture(t *testing.T, self string, state runtimeconfig.RouteState) {
	t.Helper()
	data, _ := json.Marshal(state)
	if err := os.WriteFile(self+".routes", data, 0600); err != nil {
		t.Fatal(err)
	}
}
func TestPinnedRouteSurvivesConfigChange(t *testing.T) {
	self, bundle, state := routeFixture(t)
	selected, err := selectContainerRoute(self, []string{"--root", "/state/a", "create", "--bundle", bundle, "test"})
	if err != nil {
		t.Fatal(err)
	}
	if selected.runtime != state.Routes[1].Upstream {
		t.Fatal("third party route lost")
	}
	state.Routes = state.Routes[:1]
	writeRouteFixture(t, self, state)
	for _, command := range []string{"exec", "start", "state", "kill", "pause", "resume", "update", "delete"} {
		got, err := selectContainerRoute(self, []string{"--root=/state/a", command, "test"})
		if err != nil || got.runtime != selected.runtime {
			t.Fatalf("%s: %+v %v", command, got, err)
		}
	}
	removed, _ := selectContainerRoute(self, []string{"--root=/state/a", "delete", "--force", "test"})
	removed.finish(errors.New("busy"), false)
	if _, err := os.Stat(selected.record); err != nil {
		t.Fatal("failed delete discarded route")
	}
	removed.finish(nil, false)
	if _, err := os.Stat(selected.record); !os.IsNotExist(err) {
		t.Fatal("successful delete retained route")
	}
}
func TestRouteIsolationAndCreateFailure(t *testing.T) {
	self, bundle, _ := routeFixture(t)
	a, err := selectContainerRoute(self, []string{"--root=/state/a", "create", "-b", bundle, "same"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := selectContainerRoute(self, []string{"--root=/state/a", "create", "-b", bundle, "same"}); err == nil {
		t.Fatal("duplicate create accepted")
	}
	b, err := selectContainerRoute(self, []string{"--root=/state/b", "create", "-b", bundle, "same"})
	if err != nil {
		t.Fatal(err)
	}
	if a.record == b.record {
		t.Fatal("state roots collided")
	}
	a.finish(errors.New("failed"), false)
	if _, err := selectContainerRoute(self, []string{"--root=/state/a", "state", "same"}); err == nil {
		t.Fatal("missing state silently fell back")
	}
	if _, err := selectContainerRoute(self, []string{"--root=/state/b", "state", "same"}); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(b.record, []byte("broken"), 0600)
	if _, err := selectContainerRoute(self, []string{"--root=/state/b", "state", "same"}); err == nil {
		t.Fatal("corrupt state silently fell back")
	}
}
func TestRouteRejectsForgedHandler(t *testing.T) {
	for _, handler := range []string{"/bin/sh", "../runc", "missing"} {
		t.Run(handler, func(t *testing.T) {
			self, bundle, _ := routeFixture(t)
			data, _ := json.Marshal(specs.Spec{Annotations: map[string]string{originalClassAnnotation: "vendor", upstreamHandlerAnnotation: handler}})
			os.WriteFile(filepath.Join(bundle, "config.json"), data, 0600)
			if _, err := selectContainerRoute(self, []string{"create", "-b", bundle, "test"}); err == nil {
				t.Fatal("unregistered handler accepted")
			}
		})
	}
}
func TestRouteCommandOperands(t *testing.T) {
	for _, tc := range []struct {
		args []string
		id   string
	}{
		{[]string{"--log", "create", "--root=/state", "exec", "--process", "/tmp/p.json", "container", "sh"}, "container"},
		{[]string{"--root", "/state", "kill", "--all", "container", "TERM"}, "container"},
		{[]string{"create", "--bundle=/tmp/bundle", "--pid-file", "/tmp/pid", "container"}, "container"},
	} {
		_, _, id, err := routeCommand(tc.args)
		if err != nil || id != tc.id {
			t.Fatalf("%v => %q %v", tc.args, id, err)
		}
	}
}
