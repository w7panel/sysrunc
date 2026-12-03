package main

import (
	"path/filepath"
	"testing"
)

func TestBundleForRuntimeCreate(t *testing.T) {
	for _, tc := range []struct {
		args    []string
		want    string
		prepare bool
	}{
		{[]string{"--root", "/tmp/state", "create", "-b", "/tmp/bundle", "id"}, "/tmp/bundle", true},
		{[]string{"run", "id", "--bundle=/tmp/other"}, "/tmp/other", true},
		{[]string{"exec", "id", "/bin/sh"}, "", false},
		{[]string{"exec", "id", "run"}, "", false},
	} {
		bundle, prepare, err := bundleFor(tc.args)
		if err != nil || bundle != tc.want || prepare != tc.prepare {
			t.Fatalf("bundleFor(%v) = (%q, %t, %v), want (%q, %t)", tc.args, bundle, prepare, err, tc.want, tc.prepare)
		}
	}
	cwd, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	bundle, prepare, err := bundleFor([]string{"run", "id"})
	if err != nil || !prepare || bundle != cwd {
		t.Fatalf("default bundle = (%q, %t, %v)", bundle, prepare, err)
	}
}
