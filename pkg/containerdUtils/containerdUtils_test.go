package containerdUtils

import (
	"os"
	"testing"
)

func TestParseSandboxImage_returnsConfiguredImage_whenGrpcCRIConfigSetsSandboxImage(t *testing.T) {
	// Given
	configPath := writeContainerdConfig(t, `
version = 2

[plugins]
  [plugins."io.containerd.grpc.v1.cri"]
    sandbox_image = "registry.example/pause:9.9"
`)

	// When
	image, err := parseSandboxImage(configPath)

	// Then
	if err != nil {
		t.Fatalf("Expected no error, got: %v", err)
	}
	if image != "registry.example/pause:9.9" {
		t.Fatalf("Expected sandbox image: %s, got: %s", "registry.example/pause:9.9", image)
	}
}

func TestParseSandboxImage_returnsConfiguredImage_whenK3sCRIImagesConfigSetsSandboxImage(t *testing.T) {
	// Given
	configPath := writeContainerdConfig(t, `
version = 3

[plugins]
  [plugins."io.containerd.cri.v1.images"]
    sandbox_image = "registry.example/k3s-pause:9.9"
`)

	// When
	image, err := parseSandboxImage(configPath)

	// Then
	if err != nil {
		t.Fatalf("Expected no error, got: %v", err)
	}
	if image != "registry.example/k3s-pause:9.9" {
		t.Fatalf("Expected sandbox image: %s, got: %s", "registry.example/k3s-pause:9.9", image)
	}
}

func TestParseSandboxImage_returnsDefaultImage_whenConfigOmitsSandboxImage(t *testing.T) {
	// Given
	configPath := writeContainerdConfig(t, `
version = 3

[plugins]
  [plugins."io.containerd.snapshotter.v1.overlayfs"]
    root_path = "/var/lib/containerd/snapshotter"
`)

	// When
	image, err := parseSandboxImage(configPath)

	// Then
	if err != nil {
		t.Fatalf("Expected no error, got: %v", err)
	}
	if image != defaultSandboxImage {
		t.Fatalf("Expected sandbox image: %s, got: %s", defaultSandboxImage, image)
	}
}

func TestGetSandboxImageFromDir_returnsConfiguredImage(t *testing.T) {
	// Given
	configDir := writeContainerdConfigDir(t, `
version = 3

[plugins]
  [plugins."io.containerd.cri.v1.images"]
    sandbox_image = "registry.example/k3s-pause:9.9"
`)

	// When
	image, err := GetSandboxImageFromDir(configDir)

	// Then
	if err != nil {
		t.Fatalf("Expected no error, got: %v", err)
	}
	if image != "registry.example/k3s-pause:9.9" {
		t.Fatalf("Expected sandbox image: %s, got: %s", "registry.example/k3s-pause:9.9", image)
	}
}

func TestGetSandboxImageFromDir_returnsPinnedSandboxImage(t *testing.T) {
	// Given
	configDir := writeContainerdConfigDir(t, `
version = 3

[plugins]
  [plugins."io.containerd.cri.v1.images".pinned_images]
    sandbox = "registry.example/pinned-pause:3.10"
`)

	// When
	image, err := GetSandboxImageFromDir(configDir)

	// Then
	if err != nil {
		t.Fatalf("Expected no error, got: %v", err)
	}
	if image != "registry.example/pinned-pause:3.10" {
		t.Fatalf("Expected sandbox image: %s, got: %s", "registry.example/pinned-pause:3.10", image)
	}
}

func withConfigPath(t *testing.T, paths []string) {
	t.Helper()
	original := configPath
	configPath = paths
	t.Cleanup(func() { configPath = original })
}

func writeContainerdConfig(t *testing.T, configContent string) string {
	t.Helper()
	tmpFile, err := os.CreateTemp("", "config-*.toml")
	if err != nil {
		t.Fatalf("Failed to create temp file: %v", err)
	}
	t.Cleanup(func() { os.Remove(tmpFile.Name()) })
	if _, err = tmpFile.WriteString(configContent); err != nil {
		t.Fatalf("Failed to write to temp file: %v", err)
	}
	if err = tmpFile.Close(); err != nil {
		t.Fatalf("Failed to close temp file: %v", err)
	}
	return tmpFile.Name()
}

func writeContainerdConfigDir(t *testing.T, configContent string) string {
	t.Helper()
	tmpDir, err := os.MkdirTemp("", "containerd-config-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(tmpDir) })
	if err = os.WriteFile(tmpDir+"/config.toml", []byte(configContent), 0600); err != nil {
		t.Fatalf("Failed to write config.toml: %v", err)
	}
	return tmpDir
}
