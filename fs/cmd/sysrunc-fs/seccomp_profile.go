package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/w7panel/sysrunc/fs/internal/oci"
)

var kubeletRoots = []string{
	"/var/lib/kubelet",
	"/var/lib/rancher/k3s/agent/kubelet",
}

// writeSeccompProfiles installs the OCI profile below the kubelet seccomp
// root. LocalhostProfile refers to the same relative name on every node.
func writeSeccompProfiles(configuredRoot string) error {
	if configuredRoot != "" && !filepath.IsAbs(configuredRoot) {
		return fmt.Errorf("seccomp profile root must be an absolute path: %q", configuredRoot)
	}
	roots := []string{configuredRoot}
	if configuredRoot == "" {
		roots = nil
		for _, root := range kubeletRoots {
			if info, err := os.Stat(root); err == nil && info.IsDir() {
				roots = append(roots, root)
			}
		}
	}
	for _, root := range roots {
		if err := writeSeccompProfile(filepath.Join(root, "seccomp", oci.SeccompProfileName)); err != nil {
			return err
		}
	}
	return nil
}

func writeSeccompProfile(path string) error {
	data, err := json.MarshalIndent(oci.FSNotifyProfile(), "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("create seccomp profile directory %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".sysrunc-fs-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if err := tmp.Chmod(0644); err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("install seccomp profile %s: %w", path, err)
	}
	return nil
}
