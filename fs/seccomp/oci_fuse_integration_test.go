package seccomp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	specs "github.com/opencontainers/runtime-spec/specs-go"
	"golang.org/x/sys/unix"
)

// The opt-in test must be run as root in an isolated mount namespace with a
// working /dev/fuse. It exercises the full daemon, not an RPC stand-in.
const ociFuseProbe = `#define _GNU_SOURCE
#include <stdio.h>
#include <string.h>
#include <sys/statfs.h>
#include <unistd.h>
#define FUSE_MAGIC 0x65735546
static int check(const char *path) {
    struct statfs st;
    if (statfs(path, &st) || st.f_type != FUSE_MAGIC) return 1;
    FILE *f = fopen(path, "r");
    if (!f) return 2;
    char data[128];
    size_t n = fread(data, 1, sizeof(data), f);
    fclose(f);
    return n == 0;
}
int main(int argc, char **argv) {
    if (check("/proc/cpuinfo") || check("/proc/meminfo") ||
        check("/proc/sys/kernel/threads-max") ||
        check("/sys/devices/system/cpu/online") ||
        check("/proc/uptime")) return 10;
    FILE *uptime = fopen("/proc/uptime", "r");
    if (!uptime) return 14;
    double seconds = -1;
    int scanned = fscanf(uptime, "%lf", &seconds);
    fclose(uptime);
    if (scanned != 1 || seconds < 0 || seconds > 60) return 15;
    FILE *f = fopen("/proc/self/mountinfo", "r");
    if (!f) return 11;
    char *line = NULL; size_t cap = 0; int mounts = 0, cpu = 0;
    while (getline(&line, &cap, f) > 0) {
        if (!strstr(line, " - fuse sysruncfs ")) continue;
        mounts++;
        if (strstr(line, " /proc/cpuinfo ") && strstr(line, " ro,")) cpu = 1;
    }
    fclose(f);
    if (mounts != 14 || !cpu) return 12;
    if (argc > 1 && strcmp(argv[1], "exec") == 0) {
        puts("real-fuse-exec-ok");
        return 0;
    }
    f = fopen("/proof-output/result", "w");
    if (!f) return 13;
    fputs("real-fuse-start-ok\n", f);
    fclose(f);
    sleep(60);
    return 0;
}
`

const ociSpecialProbe = `#include <stdio.h>
#include <string.h>
#include <sys/statfs.h>
#include <unistd.h>
int main(int argc, char **argv) {
    int verify = 0, fs = 0;
    for (int i = 1; i < argc; i++) {
        if (strcmp(argv[i], "verify") == 0) verify = 1;
        if (strcmp(argv[i], "fs") == 0) fs = 1;
    }
    if (verify) {
        FILE *old = fopen("/var/lib/docker/created.txt", "r");
        if (!old) return 15;
        char prior[32] = {0};
        size_t got = fread(prior, 1, sizeof(prior) - 1, old);
        fclose(old);
        if (got == 0 || strcmp(prior, "persistent-data\n")) return 16;
    }
    FILE *f = fopen("/var/lib/docker/seed.txt", "r");
    if (!f) return 10;
    char data[32] = {0};
    size_t n = fread(data, 1, sizeof(data) - 1, f);
    fclose(f);
    if (n == 0 || strcmp(data, "image-data\n")) return 11;
    f = fopen("/var/lib/docker/created.txt", "w");
    if (!f) return 12;
    fputs("persistent-data\n", f);
    fclose(f);
    if (fs) {
        struct statfs st;
        if (statfs("/proc/cpuinfo", &st) || st.f_type != 0x65735546) return 13;
    }
    f = fopen("/proof-output/result", "w");
    if (!f) return 14;
    fputs("real-special-start-ok\n", f);
    fclose(f);
    sleep(60);
    return 0;
}
`

func TestOCIRealFuseIntegration(t *testing.T) {
	if os.Getenv("SYSRUNC_OCI_FUSE_INTEGRATION") != "1" {
		t.Skip("set SYSRUNC_OCI_FUSE_INTEGRATION=1 in a private mount namespace")
	}
	if len(strings.Fields(os.Getenv("SYSRUNC_OCI_RUNTIMES"))) < 2 {
		t.Fatal("set SYSRUNC_OCI_RUNTIMES to at least two unmodified OCI runtime paths")
	}
	selfNS, err := os.Readlink("/proc/self/ns/mnt")
	if err != nil {
		t.Fatal(err)
	}
	initNS, err := os.Readlink("/proc/1/ns/mnt")
	if err != nil {
		t.Fatal(err)
	}
	if selfNS == initNS {
		t.Fatal("run this test under unshare -m --propagation private")
	}
	if f, err := os.OpenFile("/dev/fuse", os.O_RDWR, 0); err != nil {
		t.Fatalf("real /dev/fuse required: %v", err)
	} else {
		f.Close()
	}
	if err := os.MkdirAll("/run/sysrunc", 0700); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mount("tmpfs", "/run/sysrunc", "tmpfs", 0, "mode=0700"); err != nil {
		t.Fatalf("isolate FS sockets: %v", err)
	}
	t.Cleanup(func() { _ = unix.Unmount("/run/sysrunc", 0) })

	binDir := t.TempDir()
	for _, name := range []string{"sysrunc-fs", "sysrunc-oci-runtime", "sysrunc-oci-prep", "sysrunc-oci-hook"} {
		cmd := exec.Command("go", "build", "-o", filepath.Join(binDir, name), "../cmd/"+name)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v: %s", name, err, out)
		}
	}
	probe := filepath.Join(binDir, "probe")
	compile := exec.Command("cc", "-static", "-O2", "-x", "c", "-o", probe, "-")
	compile.Stdin = strings.NewReader(ociFuseProbe)
	if out, err := compile.CombinedOutput(); err != nil {
		t.Fatalf("compile real FUSE probe: %v: %s", err, out)
	}
	specialProbe := filepath.Join(binDir, "special-probe")
	compile = exec.Command("cc", "-static", "-O2", "-x", "c", "-o", specialProbe, "-")
	compile.Stdin = strings.NewReader(ociSpecialProbe)
	if out, err := compile.CombinedOutput(); err != nil {
		t.Fatalf("compile real special mount probe: %v: %s", err, out)
	}
	fuseMount := filepath.Join(t.TempDir(), "fuse")
	if err := os.Mkdir(fuseMount, 0700); err != nil {
		t.Fatal(err)
	}
	fsLogPath := filepath.Join(t.TempDir(), "sysrunc-fs.log")
	fsLog, err := os.Create(fsLogPath)
	if err != nil {
		t.Fatal(err)
	}
	fs := exec.Command(filepath.Join(binDir, "sysrunc-fs"), "--mountpoint", fuseMount, "--log-level", "info")
	fs.Stdout, fs.Stderr = fsLog, fsLog
	if err := fs.Start(); err != nil {
		fsLog.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = fs.Process.Signal(unix.SIGTERM)
		done := make(chan struct{})
		go func() { _ = fs.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			_ = fs.Process.Kill()
			<-done
		}
		_ = fsLog.Close()
		_ = os.Remove("/run/sysrunc/sysfs.sock")
		_ = os.Remove("/run/sysrunc/sysfs-seccomp.sock")
	})
	waitUntil(t, 10*time.Second, func() bool {
		_, err := os.Stat("/run/sysrunc/sysfs.sock")
		return err == nil
	}, func() string {
		data, _ := os.ReadFile(fsLogPath)
		return string(data)
	})

	for i, runtimePath := range strings.Fields(os.Getenv("SYSRUNC_OCI_RUNTIMES")) {
		runtimeEnv := "SYSRUNC_OCI_RUNTIME=" + runtimePath
		if i == 1 {
			if err := os.WriteFile(filepath.Join(binDir, "sysrunc-oci-runtime.runtime"), []byte(runtimePath+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			runtimeEnv = "SYSRUNC_OCI_RUNTIME="
		}
		t.Run(filepath.Base(runtimePath), func(t *testing.T) {
			for _, security := range []string{"standard", "nested-system"} {
				t.Run(security, func(t *testing.T) {
					for _, mode := range []string{"create", "run-detached"} {
						t.Run(mode, func(t *testing.T) {
							testOCIRealFuseRuntime(t, binDir, probe, runtimeEnv, security, mode)
						})
					}
				})
			}
			for _, fuseEnabled := range []bool{false, true} {
				name := "rootfs-only"
				if fuseEnabled {
					name = "fs-and-rootfs"
				}
				t.Run(name, func(t *testing.T) {
					testOCIRealSpecialRuntime(t, binDir, specialProbe, runtimeEnv, fuseEnabled)
				})
			}
		})
	}
}

func testOCIRealSpecialRuntime(t *testing.T, binDir, probe, runtimeEnv string, fuseEnabled bool) {
	bundle := t.TempDir()
	if out, err := exec.Command("runc", "spec", "-b", bundle).CombinedOutput(); err != nil {
		t.Fatalf("generate OCI spec: %v: %s", err, out)
	}
	rootfs := filepath.Join(bundle, "rootfs")
	for _, dir := range []string{"", "proc", "sys", "dev", "proof-output", "var/lib/docker"} {
		if err := os.MkdirAll(filepath.Join(rootfs, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(rootfs, "var/lib/docker/seed.txt"), []byte("image-data\n"), 0644); err != nil {
		t.Fatal(err)
	}
	program, err := os.ReadFile(probe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootfs, "special-probe"), program, 0755); err != nil {
		t.Fatal(err)
	}
	outputDir := t.TempDir()
	pvcDir := t.TempDir()
	id := fmt.Sprintf("special-proof-%d", time.Now().UnixNano())
	sum := sha256.Sum256([]byte(id))
	handoffDir := "/run/sysrunc/rootfs-pvc-handoff"
	if err := os.MkdirAll(handoffDir, 0700); err != nil {
		t.Fatal(err)
	}
	handoffPath := filepath.Join(handoffDir, hex.EncodeToString(sum[:])+".json")
	handoff, err := json.Marshal(map[string]any{
		"version": 1, "snapshotKey": id, "podUID": "proof-pod", "containerName": "app",
		"volumeName": "rootfs", "pvcMountPath": pvcDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(handoffPath, handoff, 0600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(handoffPath) })
	configPath := filepath.Join(bundle, "config.json")
	config, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	var spec specs.Spec
	if err := json.Unmarshal(config, &spec); err != nil {
		t.Fatal(err)
	}
	spec.Process.Args = []string{"/special-probe"}
	if fuseEnabled {
		spec.Process.Args = append(spec.Process.Args, "fs")
	}
	spec.Process.Terminal = false
	spec.Root.Readonly = true
	spec.Hooks = nil
	spec.Linux.Seccomp = nil
	spec.Annotations = map[string]string{
		"sysrunc.io/rootfs-rw-layer":       `[{"name":"app","volumeName":"rootfs","path":"containers/app","persistentSpecialMounts":true}]`,
		"io.kubernetes.cri.container-name": "app", "io.kubernetes.cri.sandbox-uid": "proof-pod",
	}
	if fuseEnabled {
		spec.Annotations["sysrunc.io/fs"] = "true"
	}
	spec.Mounts = append(spec.Mounts, specs.Mount{Destination: "/proof-output", Type: "bind", Source: outputDir, Options: []string{"rbind", "rw"}})
	config, err = json.Marshal(&spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, config, 0600); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(bundle, "state")
	command := func(args ...string) *exec.Cmd {
		cmd := exec.Command(filepath.Join(binDir, "sysrunc-oci-runtime"), append([]string{"--root", root}, args...)...)
		cmd.Env = append(os.Environ(), runtimeEnv)
		return cmd
	}
	t.Cleanup(func() { _ = command("delete", "--force", id).Run() })
	createLog, err := os.Create(filepath.Join(bundle, "create.log"))
	if err != nil {
		t.Fatal(err)
	}
	create := command("create", "-b", bundle, id)
	create.Stdout, create.Stderr = createLog, createLog
	err = create.Run()
	_ = createLog.Close()
	if err != nil {
		data, _ := os.ReadFile(filepath.Join(bundle, "create.log"))
		t.Fatalf("create special mount: %v: %s", err, data)
	}
	stateData, err := command("state", id).Output()
	if err != nil {
		t.Fatal(err)
	}
	var state specs.State
	if err := json.Unmarshal(stateData, &state); err != nil || state.Pid <= 0 {
		t.Fatalf("invalid state %s: %v", stateData, err)
	}
	mountinfo, err := os.ReadFile(fmt.Sprintf("/proc/%d/mountinfo", state.Pid))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(mountinfo, []byte(" /var/lib/docker ")) {
		t.Fatalf("special mount missing before start: %s", mountinfo)
	}
	if fuseEnabled && bytes.Count(mountinfo, []byte(" - fuse sysruncfs ")) != 14 {
		t.Fatal("FS mounts missing in combined FS and rootfs case")
	}
	startLog, err := os.Create(filepath.Join(bundle, "start.log"))
	if err != nil {
		t.Fatal(err)
	}
	start := command("start", id)
	start.Stdout, start.Stderr = startLog, startLog
	err = start.Run()
	_ = startLog.Close()
	if err != nil {
		data, _ := os.ReadFile(filepath.Join(bundle, "start.log"))
		t.Fatalf("start special mount: %v: %s", err, data)
	}
	waitUntil(t, 5*time.Second, func() bool {
		data, err := os.ReadFile(filepath.Join(outputDir, "result"))
		return err == nil && string(data) == "real-special-start-ok\n"
	}, func() string {
		data, _ := os.ReadFile(filepath.Join(outputDir, "result"))
		return fmt.Sprintf("special init result: %q", data)
	})
	data, err := os.ReadFile(filepath.Join(pvcDir, "containers/app/special/var/lib/docker/created.txt"))
	if err != nil || string(data) != "persistent-data\n" {
		t.Fatalf("persistent special data: %q: %v", data, err)
	}
	if out, err := command("delete", "--force", id).CombinedOutput(); err != nil {
		t.Fatalf("delete first container: %v: %s", err, out)
	}
	secondID := id + "-again"
	secondSum := sha256.Sum256([]byte(secondID))
	secondHandoffPath := filepath.Join(handoffDir, hex.EncodeToString(secondSum[:])+".json")
	secondHandoff, err := json.Marshal(map[string]any{
		"version": 1, "snapshotKey": secondID, "podUID": "proof-pod", "containerName": "app",
		"volumeName": "rootfs", "pvcMountPath": pvcDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secondHandoffPath, secondHandoff, 0600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = command("delete", "--force", secondID).Run()
		_ = os.Remove(secondHandoffPath)
	})
	prepared, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(prepared, &spec); err != nil {
		t.Fatal(err)
	}
	spec.Process.Args = append(spec.Process.Args, "verify")
	prepared, err = json.Marshal(&spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, prepared, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(outputDir, "result")); err != nil {
		t.Fatal(err)
	}
	secondLog, err := os.Create(filepath.Join(bundle, "second-create.log"))
	if err != nil {
		t.Fatal(err)
	}
	secondCreate := command("create", "-b", bundle, secondID)
	secondCreate.Stdout, secondCreate.Stderr = secondLog, secondLog
	err = secondCreate.Run()
	_ = secondLog.Close()
	if err != nil {
		output, _ := os.ReadFile(filepath.Join(bundle, "second-create.log"))
		t.Fatalf("recreate with same PVC: %v: %s", err, output)
	}
	secondStartLog, err := os.Create(filepath.Join(bundle, "second-start.log"))
	if err != nil {
		t.Fatal(err)
	}
	secondStart := command("start", secondID)
	secondStart.Stdout, secondStart.Stderr = secondStartLog, secondStartLog
	err = secondStart.Run()
	_ = secondStartLog.Close()
	if err != nil {
		output, _ := os.ReadFile(filepath.Join(bundle, "second-start.log"))
		t.Fatalf("restart with persistent PVC: %v: %s", err, output)
	}
	waitUntil(t, 5*time.Second, func() bool {
		result, err := os.ReadFile(filepath.Join(outputDir, "result"))
		return err == nil && string(result) == "real-special-start-ok\n"
	}, func() string { return "recreated app did not read persistent PVC data" })
}

func testOCIRealFuseRuntime(t *testing.T, binDir, probe, runtimeEnv, security, mode string) {
	bundle := t.TempDir()
	generate := exec.Command("runc", "spec", "-b", bundle)
	if out, err := generate.CombinedOutput(); err != nil {
		t.Fatalf("generate OCI spec: %v: %s", err, out)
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
	spec.Process.Args = []string{"/probe"}
	spec.Process.Terminal = false
	spec.Root.Readonly = true
	spec.Hooks = nil
	spec.Annotations = map[string]string{"sysrunc.io/fs": "true"}
	if security == "nested-system" {
		spec.Annotations["sysrunc.io/nested-system-container"] = "true"
	}
	spec.Linux.Seccomp = nil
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
	id := fmt.Sprintf("fuse-proof-%d", time.Now().UnixNano())
	root := filepath.Join(bundle, "state")
	command := func(args ...string) *exec.Cmd {
		cmd := exec.Command(filepath.Join(binDir, "sysrunc-oci-runtime"), append([]string{"--root", root}, args...)...)
		cmd.Env = append(os.Environ(), runtimeEnv)
		return cmd
	}
	runLogged := func(args ...string) error {
		logPath := filepath.Join(bundle, args[0]+".log")
		log, err := os.Create(logPath)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, filepath.Join(binDir, "sysrunc-oci-runtime"), append([]string{"--root", root}, args...)...)
		cmd.Env = append(os.Environ(), runtimeEnv)
		cmd.Stdout, cmd.Stderr = log, log
		err = cmd.Run()
		_ = log.Close()
		if err != nil {
			output, _ := os.ReadFile(logPath)
			return fmt.Errorf("%s: %w: %s", args[0], err, output)
		}
		return nil
	}
	t.Cleanup(func() { _ = command("delete", "--force", id).Run() })
	createArgs := []string{"create", "-b", bundle, id}
	if mode == "run-detached" {
		createArgs = []string{"run", "-d", "-b", bundle, id}
	}
	if err := runLogged(createArgs...); err != nil {
		t.Fatalf("create and mount: %v", err)
	}
	stateData, err := command("state", id).Output()
	if err != nil {
		t.Fatal(err)
	}
	var state specs.State
	if err := json.Unmarshal(stateData, &state); err != nil || state.Pid <= 0 {
		t.Fatalf("invalid created state %s: %v", stateData, err)
	}
	mountinfo, err := os.ReadFile(fmt.Sprintf("/proc/%d/mountinfo", state.Pid))
	if err != nil {
		t.Fatal(err)
	}
	if count := bytes.Count(mountinfo, []byte(" - fuse sysruncfs ")); count != 14 || !bytes.Contains(mountinfo, []byte(" /proc/cpuinfo ro,")) {
		t.Fatalf("after %s: want 14 read-only FUSE mounts, got %d: %s", mode, count, mountinfo)
	}
	if mode == "create" {
		if err := runLogged("start", id); err != nil {
			t.Fatalf("start: %v", err)
		}
	}
	resultPath := filepath.Join(outputDir, "result")
	waitUntil(t, 5*time.Second, func() bool {
		data, err := os.ReadFile(resultPath)
		return err == nil && string(data) == "real-fuse-start-ok\n"
	}, func() string {
		data, _ := os.ReadFile(resultPath)
		return fmt.Sprintf("immediate init probe result: %q", data)
	})
	if out, err := command("exec", id, "/probe", "exec").CombinedOutput(); err != nil || !bytes.Contains(out, []byte("real-fuse-exec-ok")) {
		t.Fatalf("exec probe: %v: %s", err, out)
	}
}

func waitUntil(t *testing.T, timeout time.Duration, ready func() bool, diagnostics func() string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !ready() {
		if time.Now().After(deadline) {
			t.Fatal(diagnostics())
		}
		time.Sleep(20 * time.Millisecond)
	}
}
