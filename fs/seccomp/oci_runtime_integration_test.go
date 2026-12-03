package seccomp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	specs "github.com/opencontainers/runtime-spec/specs-go"
)

type integrationContainer struct {
	execListenerContainer
	initPID atomic.Uint32
}

func (c *integrationContainer) InitPid() uint32 { return c.initPID.Load() }

const integrationSleeper = `#include <unistd.h>
int main(void) { sleep(120); return 0; }
`

const integrationProbe = `#include <fcntl.h>
#include <unistd.h>
int main(void) {
    int fd = open("/probe-input", O_RDONLY);
    if (fd < 0) return 2;
    char data[16];
    if (read(fd, data, sizeof(data)) <= 0) return 3;
    close(fd);
    return write(1, "fs-tracer-openat-ok\n", 20) == 20 ? 0 : 4;
}
`

// Run inside a private mount namespace with SYSRUNC_OCI_INTEGRATION=1 and
// SYSRUNC_OCI_RUNTIMES=<paths>. This exercises the actual FS tracer and kernel
// seccomp FD with unmodified OCI runtimes.
func TestOCIRuntimeSeccompListenerIntegration(t *testing.T) {
	if os.Getenv("SYSRUNC_OCI_INTEGRATION") != "1" {
		t.Skip("requires private mount namespace and OCI runtime fixture")
	}
	runtimes := strings.Fields(os.Getenv("SYSRUNC_OCI_RUNTIMES"))
	if len(runtimes) == 0 {
		t.Fatal("set SYSRUNC_OCI_RUNTIMES")
	}
	if _, err := os.Stat(seccompTracerSockAddr); err == nil {
		t.Fatal("seccomp listener socket already exists")
	}
	defer os.Remove(seccompTracerSockAddr)
	defer os.Remove(filepath.Dir(seccompTracerSockAddr))

	container := &integrationContainer{}
	css := execListenerCSS{container: container}
	service := &SyscallMonitorService{css: css, closeSeccompOnContExit: true}
	tracer := newSyscallTracer(service)
	if tracer == nil {
		t.Fatal("cannot initialize FS tracer")
	}
	service.tracer = tracer
	if err := tracer.start(); err != nil {
		t.Fatal(err)
	}
	defer tracer.srv.Close()

	for _, runtime := range runtimes {
		t.Run(filepath.Base(runtime), func(t *testing.T) {
			bundle := t.TempDir()
			cmd := exec.Command("runc", "spec", "-b", bundle)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("generate OCI spec: %v: %s", err, output)
			}
			rootfs := filepath.Join(bundle, "rootfs")
			for _, dir := range []string{"", "proc", "sys", "dev"} {
				if err := os.MkdirAll(filepath.Join(rootfs, dir), 0755); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(rootfs, "probe-input"), []byte("ok"), 0644); err != nil {
				t.Fatal(err)
			}
			for name, source := range map[string]string{"sleeper": integrationSleeper, "probe": integrationProbe} {
				cmd := exec.Command("cc", "-static", "-O2", "-x", "c", "-o", filepath.Join(rootfs, name), "-")
				cmd.Stdin = strings.NewReader(source)
				if output, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("compile %s: %v: %s", name, err, output)
				}
			}
			data, err := os.ReadFile(filepath.Join(bundle, "config.json"))
			if err != nil {
				t.Fatal(err)
			}
			var spec specs.Spec
			if err := json.Unmarshal(data, &spec); err != nil {
				t.Fatal(err)
			}
			spec.Process.Args = []string{"/sleeper"}
			spec.Process.Terminal = false
			spec.Hooks = nil
			spec.Linux.Seccomp = &specs.LinuxSeccomp{
				DefaultAction: specs.ActAllow,
				ListenerPath:  seccompTracerSockAddr,
				Syscalls:      []specs.LinuxSyscall{{Names: []string{"openat"}, Action: specs.ActNotify}},
			}
			data, err = json.Marshal(&spec)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(bundle, "config.json"), data, 0600); err != nil {
				t.Fatal(err)
			}
			root := filepath.Join(bundle, "state")
			id := fmt.Sprintf("fs-proof-%d", time.Now().UnixNano())
			command := func(args ...string) *exec.Cmd {
				cmd := exec.Command(runtime, append([]string{"--root", root}, args...)...)
				return cmd
			}
			defer command("delete", "--force", id).Run()
			cmd = command("run", "-d", "-b", bundle, id)
			log, err := os.Create(filepath.Join(bundle, "runtime.log"))
			if err != nil {
				t.Fatal(err)
			}
			cmd.Stdout, cmd.Stderr = log, log
			err = cmd.Run()
			log.Close()
			if err != nil {
				output, _ := os.ReadFile(filepath.Join(bundle, "runtime.log"))
				t.Fatalf("run: %v: %s", err, output)
			}
			stateOutput, err := command("state", id).Output()
			if err != nil {
				t.Fatalf("state: %v", err)
			}
			var state specs.State
			if err := json.Unmarshal(stateOutput, &state); err != nil || state.Pid <= 0 {
				t.Fatalf("invalid OCI state %s: %v", stateOutput, err)
			}
			container.initPID.Store(uint32(state.Pid))
			before := tracer.notificationsReceived.Load()
			cmd = command("exec", id, "/probe")
			output, err := cmd.CombinedOutput()
			if err != nil || !bytes.Contains(output, []byte("fs-tracer-openat-ok")) {
				t.Fatalf("exec: %v: %s", err, output)
			}
			if tracer.notificationsReceived.Load() <= before {
				t.Fatal("exec produced no notification for FS tracer")
			}
			tracer.seccompSessionMu.RLock()
			sessions := append([]seccompSession(nil), tracer.seccompSessionCMap[id]...)
			tracer.seccompSessionMu.RUnlock()
			if len(sessions) != 2 {
				t.Fatalf("want init and exec listeners, got %+v", sessions)
			}
			if strings.Contains(runtime, "crun") && sessions[1].pid != 0 {
				t.Fatalf("crun exec session should retain unknown PID, got %+v", sessions[1])
			}
			if output, err := command("delete", "--force", id).CombinedOutput(); err != nil {
				t.Fatalf("delete: %v: %s", err, output)
			}
			deadline := time.Now().Add(2 * time.Second)
			for {
				tracer.seccompSessionMu.RLock()
				remaining := len(tracer.seccompSessionCMap[id])
				tracer.seccompSessionMu.RUnlock()
				if remaining == 0 {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("%d seccomp listeners retained after container delete", remaining)
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
}
