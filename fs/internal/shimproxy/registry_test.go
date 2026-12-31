package shimproxy

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRegistryPersistsIdentityAndRejectsStale(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires root-owned identity files")
	}
	dir := t.TempDir()
	if err := registerOuter(dir, os.Getpid()); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries %v: %v", entries, err)
	}
	path := filepath.Join(dir, entries[0].Name())
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var i identity
	if err = json.Unmarshal(data, &i); err != nil {
		t.Fatal(err)
	}
	start, err := processStart(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	if i.PID != os.Getpid() || i.StartTime != start || i.BootID == "" {
		t.Fatalf("bad identity: %+v", i)
	}
	i.StartTime++
	data, _ = json.Marshal(i)
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if allowedPeer(dir, os.Getpid()) {
		t.Fatal("accepted stale PID identity")
	}
	if _, err = os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("stale identity not collected")
	}
}

func TestRegistryRejectsWritableAndSymlinkPaths(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0777); err != nil {
		t.Fatal(err)
	}
	if trusted(dir, true) == nil {
		t.Fatal("accepted writable registry")
	}
	target := filepath.Join(t.TempDir(), "identity")
	if err := os.WriteFile(target, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if trusted(link, false) == nil {
		t.Fatal("accepted symlink identity")
	}
}

func TestImportLegacyRejectsUntrustedCheckpoint(t *testing.T) {
	path := filepath.Join(t.TempDir(), "checkpoint")
	if err := os.WriteFile(path, []byte("{}"), 0666); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0666); err != nil {
		t.Fatal(err)
	}
	if ImportLegacy(path) == nil {
		t.Fatal("accepted writable checkpoint")
	}
	if err := ImportLegacy(filepath.Join(t.TempDir(), "missing")); err != nil {
		t.Fatal(err)
	}
}

func TestLegacyMigrationSurvivesCheckpointRemoval(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires root-owned identity files")
	}
	dir := t.TempDir()
	socketDir := t.TempDir()
	identities := filepath.Join(dir, "identities")
	start, err := processStart(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		t.Fatal(err)
	}
	// The migration checks the mounted directory inode through /proc/PID/root.
	saved := struct {
		BootID     string
		Containers []identity
	}{strings.TrimSpace(string(boot)), []identity{{PID: os.Getpid(), StartTime: start}}}
	data, _ := json.Marshal(saved)
	path := filepath.Join(dir, "checkpoint")
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err = importLegacy(path, identities, socketDir); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(identities)
	if err != nil || len(entries) != 1 {
		t.Fatalf("identity not persisted: %v %v", entries, err)
	}
	if err = importLegacy(path, identities, socketDir); err != nil {
		t.Fatal(err)
	}
	saved.BootID = "previous-boot"
	data, _ = json.Marshal(saved)
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, "other")
	if err = importLegacy(path, other, socketDir); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(other); !os.IsNotExist(err) {
		t.Fatal("migrated previous boot")
	}
}
