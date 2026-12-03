// sysrunc-oci-runtime is a small OCI runtime launcher. It prepares a bundle
// before create/run, then replaces itself with an unmodified runtime binary.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	runtimePath := os.Getenv("SYSRUNC_OCI_RUNTIME")
	if !filepath.IsAbs(runtimePath) {
		return fmt.Errorf("SYSRUNC_OCI_RUNTIME must be an absolute path")
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if filepath.Clean(runtimePath) == filepath.Clean(self) {
		return fmt.Errorf("OCI runtime points to the wrapper itself")
	}
	bundle, prepare, err := bundleFor(args)
	if err != nil {
		return err
	}
	if prepare {
		prep := os.Getenv("SYSRUNC_OCI_PREP")
		if prep == "" {
			prep = filepath.Join(filepath.Dir(self), "sysrunc-oci-prep")
		}
		hook := os.Getenv("SYSRUNC_OCI_HOOK")
		if hook == "" {
			hook = filepath.Join(filepath.Dir(self), "sysrunc-oci-hook")
		}
		cmd := exec.Command(prep, "--bundle", bundle, "--hook", hook)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("prepare OCI bundle: %w", err)
		}
	}
	return syscall.Exec(runtimePath, append([]string{runtimePath}, args...), os.Environ())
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
