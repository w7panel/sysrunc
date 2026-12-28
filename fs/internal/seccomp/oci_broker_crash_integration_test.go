package seccomp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	specs "github.com/opencontainers/runtime-spec/specs-go"
	"github.com/w7panel/sysrunc/fs/internal/oci"
	"golang.org/x/sys/unix"
)

// This opt-in test owns private /run/sysrunc and /dev/shm mounts. Never run it
// in the host mount namespace or against the installed FS service.
func TestOCIRealFuseBrokerCrash(t *testing.T) {
	if os.Getenv("SYSRUNC_OCI_BROKER_CRASH_INTEGRATION") != "1" {
		t.Skip("requires a private mount and PID namespace with real /dev/fuse")
	}
	runtimePath := os.Getenv("SYSRUNC_OCI_RUNTIME")
	if !filepath.IsAbs(runtimePath) {
		t.Fatal("set SYSRUNC_OCI_RUNTIME to an absolute upstream OCI runtime path")
	}
	selfNS, err := os.Readlink("/proc/self/ns/mnt")
	if err != nil {
		t.Fatal(err)
	}
	initNS, err := os.Readlink("/proc/1/ns/mnt")
	if err != nil {
		t.Fatal(err)
	}
	if selfNS == initNS && os.Getenv("SYSRUNC_OCI_PRIVATE_MOUNT_NS") != "1" {
		t.Fatal("run under unshare -m -p -f --mount-proc --propagation private")
	}
	if fd, err := os.OpenFile("/dev/fuse", os.O_RDWR, 0); err != nil {
		t.Fatalf("real /dev/fuse required: %v", err)
	} else {
		fd.Close()
	}
	for _, path := range []string{"/run/sysrunc", "/dev/shm"} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		if err := unix.Mount("tmpfs", path, "tmpfs", 0, "mode=0700"); err != nil {
			t.Fatalf("isolate %s: %v", path, err)
		}
		t.Cleanup(func() { _ = unix.Unmount(path, 0) })
	}

	binDir := os.Getenv("SYSRUNC_OCI_TEST_BIN_DIR")
	if binDir == "" {
		binDir = t.TempDir()
		for _, name := range []string{"sysrunc-fs", "sysrunc-oci-runtime", "sysrunc-oci-prep", "sysrunc-oci-hook"} {
			cmd := exec.Command("go", "build", "-o", filepath.Join(binDir, name), "../cmd/"+name)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("build %s: %v: %s", name, err, output)
			}
		}
		probe := filepath.Join(binDir, "probe")
		compile := exec.Command("cc", "-static", "-O2", "-x", "c", "-o", probe, "-")
		compile.Stdin = strings.NewReader(ociFuseProbe)
		if output, err := compile.CombinedOutput(); err != nil {
			t.Fatalf("compile probe: %v: %s", err, output)
		}
	}
	probe := filepath.Join(binDir, "probe")
	for _, name := range []string{"sysrunc-fs", "sysrunc-fd-broker", "sysrunc-oci-runtime", "sysrunc-oci-prep", "sysrunc-oci-hook", "probe"} {
		if info, err := os.Stat(filepath.Join(binDir, name)); err != nil || info.Mode()&0111 == 0 {
			t.Fatalf("test binary %s is missing or not executable: %v", name, err)
		}
	}
	fsRoot := filepath.Join(t.TempDir(), "fuse")
	if err := os.Mkdir(fsRoot, 0700); err != nil {
		t.Fatal(err)
	}
	logDir := t.TempDir()
	brokerLog, err := os.Create(filepath.Join(logDir, "broker.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer brokerLog.Close()
	fsLog, err := os.Create(filepath.Join(logDir, "fs.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer fsLog.Close()
	logs := func() string {
		data, _ := os.ReadFile(fsLog.Name())
		return string(data)
	}
	brokerSocket := "/run/sysrunc/fd-broker.sock"
	broker := exec.Command(filepath.Join(binDir, "sysrunc-fd-broker"), brokerSocket)
	broker.Stdout, broker.Stderr = brokerLog, brokerLog
	if err := broker.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stopBrokerCrashTestProcess(broker) })
	waitUntil(t, 10*time.Second, func() bool {
		_, err := os.Stat(brokerSocket)
		return err == nil
	}, func() string { data, _ := os.ReadFile(brokerLog.Name()); return string(data) })

	var fs *exec.Cmd
	startFS := func() {
		fs = exec.Command(filepath.Join(binDir, "sysrunc-fs"), "--session-recovery", "--mountpoint", fsRoot)
		fs.Env = append(os.Environ(), "SYSRUNC_FD_BROKER_SOCKET="+brokerSocket)
		fs.Stdout, fs.Stderr = fsLog, fsLog
		if err := fs.Start(); err != nil {
			t.Fatal(err)
		}
		waitUntil(t, 20*time.Second, func() bool {
			_, err := os.Stat("/run/sysrunc/sysfs.sock")
			return err == nil
		}, logs)
	}
	startFS()
	t.Cleanup(func() { stopBrokerCrashTestProcess(fs) })

	bundle := t.TempDir()
	if output, err := exec.Command(runtimePath, "spec", "-b", bundle).CombinedOutput(); err != nil {
		t.Fatalf("generate OCI spec: %v: %s", err, output)
	}
	rootfs := filepath.Join(bundle, "rootfs")
	for _, dir := range []string{"", "proc", "sys", "dev", "proof-output"} {
		if err := os.MkdirAll(filepath.Join(rootfs, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	program, err := os.ReadFile(probe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootfs, "probe"), program, 0755); err != nil {
		t.Fatal(err)
	}
	outputDir := t.TempDir()
	configPath := filepath.Join(bundle, "config.json")
	config, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	var spec specs.Spec
	if err := json.Unmarshal(config, &spec); err != nil {
		t.Fatal(err)
	}
	spec.Process.Args = []string{"/probe", "hold"}
	spec.Process.Terminal = false
	spec.Root.Readonly = true
	spec.Hooks = nil
	spec.Linux.Seccomp = nil
	spec.Annotations = map[string]string{"sysrunc.io/fs": "true"}
	hasNetworkNS := false
	for _, ns := range spec.Linux.Namespaces {
		if ns.Type == specs.NetworkNamespace {
			hasNetworkNS = true
		}
	}
	if !hasNetworkNS {
		spec.Linux.Namespaces = append(spec.Linux.Namespaces, specs.LinuxNamespace{Type: specs.NetworkNamespace})
	}
	spec.Mounts = append(spec.Mounts, specs.Mount{Destination: "/proof-output", Type: "bind", Source: outputDir, Options: []string{"rbind", "rw"}})
	config, err = json.Marshal(&spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, config, 0600); err != nil {
		t.Fatal(err)
	}
	id := fmt.Sprintf("broker-crash-%d", time.Now().UnixNano())
	stateRoot := filepath.Join(bundle, "state")
	runtimeCommand := func(args ...string) *exec.Cmd {
		cmd := exec.Command(filepath.Join(binDir, "sysrunc-oci-runtime"), append([]string{"--root", stateRoot}, args...)...)
		cmd.Env = append(os.Environ(), "SYSRUNC_OCI_RUNTIME="+runtimePath)
		return cmd
	}
	runRuntime := func(args ...string) ([]byte, error) {
		outputPath := filepath.Join(t.TempDir(), "runtime-output")
		outputFile, err := os.Create(outputPath)
		if err != nil {
			return nil, err
		}
		cmd := runtimeCommand(args...)
		// OCI create may leave an init process holding inherited descriptors.
		// Write to a file so Run waits only for the CLI process, not pipe EOF.
		cmd.Stdout, cmd.Stderr = outputFile, outputFile
		runErr := cmd.Run()
		if err := outputFile.Close(); err != nil && runErr == nil {
			runErr = err
		}
		output, err := os.ReadFile(outputPath)
		if err != nil && runErr == nil {
			runErr = err
		}
		return output, runErr
	}
	t.Cleanup(func() { _ = runtimeCommand("delete", "--force", id).Run() })
	if output, err := runRuntime("create", "-b", bundle, id); err != nil {
		t.Fatalf("create: %v: %s\nFS log: %s", err, output, logs())
	}
	if output, err := runRuntime("start", id); err != nil {
		t.Fatalf("start: %v: %s\nFS log: %s", err, output, logs())
	}
	waitUntil(t, 5*time.Second, func() bool {
		data, err := os.ReadFile(filepath.Join(outputDir, "result"))
		return err == nil && string(data) == "real-fuse-start-ok\n"
	}, logs)
	before, err := runRuntime("state", id)
	if err != nil {
		t.Fatal(err)
	}
	var state specs.State
	if err := json.Unmarshal(before, &state); err != nil || state.Pid <= 0 {
		t.Fatalf("invalid OCI state: %s: %v", before, err)
	}
	checkpoint := "/dev/shm/sysrunc/fs-restart.json"
	waitUntil(t, 5*time.Second, func() bool {
		data, err := os.ReadFile(checkpoint)
		return err == nil && bytes.Contains(data, []byte(id))
	}, logs)
	// 活 init 的提前注销必须被拒绝，且不能破坏后续同进程崩溃恢复。
	startTime, err := oci.ProcessStartTime(state.Pid)
	if err != nil {
		t.Fatal(err)
	}
	if err := oci.Unregister(id, state.Pid, startTime); err == nil || !strings.Contains(err.Error(), "code = FailedPrecondition") {
		t.Fatalf("live init unregister: %v\nFS log: %s", err, logs())
	}
	if data, err := os.ReadFile(checkpoint); err != nil || !bytes.Contains(data, []byte(id)) {
		t.Fatalf("live unregister lost checkpoint: %v", err)
	}
	if output, err := runRuntime("exec", id, "/probe", "exec"); err != nil || !bytes.Contains(output, []byte("real-fuse-exec-ok")) {
		t.Fatalf("live unregister broke FS: %v: %s\nFS log: %s", err, output, logs())
	}
	if err := fs.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := fs.Wait(); err == nil {
		t.Fatal("crashed FS exited successfully")
	}
	if err := broker.Process.Signal(syscall.Signal(0)); err != nil {
		t.Fatalf("FD broker died with FS: %v", err)
	}
	if err := os.Remove("/run/sysrunc/sysfs.sock"); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	startFS()
	client := &http.Client{Transport: &http.Transport{DialContext: func(_ context.Context, _, _ string) (net.Conn, error) {
		return net.Dial("unix", "/run/sysrunc/recovery-metrics.sock")
	}}}
	var scanMetrics []byte
	waitUntil(t, 30*time.Second, func() bool {
		response, err := client.Get("http://localhost/metrics")
		if err != nil {
			return false
		}
		defer response.Body.Close()
		var buf bytes.Buffer
		if _, err := buf.ReadFrom(response.Body); err != nil {
			return false
		}
		scanMetrics = buf.Bytes()
		return bytes.Contains(scanMetrics, []byte("sysrunc_fs_fallback_scan_duration_seconds_count 1"))
	}, logs)
	execOutput, err := runRuntime("exec", id, "/probe", "exec")
	if err != nil || !bytes.Contains(execOutput, []byte("real-fuse-exec-ok")) {
		t.Fatalf("exec after broker crash recovery: %v: %s\nFS log: %s", err, execOutput, logs())
	}
	after, err := runRuntime("state", id)
	if err != nil {
		t.Fatal(err)
	}
	var recovered specs.State
	if err := json.Unmarshal(after, &recovered); err != nil || recovered.Pid != state.Pid {
		t.Fatalf("container changed after broker crash recovery: before=%d after=%d err=%v", state.Pid, recovered.Pid, err)
	}
	response, err := client.Get("http://localhost/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var metrics bytes.Buffer
	if _, err := metrics.ReadFrom(response.Body); err != nil {
		t.Fatal(err)
	}
	var successes, failures uint64
	for _, line := range strings.Split(metrics.String(), "\n") {
		if strings.HasPrefix(line, "sysrunc_fs_recovery_successes_total ") {
			_, _ = fmt.Sscanf(line, "sysrunc_fs_recovery_successes_total %d", &successes)
		}
		if strings.HasPrefix(line, "sysrunc_fs_recovery_failures_total ") {
			_, _ = fmt.Sscanf(line, "sysrunc_fs_recovery_failures_total %d", &failures)
		}
	}
	if successes == 0 || failures != 0 {
		t.Fatalf("unexpected recovery metrics: %s", metrics.String())
	}
	t.Logf("same OCI PID %d recovered after FS SIGKILL; metrics:\n%s", state.Pid, metrics.String())
}

func stopBrokerCrashTestProcess(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil || cmd.ProcessState != nil {
		return
	}
	_ = cmd.Process.Signal(syscall.SIGTERM)
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		<-done
	}
}
