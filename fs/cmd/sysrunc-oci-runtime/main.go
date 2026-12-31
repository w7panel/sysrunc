// sysrunc-oci-runtime is a small OCI runtime launcher. It prepares a bundle
// before create/run, then replaces itself with an unmodified runtime binary.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	specs "github.com/opencontainers/runtime-spec/specs-go"
	"github.com/w7panel/sysrunc/fs/internal/oci"
	"github.com/w7panel/sysrunc/fs/internal/shimproxy"
	"golang.org/x/sys/unix"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		if status, ok := err.(containerExitError); ok {
			os.Exit(status.code)
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) (result error) {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	selection, err := selectContainerRoute(self, args)
	if err != nil {
		return err
	}
	runtimePath := selection.runtime
	defer func() { selection.finish(result, hasDetachFlag(args)) }()
	if filepath.Clean(runtimePath) == filepath.Clean(self) {
		return fmt.Errorf("OCI runtime points to the wrapper itself")
	}
	bundle, prepare, err := bundleFor(args)
	if err != nil {
		return err
	}
	createAt := commandIndex(args, "create")
	runAt := commandIndex(args, "run")
	detachedRun := runAt >= 0 && hasDetachFlag(args[runAt+1:])
	if prepare {
		prep := os.Getenv("SYSRUNC_OCI_PREP")
		if prep == "" {
			prep = filepath.Join(filepath.Dir(self), "sysrunc-oci-prep")
		}
		hook := os.Getenv("SYSRUNC_OCI_HOOK")
		if hook == "" {
			hook = filepath.Join(filepath.Dir(self), "sysrunc-oci-hook")
		}
		prepArgs := []string{"--bundle", bundle, "--hook", hook}
		if createAt >= 0 || runAt >= 0 {
			prepArgs = append(prepArgs, "--poststart-mount=false")
		}
		cmd := exec.Command(prep, prepArgs...)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("prepare OCI bundle: %w", err)
		}
	}
	if createAt >= 0 {
		spec, err := readBundleSpec(bundle)
		if err != nil {
			return err
		}
		if oci.Enabled(spec) || oci.SpecialMounts(spec) != "" {
			return createAndMount(runtimePath, args, createAt, spec)
		}
	}
	if detachedRun {
		spec, err := readBundleSpec(bundle)
		if err != nil {
			return err
		}
		if oci.Enabled(spec) || oci.SpecialMounts(spec) != "" {
			return detachedCreateMountStart(runtimePath, args, runAt, spec)
		}
	}
	if runAt >= 0 {
		spec, err := readBundleSpec(bundle)
		if err != nil {
			return err
		}
		if oci.Enabled(spec) || oci.SpecialMounts(spec) != "" {
			return foregroundCreateMountStart(runtimePath, args, runAt, spec)
		}
	}
	if deleteAt := commandIndex(args, "delete"); deleteAt >= 0 {
		if scope := nestedInitScopeForDelete(runtimePath, args, deleteAt); scope != "" {
			return deleteWithNestedScopeRetry(runtimePath, args, scope)
		}
	}
	if at := commandIndex(args, "exec"); at >= 0 {
		if err := prepareExecProcess(runtimePath, args, at); err != nil {
			return err
		}
	}
	if selection.tracked && (selection.created || selection.command == "delete") {
		cmd := exec.Command(runtimePath, args...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		return runtimeCommandError(cmd.Run())
	}
	return syscall.Exec(runtimePath, append([]string{runtimePath}, args...), os.Environ())
}

func nestedInitScopeForDelete(runtimePath string, args []string, deleteAt int) string {
	if deleteAt+1 >= len(args) || args[len(args)-1] == "" || strings.HasPrefix(args[len(args)-1], "-") {
		return ""
	}
	force := false
	for _, arg := range args[deleteAt+1 : len(args)-1] {
		if arg == "--force" || arg == "-f" {
			force = true
		}
	}
	if !force {
		return ""
	}
	id := args[len(args)-1]
	stateArgs := append(append([]string(nil), args[:deleteAt]...), "state", id)
	data, err := exec.Command(runtimePath, stateArgs...).Output()
	if err != nil {
		return ""
	}
	var state specs.State
	if err := json.Unmarshal(data, &state); err != nil || state.ID != id || state.Pid <= 0 || !filepath.IsAbs(state.Bundle) {
		return ""
	}
	spec, err := readBundleSpec(state.Bundle)
	if err != nil || !oci.SystemdCgroupPrepared(spec) {
		return ""
	}
	cgroup, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", state.Pid))
	if err != nil {
		return ""
	}
	return nestedInitScopePath(string(cgroup))
}

func nestedInitScopePath(cgroup string) string {
	line := strings.TrimSpace(cgroup)
	if !strings.HasPrefix(line, "0::/") || strings.Contains(line, "\n") {
		return ""
	}
	rel := strings.TrimPrefix(line, "0::/")
	if rel != filepath.Clean(rel) || !strings.HasSuffix(rel, "/init.scope") || strings.HasPrefix(rel, "../") {
		return ""
	}
	return filepath.Join("/sys/fs/cgroup", rel)
}

func deleteWithNestedScopeRetry(runtimePath string, args []string, scope string) error {
	cmd := exec.Command(runtimePath, args...)
	cmd.Stdin, cmd.Stdout = os.Stdin, os.Stdout
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err == nil {
		_, _ = stderr.WriteTo(os.Stderr)
		return nil
	}
	// The prestart hook moves the init into a child cgroup. Some OCI runtimes
	// cannot remove the parent until that now-empty child is removed first.
	if removeErr := os.Remove(scope); removeErr == nil {
		retry := exec.Command(runtimePath, args...)
		retry.Stdin, retry.Stdout, retry.Stderr = os.Stdin, os.Stdout, os.Stderr
		return runtimeCommandError(retry.Run())
	}
	_, _ = stderr.WriteTo(os.Stderr)
	return runtimeCommandError(err)
}

func runtimeCommandError(err error) error {
	if exit, ok := err.(*exec.ExitError); ok {
		return containerExitError{exit.ExitCode()}
	}
	return err
}

func selectedRuntimePath(self string) (string, error) {
	runtimePath := os.Getenv("SYSRUNC_OCI_RUNTIME")
	if runtimePath == "" {
		data, err := os.ReadFile(self + ".runtime")
		if err != nil {
			return "", fmt.Errorf("read upstream OCI runtime selection: %w", err)
		}
		runtimePath = strings.TrimSpace(string(data))
	}
	if !filepath.IsAbs(runtimePath) || strings.ContainsAny(runtimePath, "\r\n") {
		return "", fmt.Errorf("upstream OCI runtime must be one absolute path")
	}
	return runtimePath, nil
}

func commandIndex(args []string, command string) int {
	for i, arg := range args {
		if arg == "run" && command == "run" {
			return i
		}
		if arg == command {
			return i
		}
		if arg == "run" || arg == "exec" || arg == "start" || arg == "delete" || arg == "state" {
			return -1
		}
	}
	return -1
}

func hasDetachFlag(args []string) bool {
	for _, arg := range args {
		if arg == "-d" || arg == "--detach" {
			return true
		}
	}
	return false
}

func detachedCreateMountStart(runtimePath string, args []string, runAt int, spec *specs.Spec) error {
	createArgs := append([]string(nil), args...)
	createArgs[runAt] = "create"
	filtered := createArgs[:runAt+1]
	for _, arg := range createArgs[runAt+1:] {
		if arg != "-d" && arg != "--detach" {
			filtered = append(filtered, arg)
		}
	}
	if err := createAndMount(runtimePath, filtered, runAt, spec); err != nil {
		return err
	}
	id := filtered[len(filtered)-1]
	startArgs := append(append([]string(nil), args[:runAt]...), "start", id)
	cmd := exec.Command(runtimePath, startArgs...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		deleteArgs := append(append([]string(nil), args[:runAt]...), "delete", "--force", id)
		_ = exec.Command(runtimePath, deleteArgs...).Run()
		return fmt.Errorf("start OCI container after FS mount: %w", err)
	}
	return nil
}

type containerExitError struct{ code int }

func (e containerExitError) Error() string {
	return fmt.Sprintf("container exited with status %d", e.code)
}

// The wrapper becomes the parent of the OCI init when the create command
// exits. This lets foreground run preserve the container's actual exit status.
func foregroundCreateMountStart(runtimePath string, args []string, runAt int, spec *specs.Spec) error {
	createArgs := append([]string(nil), args...)
	createArgs[runAt] = "create"
	filtered := createArgs[:runAt+1]
	keep := false
	for _, arg := range createArgs[runAt+1:] {
		switch arg {
		case "--keep":
			keep = true
		case "--no-subreaper":
			return fmt.Errorf("foreground FS run cannot use --no-subreaper: init exit status requires reaping")
		default:
			filtered = append(filtered, arg)
		}
	}
	if err := unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("enable OCI init reaping: %w", err)
	}
	id := filtered[len(filtered)-1]
	if err := createAndMount(runtimePath, filtered, runAt, spec); err != nil {
		return err
	}
	if !keep {
		defer func() {
			deleteArgs := append(append([]string(nil), args[:runAt]...), "delete", "--force", id)
			_ = exec.Command(runtimePath, deleteArgs...).Run()
		}()
	}
	stateArgs := append(append([]string(nil), args[:runAt]...), "state", id)
	stateData, err := exec.Command(runtimePath, stateArgs...).Output()
	if err != nil {
		return fmt.Errorf("read created OCI state: %w", err)
	}
	var state specs.State
	if err := json.Unmarshal(stateData, &state); err != nil || state.Pid <= 0 || state.ID != id {
		return fmt.Errorf("invalid created OCI state %q: %v", stateData, err)
	}
	startArgs := append(append([]string(nil), args[:runAt]...), "start", id)
	cmd := exec.Command(runtimePath, startArgs...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("start OCI container after FS mount: %w", err)
	}
	signals := make(chan os.Signal, 16)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT, syscall.SIGUSR1, syscall.SIGUSR2, syscall.SIGWINCH)
	defer signal.Stop(signals)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case sig := <-signals:
				_ = syscall.Kill(state.Pid, sig.(syscall.Signal))
			case <-done:
				return
			}
		}
	}()
	defer close(done)
	var status syscall.WaitStatus
	for {
		_, err := syscall.Wait4(state.Pid, &status, 0, nil)
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return fmt.Errorf("wait for OCI init %d: %w", state.Pid, err)
		}
		break
	}
	if status.Signaled() {
		return containerExitError{128 + int(status.Signal())}
	}
	if status.ExitStatus() != 0 {
		return containerExitError{status.ExitStatus()}
	}
	return nil
}

// OCI create returns while the init process is paused. Mounting here gates a
// subsequent start without depending on poststart hook scheduling.
func readBundleSpec(bundle string) (*specs.Spec, error) {
	specData, err := os.ReadFile(filepath.Join(bundle, "config.json"))
	if err != nil {
		return nil, err
	}
	var spec specs.Spec
	if err := json.Unmarshal(specData, &spec); err != nil {
		return nil, err
	}
	return &spec, nil
}

func createAndMount(runtimePath string, args []string, createAt int, spec *specs.Spec) error {
	if createAt+1 >= len(args) {
		return fmt.Errorf("missing container ID for OCI create")
	}
	id := args[len(args)-1]
	if id == "" || strings.HasPrefix(id, "-") {
		return fmt.Errorf("missing container ID for OCI create")
	}
	cmd := exec.Command(runtimePath, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := addPreservedFiles(cmd, args[createAt+1:]); err != nil {
		return err
	}
	defer func() {
		for _, file := range cmd.ExtraFiles {
			_ = file.Close()
		}
	}()
	if err := cmd.Run(); err != nil {
		return err
	}
	created := true
	defer func() {
		if created {
			deleteArgs := append(append([]string(nil), args[:createAt]...), "delete", "--force", id)
			_ = exec.Command(runtimePath, deleteArgs...).Run()
		}
	}()
	stateArgs := append(append([]string(nil), args[:createAt]...), "state", id)
	stateData, err := exec.Command(runtimePath, stateArgs...).Output()
	if err != nil {
		return fmt.Errorf("read created OCI state: %w", err)
	}
	var state specs.State
	if err := json.Unmarshal(stateData, &state); err != nil || state.Pid <= 0 || state.ID != id {
		return fmt.Errorf("invalid created OCI state %q: %v", stateData, err)
	}
	if err := oci.Mount(spec, id, state.Pid); err != nil {
		return fmt.Errorf("mount FS before OCI start: %w", err)
	}
	if spec.Annotations[shimproxy.Annotation] == "true" &&
		spec.Annotations["io.kubernetes.cri.container-name"] == "k3s-server" {
		hook := os.Getenv("SYSRUNC_OCI_HOOK")
		if hook == "" {
			self, err := os.Executable()
			if err != nil {
				return err
			}
			hook = filepath.Join(filepath.Dir(self), "sysrunc-oci-hook")
		}
		cmd := exec.Command(hook, "--recover-shim")
		cmd.Stdin = bytes.NewReader(stateData)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("recover inner K3s shim before OCI start: %w", err)
		}
	}
	created = false
	return nil
}

func addPreservedFiles(cmd *exec.Cmd, args []string) error {
	count := 0
	for i, arg := range args {
		value := ""
		switch {
		case arg == "--preserve-fds":
			if i+1 >= len(args) {
				return fmt.Errorf("missing --preserve-fds value")
			}
			value = args[i+1]
		case strings.HasPrefix(arg, "--preserve-fds="):
			value = strings.TrimPrefix(arg, "--preserve-fds=")
		default:
			continue
		}
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 || n > 1024 {
			return fmt.Errorf("invalid --preserve-fds value %q", value)
		}
		count = n
	}
	for fd := 3; fd < 3+count; fd++ {
		dup, err := unix.Dup(fd)
		if err != nil {
			for _, file := range cmd.ExtraFiles {
				_ = file.Close()
			}
			cmd.ExtraFiles = nil
			return fmt.Errorf("preserve inherited fd %d: %w", fd, err)
		}
		cmd.ExtraFiles = append(cmd.ExtraFiles, os.NewFile(uintptr(dup), fmt.Sprintf("preserved-fd-%d", fd)))
	}
	return nil
}

func bundleFor(args []string) (string, bool, error) {
	create := false
	for _, arg := range args {
		switch arg {
		case "create", "run":
			create = true
		case "checkpoint", "delete", "events", "exec", "features", "kill", "list", "pause", "ps", "restore", "resume", "spec", "start", "state", "update":
			return "", false, nil
		}
		if create {
			break
		}
	}
	if !create {
		return "", false, nil
	}
	bundle := "."
	for i, arg := range args {
		if arg == "--bundle" || arg == "-b" {
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "-") {
				return "", false, fmt.Errorf("missing bundle path after %s", arg)
			}
			bundle = args[i+1]
		}
		if strings.HasPrefix(arg, "--bundle=") {
			bundle = strings.TrimPrefix(arg, "--bundle=")
		}
	}
	abs, err := filepath.Abs(bundle)
	return abs, true, err
}
