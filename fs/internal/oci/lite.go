package oci

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	specs "github.com/opencontainers/runtime-spec/specs-go"
	"golang.org/x/sys/unix"
)

const (
	liteRootfsAnnotation        = "sysrunc.io/rootfs-rw-layer"
	liteContainerName           = "io.kubernetes.cri.container-name"
	liteSandboxUID              = "io.kubernetes.cri.sandbox-uid"
	liteSpecialAnnotation       = "sysrunc.io/persistent-special"
	liteSystemdCgroupAnnotation = "sysrunc.io/systemd-cgroup-prepared"
	liteKubeletPodsDir          = "/var/lib/kubelet/pods"
)

type liteRootfsEntry struct {
	Name, VolumeName, Path  string
	PersistentSpecialMounts bool     `json:"persistentSpecialMounts"`
	SpecialPath             []string `json:"specialPath"`
}
type liteSpecialConfig struct {
	ContainerName string   `json:"containerName"`
	VolumeName    string   `json:"volumeName"`
	LayerPath     string   `json:"layerPath"`
	ImageRoot     string   `json:"imageRoot"`
	PodUID        string   `json:"podUID"`
	Paths         []string `json:"paths"`
}

// PrepareLiteSpec applies the pre-runtime OCI changes required by rootfs/PVC
// and nested system containers. The bundle resolves relative OCI root paths.
func PrepareLiteSpec(spec *specs.Spec, bundle string) error {
	return prepareLiteSpecAt(spec, bundle, liteKubeletPodsDir)
}

func prepareLiteSpecAt(spec *specs.Spec, bundle, podsDir string) error {
	if err := PrepareSystemContainer(spec); err != nil {
		return err
	}
	// This internal handoff is generated from the validated rootfs entry.
	delete(spec.Annotations, liteSpecialAnnotation)
	if SystemContainerEnabled(spec) {
		ensureKmsgShim(spec)
	}
	if err := initLiteVolumesAt(spec, bundle, podsDir); err != nil {
		return err
	}
	if err := addLiteSpecialMounts(spec, bundle); err != nil {
		return err
	}
	return nil
}

func initLiteVolumesAt(spec *specs.Spec, bundle, podsDir string) error {
	if spec.Root == nil || spec.Root.Path == "" {
		return nil
	}
	name := spec.Annotations[liteContainerName]
	podUID := spec.Annotations[liteSandboxUID]
	if name == "" || podUID == "" {
		return nil
	}
	rootfs, err := resolveOCIRoot(spec.Root.Path, bundle)
	if err != nil {
		return fmt.Errorf("resolve container rootfs: %w", err)
	}
	for _, mount := range spec.Mounts {
		if mount.Type != "bind" || liteMountReadOnly(mount) {
			continue
		}
		source, ok := detectLitePVCSourceAt(mount.Source, podUID, name, podsDir)
		if !ok {
			continue
		}
		relative := strings.TrimPrefix(filepath.Clean(mount.Destination), string(filepath.Separator))
		if relative == "." || relative == "" {
			continue
		}
		imagePath, err := liteImageDir(rootfs, relative)
		if err != nil {
			return fmt.Errorf("validate image volume path %s: %w", mount.Destination, err)
		}
		info, err := os.Lstat(imagePath)
		if os.IsNotExist(err) || (err == nil && !info.IsDir()) {
			continue
		}
		if err != nil {
			return fmt.Errorf("inspect image volume path %s: %w", mount.Destination, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("image volume path %s is a symlink", mount.Destination)
		}
		if err := seedLitePVC(imagePath, source, spec.Linux); err != nil {
			return fmt.Errorf("initialize PVC mount %s: %w", mount.Destination, err)
		}
	}
	return nil
}

func liteMountReadOnly(mount specs.Mount) bool {
	for _, option := range mount.Options {
		if option == "ro" {
			return true
		}
	}
	return false
}

func detectLitePVCSourceAt(source, podUID, containerName, podsDir string) (string, bool) {
	cleanSource, err := filepath.Abs(source)
	if err != nil {
		return "", false
	}
	podRoot := filepath.Join(podsDir, podUID)
	volumeRoots := []string{
		filepath.Join(podRoot, "volumes", "kubernetes.io~csi"),
		// k3s local-path exposes dynamically provisioned PVCs through the
		// in-tree local-volume path. It has the same per-Pod, kubelet-owned
		// layout as CSI and is safe to initialize without an API client.
		filepath.Join(podRoot, "volumes", "kubernetes.io~local-volume"),
	}
	for _, directRoot := range volumeRoots {
		if rel, err := filepath.Rel(directRoot, cleanSource); err == nil {
			parts := strings.Split(rel, string(filepath.Separator))
			if len(parts) == 1 && parts[0] != "" {
				return cleanSource, true
			}
			if len(parts) == 2 && parts[0] != "" && parts[1] == "mount" {
				return cleanSource, true
			}
		}
	}
	subpathRoot := filepath.Join(podRoot, "volume-subpaths")
	if rel, err := filepath.Rel(subpathRoot, cleanSource); err == nil {
		parts := strings.Split(rel, string(filepath.Separator))
		if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
			return "", false
		}
		containerMatches := parts[1] == containerName || strings.HasPrefix(containerName, parts[1]+"-")
		volumeMatches := strings.HasPrefix(parts[0], "pvc-")
		if !volumeMatches {
			for _, directRoot := range volumeRoots {
				if _, err = os.Stat(filepath.Join(directRoot, parts[0], "mount")); err == nil {
					volumeMatches = true
					break
				}
				if _, err = os.Stat(filepath.Join(directRoot, parts[0])); err == nil {
					volumeMatches = true
					break
				}
			}
		}
		if containerMatches && volumeMatches {
			return cleanSource, true
		}
	}
	return "", false
}

func addLiteSpecialMounts(spec *specs.Spec, bundle string) error {
	raw, annotation := liteRootfsAnnotationValue(spec)
	if !liteRootfsEnabled(spec) {
		return nil
	}
	var entries []liteRootfsEntry
	if err := json.Unmarshal([]byte(raw), &entries); err != nil {
		return fmt.Errorf("decode %s: %w", annotation, err)
	}
	name := spec.Annotations[liteContainerName]
	for _, entry := range entries {
		if entry.Name != name || !entry.PersistentSpecialMounts {
			continue
		}
		if filepath.IsAbs(entry.Path) || entry.Path == ".." || strings.HasPrefix(entry.Path, "../") || strings.Contains("/"+entry.Path+"/", "/../") {
			return fmt.Errorf("invalid persistent special layer path %q", entry.Path)
		}
		if spec.Root == nil || spec.Root.Path == "" {
			return fmt.Errorf("persistent special mounts require an image rootfs")
		}
		imageRoot, err := resolveOCIRoot(spec.Root.Path, bundle)
		if err != nil {
			return err
		}

		paths := []string{"/var/lib/docker", "/var/lib/kubelet", "/var/lib/k0s", "/var/lib/rancher/k3s", "/var/lib/rancher/rke2", "/var/lib/buildkit", "/var/lib/containerd/io.containerd.snapshotter.v1.overlayfs"}
		paths = append(paths, entry.SpecialPath...)
		for _, dest := range paths {
			if !filepath.IsAbs(dest) || dest == "/" || strings.Contains("/"+strings.Trim(dest, "/")+"/", "/../") || strings.Contains("/"+strings.Trim(dest, "/")+"/", "/./") {
				return fmt.Errorf("invalid special mount path %q", dest)
			}
			if err := ensureLiteMountTarget(imageRoot, dest); err != nil {
				return fmt.Errorf("prepare special mount target %q: %w", dest, err)
			}
		}
		config := liteSpecialConfig{ContainerName: name, VolumeName: entry.VolumeName, LayerPath: entry.Path, ImageRoot: imageRoot, PodUID: spec.Annotations[liteSandboxUID], Paths: paths}
		encoded, err := json.Marshal(config)
		if err != nil {
			return err
		}
		spec.Annotations[liteSpecialAnnotation] = string(encoded)
		// FS installs these bind mounts after OCI rootfs setup. Drop mounts at
		// the same destinations so a stale private kubelet mount cannot remain.
		for _, dest := range paths {
			mounts := spec.Mounts[:0]
			for _, mount := range spec.Mounts {
				if filepath.Clean(mount.Destination) == filepath.Clean(dest) && liteMountReadOnly(mount) {
					return fmt.Errorf("persistent special mount cannot replace read-only mount %s", dest)
				}
				if filepath.Clean(mount.Destination) != filepath.Clean(dest) {
					mounts = append(mounts, mount)
				}
			}
			spec.Mounts = mounts
		}
	}
	return nil
}

// Read-only OCI roots cannot receive new directories after the runtime sets
// them up. Create the special mount targets beforehand without following
// symlinks in the image, so FS can attach the PVC mounts after create.
func ensureLiteMountTarget(root, destination string) error {
	if !filepath.IsAbs(destination) || destination == "/" || filepath.Clean(destination) != destination {
		return fmt.Errorf("invalid special destination %q", destination)
	}
	fd, err := unix.Open(root, unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(fd) }()
	for _, name := range strings.Split(strings.TrimPrefix(destination, "/"), "/") {
		if name == "" || name == "." || name == ".." {
			return fmt.Errorf("invalid special destination component %q", name)
		}
		if err := unix.Mkdirat(fd, name, 0755); err != nil && err != unix.EEXIST {
			return err
		}
		next, err := unix.Openat(fd, name, unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			return err
		}
		unix.Close(fd)
		fd = next
	}
	return nil
}

func liteRootfsAnnotationValue(spec *specs.Spec) (string, string) {
	return spec.Annotations[liteRootfsAnnotation], liteRootfsAnnotation
}

func liteRootfsEnabled(spec *specs.Spec) bool {
	raw, _ := liteRootfsAnnotationValue(spec)
	raw = strings.TrimSpace(raw)
	return raw != "" && raw != "false"
}

func RootfsEnabled(spec *specs.Spec) bool { return liteRootfsEnabled(spec) }

func SpecialMounts(spec *specs.Spec) string { return spec.Annotations[liteSpecialAnnotation] }

func resolveOCIRoot(root, bundle string) (string, error) {
	if !filepath.IsAbs(root) {
		root = filepath.Join(bundle, root)
	}
	return filepath.Abs(root)
}

// liteWritableCgroup lets the cgroup manager delegate the nested hierarchy.
// Some systemd images declare VOLUME /sys/fs/cgroup. CRI turns that image
// volume into an anonymous bind mount, which hides cgroup2 from PID 1.
func liteWritableCgroup(spec *specs.Spec) {
	for i := range spec.Mounts {
		m := &spec.Mounts[i]
		if filepath.Clean(m.Destination) != "/sys/fs/cgroup" {
			continue
		}
		if m.Type == "bind" && !liteMountReadOnly(*m) && liteCRIAnonymousVolume(m.Source) {
			*m = specs.Mount{
				Destination: "/sys/fs/cgroup", Source: "cgroup", Type: "cgroup",
				Options: []string{"nosuid", "noexec", "nodev", "relatime", "rw"},
			}
		}
	}
}

// PrepareSystemdCgroup delegates the runtime-provided cgroup mount for system
// containers, and restores anonymous image cgroup volumes for systemd.
// Explicit Pod bind mounts remain untouched.
func PrepareSystemdCgroup(spec *specs.Spec) bool {
	if !SystemContainerEnabled(spec) || ValidateSystemContainer(spec) != nil {
		return false
	}
	for i, mount := range spec.Mounts {
		if filepath.Clean(mount.Destination) == "/sys/fs/cgroup" && (mount.Type == "cgroup" || mount.Type == "cgroup2") {
			spec.Mounts[i].Options = append(removeSystemPaths(mount.Options, "ro", "rw"), "rw")
			spec.Annotations[liteSystemdCgroupAnnotation] = "true"
			return true
		}
		if startsSystemd(spec.Process.Args) && filepath.Clean(mount.Destination) == "/sys/fs/cgroup" && mount.Type == "bind" && !liteMountReadOnly(mount) && liteCRIAnonymousVolume(mount.Source) {
			liteWritableCgroup(spec)
			if spec.Annotations == nil {
				spec.Annotations = map[string]string{}
			}
			spec.Annotations[liteSystemdCgroupAnnotation] = "true"
			return true
		}
	}
	return SystemContainerEnabled(spec) && spec.Annotations[liteSystemdCgroupAnnotation] == "true"
}

func startsSystemd(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch filepath.Clean(args[0]) {
	case "/sbin/init", "/lib/systemd/systemd", "/usr/lib/systemd/systemd":
		return true
	case "/bin/sh":
		// Oowy images configure cloud-init in a shell before execing init.
		if len(args) == 3 && (args[1] == "-ec" || args[1] == "-ce") {
			return strings.HasSuffix(strings.TrimSpace(args[2]), "exec /sbin/init")
		}
	}
	return false
}

func SystemdCgroupPrepared(spec *specs.Spec) bool {
	return SystemContainerEnabled(spec) && spec.Annotations[liteSystemdCgroupAnnotation] == "true"
}

// PrepareSystemdSecurity prepares explicit system-container device shims.
// Process permissions and Linux security restrictions remain unchanged.
func PrepareSystemdSecurity(spec *specs.Spec, bundle string) error {
	if err := ValidateSystemContainer(spec); err != nil {
		return err
	}
	if !SystemContainerEnabled(spec) {
		return nil
	}
	ensureKmsgShim(spec)
	if err := prepareJournaldKmsgConfig(spec, bundle); err != nil {
		return err
	}
	return nil
}

func liteCRIAnonymousVolume(source string) bool {
	parts := strings.Split(filepath.Clean(source), string(filepath.Separator))
	n := len(parts)
	return filepath.IsAbs(source) && n >= 5 &&
		parts[n-5] == "io.containerd.grpc.v1.cri" &&
		parts[n-4] == "containers" && parts[n-3] != "" &&
		parts[n-2] == "volumes" && parts[n-1] != ""
}

func dirEmpty(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	for {
		names, err := f.Readdirnames(32)
		if err == io.EOF {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		for _, n := range names {
			if n != "lost+found" {
				return false, nil
			}
		}
	}
}
