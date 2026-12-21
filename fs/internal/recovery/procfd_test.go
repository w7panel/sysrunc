package recovery

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestPinnedHostProcFDWithChildPIDNamespace(t *testing.T) {
	const modeKey = "SYSRUNC_RECOVERY_PIDNS_MODE"
	switch os.Getenv(modeKey) {
	case "target":
		if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
			t.Fatal(err)
		}
		if err := unix.Mount("proc", "/proc", "proc", 0, ""); err != nil {
			t.Fatal(err)
		}
		dir := os.Getenv("SYSRUNC_RECOVERY_PIDNS_DIR")
		if err := unix.Mount(filepath.Join(dir, "source"), filepath.Join(dir, "target"), "", unix.MS_BIND, ""); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "ready"), nil, 0600); err != nil {
			t.Fatal(err)
		}
		time.Sleep(15 * time.Second)
		return
	case "helper":
		pid, err := strconv.Atoi(os.Getenv("SYSRUNC_RECOVERY_PIDNS_PID"))
		if err != nil {
			t.Fatal(err)
		}
		targetPath := filepath.Join(os.Getenv("SYSRUNC_RECOVERY_PIDNS_DIR"), "target")
		hostFDDir, err := unix.Open("/proc/self/fd", unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer unix.Close(hostFDDir)
		nsfd, err := unix.Open(fmt.Sprintf("/proc/%d/ns/mnt", pid), unix.O_RDONLY|unix.O_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer unix.Close(nsfd)
		targetFD, err := unix.Open(fmt.Sprintf("/proc/%d/root%s", pid, targetPath), unix.O_PATH|unix.O_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer unix.Close(targetFD)
		runtime.LockOSThread()
		if err := unix.Unshare(unix.CLONE_FS); err != nil {
			t.Fatal(err)
		}
		if err := unix.Setns(nsfd, unix.CLONE_NEWNS); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(fmt.Sprintf("/proc/self/fd/%d", targetFD)); !os.IsNotExist(err) {
			t.Fatalf("container procfs unexpectedly resolved host PID: %v", err)
		}
		if err := detachPinnedMount(hostFDDir, targetFD); err != nil {
			t.Fatal(err)
		}
		return
	}
	if os.Getenv("SYSBOX_RECOVERY_PRIVILEGED") != "1" {
		t.Skip("set SYSBOX_RECOVERY_PRIVILEGED=1 for isolated PID namespace mount test")
	}
	dir := t.TempDir()
	for path, data := range map[string]string{"source": "old", "target": "base"} {
		if err := os.WriteFile(filepath.Join(dir, path), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	child := exec.Command(os.Args[0], "-test.run=^TestPinnedHostProcFDWithChildPIDNamespace$", "-test.timeout=20s")
	child.Env = append(os.Environ(), modeKey+"=target", "SYSRUNC_RECOVERY_PIDNS_DIR="+dir)
	child.SysProcAttr = &syscall.SysProcAttr{Cloneflags: unix.CLONE_NEWNS | unix.CLONE_NEWPID}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = child.Process.Kill(); _ = child.Wait() })
	ready := filepath.Join(dir, "ready")
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("target namespace was not ready")
		}
		time.Sleep(10 * time.Millisecond)
	}
	helper := exec.Command(os.Args[0], "-test.run=^TestPinnedHostProcFDWithChildPIDNamespace$", "-test.timeout=10s")
	helper.Env = append(os.Environ(), modeKey+"=helper", "SYSRUNC_RECOVERY_PIDNS_DIR="+dir, "SYSRUNC_RECOVERY_PIDNS_PID="+strconv.Itoa(child.Process.Pid))
	if output, err := helper.CombinedOutput(); err != nil {
		t.Fatalf("foreign PID namespace helper: %v: %s", err, output)
	}
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/root%s", child.Process.Pid, filepath.Join(dir, "target")))
	if err != nil || string(data) != "base" {
		t.Fatalf("target mount remained: %q %v", data, err)
	}
}
