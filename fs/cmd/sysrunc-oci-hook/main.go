// sysrunc-oci-hook is an OCI prestart hook for unmodified runtimes. It reads
// the OCI state on stdin and registers the paused container with Sysrunc FS.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	specs "github.com/opencontainers/runtime-spec/specs-go"
	"github.com/w7panel/sysrunc/fs/oci"
)

func main() {
	if err := run(os.Stdin); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type fsOps struct {
	preRegister func(*specs.Spec, string) error
	register    func(*specs.Spec, string, int, uint64) error
	mount       func(*specs.Spec, string, int) error
	unregister  func(string) error
}

func run(input io.Reader) error {
	return runWithOps(input, fsOps{
		preRegister: oci.PreRegister,
		register:    oci.Register,
		mount:       oci.Mount,
		unregister:  oci.Unregister,
	})
}

func runWithOps(input io.Reader, ops fsOps) error {
	var state specs.State
	if err := json.NewDecoder(input).Decode(&state); err != nil {
		return fmt.Errorf("read OCI state: %w", err)
	}
	if state.ID == "" || state.Pid <= 0 || !filepath.IsAbs(state.Bundle) {
		return fmt.Errorf("invalid OCI hook state")
	}
	data, err := os.ReadFile(filepath.Join(state.Bundle, "config.json"))
	if err != nil {
		return fmt.Errorf("read OCI spec: %w", err)
	}
	var spec specs.Spec
	if err := json.Unmarshal(data, &spec); err != nil {
		return fmt.Errorf("decode OCI spec: %w", err)
	}
	if !oci.Enabled(&spec) {
		return nil
	}
	if spec.Linux == nil {
		return fmt.Errorf("FS container requires Linux spec")
	}
	if err := ops.preRegister(&spec, state.ID); err != nil {
		return err
	}
	registered := false
	defer func() {
		if !registered {
			_ = ops.unregister(state.ID)
		}
	}()
	startTime, err := oci.ProcessStartTime(state.Pid)
	if err != nil {
		return fmt.Errorf("read OCI init identity: %w", err)
	}
	if err := ops.register(&spec, state.ID, state.Pid, startTime); err != nil {
		return fmt.Errorf("register OCI container with FS: %w", err)
	}
	if err := ops.mount(&spec, state.ID, state.Pid); err != nil {
		return fmt.Errorf("mount FS into OCI container: %w", err)
	}
	registered = true
	return nil
}
