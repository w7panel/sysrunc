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
	poststartMount := flag.Bool("poststart-mount", true, "install the fallback OCI poststart mount hook")
	flag.Parse()
	if err := prepareWithMountMode(*bundle, *hook, *poststartMount); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func prepare(bundle, hook string) error {
	return prepareWithFuse(bundle, hook, "/dev/fuse")
}

func prepareWithFuse(bundle, hook, fuseSource string) error {
	return prepareWithFuseAndMountMode(bundle, hook, fuseSource, true)
}

func prepareWithMountMode(bundle, hook string, poststartMount bool) error {
	return prepareWithFuseAndMountMode(bundle, hook, "/dev/fuse", poststartMount)
}

func prepareWithFuseAndMountMode(bundle, hook, fuseSource string, poststartMount bool) error {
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
	fsEnabled := oci.Enabled(&spec)
	rootfsEnabled := oci.RootfsEnabled(&spec)
	if !fsEnabled && !rootfsEnabled && spec.Annotations["sysrunc.io/nested-system-container"] != "true" {
		return nil
	}
	if rootfsEnabled && !fsEnabled {
		if err := oci.PrepareRootfsDevice(&spec, fuseSource); err != nil {
			return err
		}
	}
	if rootfsEnabled || spec.Annotations["sysrunc.io/nested-system-container"] == "true" {
		if err := oci.PrepareLiteSpec(&spec, bundle); err != nil {
			return err
		}
	}
	needsHook := fsEnabled || oci.SpecialMounts(&spec) != ""
	if !needsHook {
		return writeSpec(bundle, path, &spec)
	}
	if spec.Hooks == nil {
		spec.Hooks = &specs.Hooks{}
	}
	installed := false
	for _, existing := range spec.Hooks.Prestart {
		if existing.Path == hook {
			if fsEnabled {
				if spec.Linux == nil || spec.Linux.Seccomp == nil || spec.Linux.Seccomp.ListenerPath != oci.ListenerPath {
					return fmt.Errorf("OCI hook already installed without FS listener")
				}
			} else if spec.Linux != nil && spec.Linux.Seccomp != nil && spec.Linux.Seccomp.ListenerPath == oci.ListenerPath {
				return fmt.Errorf("rootfs-only OCI hook has an FS listener")
			}
			installed = true
			break
		}
	}
	if !installed {
		if fsEnabled {
			if err := oci.AddSeccompTraps(&spec); err != nil {
				return err
			}
		}
		spec.Hooks.Prestart = append(spec.Hooks.Prestart, specs.Hook{Path: hook, Args: []string{hook}})
	}
	mountInstalled := false
	for _, existing := range spec.Hooks.Poststart {
		if existing.Path == hook && len(existing.Args) == 2 && existing.Args[1] == "--mount" {
			mountInstalled = true
			break
		}
	}
	if !mountInstalled && poststartMount {
		spec.Hooks.Poststart = append(spec.Hooks.Poststart, specs.Hook{Path: hook, Args: []string{hook, "--mount"}})
	}
	if mountInstalled && !poststartMount {
		return fmt.Errorf("bundle already has a poststart FS mount hook")
	}
	if fsEnabled {
		oci.AllowFuseDevice(&spec)
	}
	return writeSpec(bundle, path, &spec)
}

func writeSpec(bundle, path string, spec *specs.Spec) error {
	encoded, err := json.MarshalIndent(spec, "", "  ")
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
