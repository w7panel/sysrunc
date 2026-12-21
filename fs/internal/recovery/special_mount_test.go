package recovery

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSpecialSeedPublishesOnlyCompleteCopy(t *testing.T) {
	image, root, bin := t.TempDir(), t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(image, "file"), []byte("image"), 0o644); err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(root, "special")
	realPath := os.Getenv("PATH")
	if err := os.WriteFile(filepath.Join(bin, "rsync"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(filepath.ListSeparator)+realPath)
	if err := seedSpecialDirectory(image, destination, nil, nil); err == nil {
		t.Fatal("failed copy unexpectedly published")
	}
	if _, err := os.Stat(destination); !os.IsNotExist(err) {
		t.Fatalf("partial special directory published: %v", err)
	}
	t.Setenv("PATH", realPath)
	if err := seedSpecialDirectory(image, destination, nil, nil); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(destination, "file")); err != nil || string(data) != "image" {
		t.Fatalf("special data = %q, %v", data, err)
	}
}

func TestSpecialPathRejectsSymlink(t *testing.T) {
	root := t.TempDir()
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "linked")); err != nil {
		t.Fatal(err)
	}
	if _, err := safeSpecialDir(root, "linked/data"); err == nil {
		t.Fatal("symlink was accepted")
	}
}

func TestSpecialSeedMapsHostOwnersIntoContainer(t *testing.T) {
	got, err := specialRsyncMap(map[uint32]struct{}{33357824: {}, 33357825: {}, 7: {}},
		[]specialIDMap{{Container: 0, Host: 33357824, Size: 65536}})
	if err != nil {
		t.Fatal(err)
	}
	if got != "33357824:0,33357825:1" {
		t.Fatalf("owner map = %q", got)
	}
}

func TestSpecialLayerAllowsPVCRoot(t *testing.T) {
	for _, path := range []string{"", ".", "containers/app"} {
		if !validLayerPath(path) {
			t.Fatalf("valid layer path %q rejected", path)
		}
	}
	for _, path := range []string{"/etc", "../escape", "a/../escape"} {
		if validLayerPath(path) {
			t.Fatalf("unsafe layer path %q accepted", path)
		}
	}
}
