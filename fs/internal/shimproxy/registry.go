package shimproxy

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// IdentityDir is host-only and is never mounted into a container. OCI hooks
// publish identities here so authorization survives either daemon restarting.
const IdentityDir = "/run/sysrunc/shim-identities"

type identity struct {
	PID       int
	StartTime uint64
	BootID    string
}

func processStart(pid int) (uint64, error) {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0, err
	}
	end := strings.LastIndexByte(string(b), ')')
	if end < 0 {
		return 0, fmt.Errorf("invalid process stat")
	}
	fields := strings.Fields(string(b[end+1:]))
	if len(fields) < 20 {
		return 0, fmt.Errorf("short process stat")
	}
	return strconv.ParseUint(fields[19], 10, 64)
}

func trusted(path string, directory bool) error {
	var s unix.Stat_t
	if err := unix.Lstat(path, &s); err != nil {
		return err
	}
	kind := uint32(unix.S_IFREG)
	if directory {
		kind = unix.S_IFDIR
	}
	if s.Uid != 0 || s.Mode&unix.S_IFMT != kind || s.Mode&0022 != 0 {
		return fmt.Errorf("untrusted proxy identity path: %s", path)
	}
	return nil
}

func RegisterOuter(pid int) error { return registerOuter(IdentityDir, pid) }

func registerOuter(dir string, pid int) error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("proxy registration requires host root")
	}
	start, err := processStart(pid)
	if err != nil {
		return err
	}
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return err
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if err = trusted(dir, true); err != nil {
		return err
	}
	data, err := json.Marshal(identity{pid, start, strings.TrimSpace(string(boot))})
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".identity-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, fmt.Sprintf("%d-%d.json", pid, start)))
}

func AllowedPeer(pid int) bool { return allowedPeer(IdentityDir, pid) }

func allowedPeer(dir string, pid int) bool {
	if trusted(dir, true) != nil {
		return false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		path := filepath.Join(dir, e.Name())
		if trusted(path, false) != nil {
			continue
		}
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var i identity
		if json.Unmarshal(b, &i) != nil {
			continue
		}
		start, err := processStart(i.PID)
		if err != nil || start != i.StartTime || i.BootID != strings.TrimSpace(string(boot)) {
			_ = os.Remove(path)
			continue
		}
		if PeerMatchesOuter(pid, i.PID) {
			return true
		}
	}
	return false
}

// ImportLegacy only bridges existing live containers during upgrades. Normal
// operation uses hook-written identities and does not consult FS state.
func ImportLegacy(path string) error {
	return importLegacy(path, IdentityDir, SocketDir)
}

func importLegacy(path, identities, socketDir string) error {
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return nil
	}
	if err := trusted(filepath.Dir(path), true); err != nil {
		return err
	}
	if err := trusted(path, false); err != nil {
		return err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var saved struct {
		BootID     string
		ViewOnly   bool
		Containers []identity
	}
	if err = json.Unmarshal(b, &saved); err != nil {
		return err
	}
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return err
	}
	if saved.ViewOnly || saved.BootID != strings.TrimSpace(string(boot)) {
		return nil
	}
	for _, i := range saved.Containers {
		start, err := processStart(i.PID)
		if err != nil || start != i.StartTime {
			continue
		}
		// Only migrate containers already carrying the host proxy directory.
		host, err := os.Stat(socketDir)
		if err != nil {
			continue
		}
		mounted, err := os.Stat(fmt.Sprintf("/proc/%d/root%s", i.PID, socketDir))
		if err != nil || !os.SameFile(host, mounted) {
			continue
		}
		if err := registerOuter(identities, i.PID); err != nil {
			return err
		}
	}
	return nil
}
