package admission

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	fsPolicy "github.com/w7panel/sysrunc/libs/fsPolicy"

	corev1 "k8s.io/api/core/v1"
	coreclient "k8s.io/client-go/kubernetes/typed/core/v1"
)

const (
	AnnotationRootfsRwLayer       = "sysrunc.io/rootfs-rw-layer"
	AnnotationRootfsDiskSize      = "sysrunc.io/rootfs-disk-size"
	AnnotationRootfsDiskStorage   = "sysrunc.io/rootfs-disk-storage"
	AnnotationRootfsDiskVolume    = "sysrunc.io/rootfs-disk-volume"
	AnnotationRootfsSpecialMounts = "sysrunc.io/rootfs-specialmounts"
	AnnotationFS                  = "sysrunc.io/fs"
	AnnotationSeccompProfile      = "sysrunc.io/seccomp-profile"
	AnnotationTicker              = "sysrunc.io/ticker"
	AnnotationDefaultContainer    = "kubectl.kubernetes.io/default-container"
	RuntimeClassSysrunc           = "sysrunc"
	RuntimeClassSysruncCrun       = "sysrunc-crun"
	FSProfileName                 = fsPolicy.ProfileName
)

type Config struct {
	SandboxImage                    string
	PVCs                            coreclient.PersistentVolumeClaimsGetter
	DefaultRuncAdapter              bool
	DefaultRuncRootfs               bool
	AdditionalRuntimeClasses        []string
	AdditionalSeccompRuntimeClasses []string
}

type Mutator struct {
	sandboxImage       string
	pvcs               coreclient.PersistentVolumeClaimsGetter
	defaultRuncAdapter bool
	defaultRuncRootfs  bool
	managedRuntimes    map[string]struct{}
	seccompRuntimes    map[string]struct{}
}

type RootfsRwLayerEntry struct {
	Name                    string   `json:"name"`
	VolumeName              string   `json:"volumeName"`
	Path                    string   `json:"path"`
	PersistentSpecialMounts bool     `json:"persistentSpecialMounts,omitempty"`
	SpecialPath             []string `json:"specialPath,omitempty"`
}

func NewMutator(config Config) *Mutator {
	managedRuntimes := map[string]struct{}{
		RuntimeClassSysrunc:     {},
		RuntimeClassSysruncCrun: {},
	}
	seccompRuntimes := map[string]struct{}{
		RuntimeClassSysrunc:     {},
		RuntimeClassSysruncCrun: {},
	}
	for _, name := range config.AdditionalRuntimeClasses {
		if name = strings.TrimSpace(name); name != "" {
			managedRuntimes[name] = struct{}{}
		}
	}
	for _, name := range config.AdditionalSeccompRuntimeClasses {
		if name = strings.TrimSpace(name); name != "" {
			if _, managed := managedRuntimes[name]; managed {
				seccompRuntimes[name] = struct{}{}
			}
		}
	}
	return &Mutator{sandboxImage: config.SandboxImage, pvcs: config.PVCs, defaultRuncAdapter: config.DefaultRuncAdapter, defaultRuncRootfs: config.DefaultRuncRootfs, managedRuntimes: managedRuntimes, seccompRuntimes: seccompRuntimes}
}

func (m *Mutator) Mutate(ctx context.Context, pod *corev1.Pod) (*corev1.Pod, error) {
	mutated := pod.DeepCopy()
	_, enabled, err := m.mutatePod(ctx, mutated)
	if err != nil || !enabled {
		return mutated, err
	}
	return mutated, nil
}

func (m *Mutator) mutatePod(ctx context.Context, pod *corev1.Pod) ([]RootfsRwLayerEntry, bool, error) {
	spec := &pod.Spec
	if err := applyDiskPodAnnotations(pod); err != nil {
		return nil, false, err
	}
	rootfs := strings.TrimSpace(pod.Annotations[AnnotationRootfsRwLayer])
	if strings.TrimSpace(pod.Annotations[AnnotationRootfsSpecialMounts]) != "" && (rootfs == "" || rootfs == "false") {
		return nil, false, fmt.Errorf("%s requires an enabled %s", AnnotationRootfsSpecialMounts, AnnotationRootfsRwLayer)
	}
	if rootfs != "" && rootfs != "false" {
		if spec.RuntimeClassName != nil && !m.isManagedRuntime(*spec.RuntimeClassName) {
			return nil, false, fmt.Errorf("rootfs rw-layer annotation requires the sysrunc or default runtime")
		}
		if spec.RuntimeClassName == nil && !m.defaultRuncRootfs {
			return nil, false, fmt.Errorf("rootfs rw-layer annotation requires the default runc snapshotter")
		}
	}
	if spec.RuntimeClassName != nil && !m.isManagedRuntime(*spec.RuntimeClassName) && hasManagedAnnotations(pod.Annotations) {
		return nil, false, fmt.Errorf("Sysrunc annotations require the sysrunc or default runtime")
	}
	if !m.isManagedPod(pod) {
		return nil, false, nil
	}
	if spec.RuntimeClassName == nil && !m.defaultRuncAdapter {
		return nil, false, fmt.Errorf("Sysrunc annotations without a RuntimeClass require the default runc OCI adapter")
	}
	fs := false
	if raw, ok := pod.Annotations[AnnotationFS]; ok {
		if raw != "true" && raw != "false" {
			return nil, false, fmt.Errorf("%s must be true or false", AnnotationFS)
		}
		fs = raw == "true"
	}
	if raw, ok := pod.Annotations[AnnotationTicker]; ok {
		if raw != "true" && raw != "false" {
			return nil, false, fmt.Errorf("%s must be true or false", AnnotationTicker)
		}
		if raw == "true" && !fs {
			return nil, false, fmt.Errorf("%s requires %s=true", AnnotationTicker, AnnotationFS)
		}
	}
	useSeccompProfile := false
	if raw, ok := pod.Annotations[AnnotationSeccompProfile]; ok {
		if raw != "true" && raw != "false" {
			return nil, false, fmt.Errorf("%s must be true or false", AnnotationSeccompProfile)
		}
		if raw == "true" {
			if !fs {
				return nil, false, fmt.Errorf("%s requires %s=true", AnnotationSeccompProfile, AnnotationFS)
			}
			if spec.RuntimeClassName != nil && !m.isSeccompRuntime(*spec.RuntimeClassName) {
				return nil, false, fmt.Errorf("%s requires a RuntimeClass with verified seccomp support", AnnotationSeccompProfile)
			}
			useSeccompProfile = true
		}
	}
	entries, enabled, err := parseRootfsAnnotation(pod.Annotations, spec)
	if err != nil {
		return nil, false, err
	}
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	if enabled {
		if _, err := parseSpecialMounts(pod.Annotations); err != nil {
			return nil, false, err
		}
		if pod.Annotations[AnnotationDefaultContainer] == "" {
			for _, container := range spec.Containers {
				if container.Name != SidecarContainerName {
					pod.Annotations[AnnotationDefaultContainer] = container.Name
					break
				}
			}
		}
		if err := ensureSidecar(spec, entries, m.sandboxImage); err != nil {
			return nil, false, err
		}
	}
	if useSeccompProfile {
		if err := injectFSProfile(spec, enabled); err != nil {
			return nil, false, err
		}
	}
	return entries, true, nil
}

func (m *Mutator) isManagedRuntime(name string) bool {
	_, ok := m.managedRuntimes[name]
	return ok
}

func (m *Mutator) isSeccompRuntime(name string) bool {
	_, ok := m.seccompRuntimes[name]
	return ok
}

func (m *Mutator) isManagedPod(pod *corev1.Pod) bool {
	if pod.Spec.RuntimeClassName != nil {
		return m.isManagedRuntime(*pod.Spec.RuntimeClassName)
	}
	return hasManagedAnnotations(pod.Annotations)
}

func hasManagedAnnotations(annotations map[string]string) bool {
	for _, key := range []string{AnnotationRootfsRwLayer, AnnotationRootfsSpecialMounts, AnnotationRootfsDiskSize, AnnotationRootfsDiskStorage, AnnotationRootfsDiskVolume, AnnotationFS, AnnotationSeccompProfile, AnnotationTicker} {
		if _, present := annotations[key]; present {
			return true
		}
	}
	return false
}

func parseRootfsAnnotation(annotations map[string]string, spec *corev1.PodSpec) ([]RootfsRwLayerEntry, bool, error) {
	raw, configured := annotations[AnnotationRootfsRwLayer]
	if !configured {
		return nil, false, nil
	}
	if strings.TrimSpace(raw) == "" || strings.TrimSpace(raw) == "false" {
		return nil, false, nil
	}
	var entries []RootfsRwLayerEntry
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&entries); err != nil {
		return nil, false, fmt.Errorf("invalid %s annotation: %w", AnnotationRootfsRwLayer, err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return nil, false, fmt.Errorf("invalid %s annotation: trailing JSON data", AnnotationRootfsRwLayer)
	}
	if len(entries) == 0 {
		return nil, false, fmt.Errorf("%s annotation must not be empty", AnnotationRootfsRwLayer)
	}
	seen := map[string]struct{}{}
	for _, entry := range entries {
		if entry.Name == "" {
			return nil, false, fmt.Errorf("rootfs rw-layer entry name is required")
		}
		if _, exists := seen[entry.Name]; exists {
			return nil, false, fmt.Errorf("container %s configured more than once", entry.Name)
		}
		seen[entry.Name] = struct{}{}
		if err := validateEntry(spec, entry); err != nil {
			return nil, false, err
		}
	}
	return entries, true, nil
}

func validateEntry(spec *corev1.PodSpec, entry RootfsRwLayerEntry) error {
	if entry.VolumeName == "" {
		return fmt.Errorf("container %s volumeName is required", entry.Name)
	}
	if entry.Name == SidecarContainerName {
		return fmt.Errorf("container name %s is reserved for the rootfs sidecar", SidecarContainerName)
	}
	if _, found := findContainer(spec, entry.Name); !found {
		return fmt.Errorf("container %s not found in pod spec", entry.Name)
	}
	if _, claimName, found := findPVCVolume(spec, entry.VolumeName); !found {
		return fmt.Errorf("volume %s must be a persistentVolumeClaim volume", entry.VolumeName)
	} else if claimName == "" {
		return fmt.Errorf("volume %s pvc claim name is empty", entry.VolumeName)
	}
	if err := validateRelativePath(entry.Path); err != nil {
		return fmt.Errorf("container %s path invalid: %w", entry.Name, err)
	}
	if len(entry.SpecialPath) > 0 && !entry.PersistentSpecialMounts {
		return fmt.Errorf("container %s specialPath requires persistentSpecialMounts", entry.Name)
	}
	paths := append([]string(nil), builtinSpecialPaths...)
	for _, path := range entry.SpecialPath {
		cleaned, err := validateSpecialPath(path)
		if err != nil {
			return fmt.Errorf("container %s specialPath %q invalid: %w", entry.Name, path, err)
		}
		for _, existing := range paths {
			if pathsOverlap(cleaned, existing) {
				return fmt.Errorf("container %s specialPath %q overlaps %q", entry.Name, path, existing)
			}
		}
		paths = append(paths, cleaned)
	}
	return nil
}

var builtinSpecialPaths = []string{
	"/var/lib/docker",
	"/var/lib/kubelet",
	"/var/lib/k0s",
	"/var/lib/rancher/k3s",
	"/var/lib/rancher/rke2",
	"/var/lib/buildkit",
	"/var/lib/containerd/io.containerd.snapshotter.v1.overlayfs",
}

func validateSpecialPath(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("path must be absolute")
	}
	cleaned := filepath.Clean(path)
	if cleaned == string(filepath.Separator) {
		return "", fmt.Errorf("path must not be root")
	}
	return cleaned, nil
}

func pathsOverlap(left, right string) bool {
	return left == right || strings.HasPrefix(left, right+string(filepath.Separator)) || strings.HasPrefix(right, left+string(filepath.Separator))
}

func findContainer(spec *corev1.PodSpec, name string) (int, bool) {
	for index, container := range spec.Containers {
		if container.Name == name {
			return index, true
		}
	}
	return 0, false
}

func findPVCVolume(spec *corev1.PodSpec, volumeName string) (int, string, bool) {
	for index, volume := range spec.Volumes {
		if volume.Name == volumeName && volume.PersistentVolumeClaim != nil {
			return index, volume.PersistentVolumeClaim.ClaimName, true
		}
	}
	return 0, "", false
}

func validateRelativePath(path string) error {
	if path == "" {
		return nil
	}
	if filepath.IsAbs(path) {
		return fmt.Errorf("path must be relative")
	}
	cleaned := filepath.Clean(path)
	if cleaned == "." {
		return nil
	}
	if cleaned == ".." || len(cleaned) >= 3 && cleaned[:3] == "../" {
		return fmt.Errorf("path must not escape volume root")
	}
	return nil
}
