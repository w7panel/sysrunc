package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	specs "github.com/opencontainers/runtime-spec/specs-go"
	"github.com/w7panel/sysrunc/fs/internal/oci"
)

// CRI passes exec's process spec in a temporary file. Prepare that spec just as
// Sysbox does for exec; ordinary containers retain the upstream runtime path.
func prepareExecProcess(runtimePath string, args []string, at int) error {
	path := ""
	for i := at + 1; i < len(args); i++ {
		if args[i] == "--process" || args[i] == "-p" {
			if i+1 >= len(args) {
				return fmt.Errorf("missing exec process path")
			}
			path = args[i+1]
			i++
		} else if strings.HasPrefix(args[i], "--process=") {
			path = strings.TrimPrefix(args[i], "--process=")
		}
	}
	if path == "" {
		return nil
	}
	id := args[len(args)-1]
	if strings.HasPrefix(id, "-") || id == path {
		return fmt.Errorf("missing exec container ID")
	}
	stateArgs := append(append([]string(nil), args[:at]...), "state", id)
	data, err := exec.Command(runtimePath, stateArgs...).Output()
	if err != nil {
		return fmt.Errorf("read exec container state: %w", err)
	}
	var state specs.State
	if err := json.Unmarshal(data, &state); err != nil {
		return err
	}
	if state.ID != id || state.Pid <= 0 || !filepath.IsAbs(state.Bundle) {
		return fmt.Errorf("invalid exec container state")
	}
	spec, err := readBundleSpec(state.Bundle)
	if err != nil {
		return err
	}
	if !oci.SystemContainerEnabled(spec) {
		return nil
	}
	data, err = os.ReadFile(path)
	if err != nil {
		return err
	}
	var process specs.Process
	if err := json.Unmarshal(data, &process); err != nil {
		return err
	}
	if err := oci.PrepareSystemExec(spec, &process); err != nil {
		return err
	}
	data, err = json.Marshal(process)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0600)
}
