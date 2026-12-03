// sysrunc-oci-prep prepares an OCI bundle before an unmodified runtime reads it.
// A CRI shim or runtime wrapper can call it before invoking runc or crun.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	specs "github.com/opencontainers/runtime-spec/specs-go"
	"github.com/w7panel/sysrunc/fs/oci"
)

func main() {
	bundle := flag.String("bundle", "", "OCI bundle directory")
	hook := flag.String("hook", "", "absolute path to sysrunc-oci-hook")
	flag.Parse()
	if err := prepare(*bundle, *hook); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func prepare(bundle, hook string) error {
	if !filepath.IsAbs(bundle) || !filepath.IsAbs(hook) {
		return fmt.Errorf("bundle and hook paths must be absolute")
	}
	path := filepath.Join(bundle, "config.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var spec specs.Spec
	if err := json.Unmarshal(data, &spec); err != nil {
		return fmt.Errorf("decode OCI spec: %w", err)
	}
	if !oci.Enabled(&spec) {
		return nil
	}
	if spec.Hooks == nil {
		spec.Hooks = &specs.Hooks{}
	}
	installed := false
	for _, existing := range spec.Hooks.Prestart {
		if existing.Path == hook {
			if spec.Linux != nil && spec.Linux.Seccomp != nil && spec.Linux.Seccomp.ListenerPath == oci.ListenerPath {
				installed = true
				break
			}
			return fmt.Errorf("OCI hook already installed without FS listener")
		}
	}
	if !installed {
		if err := oci.AddSeccompTraps(&spec); err != nil {
			return err
		}
		spec.Hooks.Prestart = append(spec.Hooks.Prestart, specs.Hook{Path: hook, Args: []string{hook}})
	}
	oci.AllowFuseDevice(&spec)
	encoded, err := json.MarshalIndent(&spec, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	tmp, err := os.CreateTemp(bundle, ".sysrunc-config-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if err := tmp.Chmod(0o600); err != nil {
		return err
	}
	if _, err := tmp.Write(encoded); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
