package admission

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/rand"
	coreclient "k8s.io/client-go/kubernetes/typed/core/v1"
)

// applyDiskPodAnnotations makes a template's disk claim usable by the Pod
// webhook. The workload webhook owns creation and capacity validation.
func applyDiskPodAnnotations(pod *corev1.Pod) error {
	a := pod.Annotations
	if a == nil || strings.TrimSpace(a[AnnotationRootfsDiskSize]) == "" && strings.TrimSpace(a[AnnotationRootfsDiskStorage]) == "" && strings.TrimSpace(a[AnnotationRootfsDiskVolume]) == "" {
		return nil
	}
	claim := strings.TrimSpace(a[AnnotationRootfsDiskVolume])
	if claim == "" {
		return fmt.Errorf("%s is required on Pod templates", AnnotationRootfsDiskVolume)
	}
	if size, err := resource.ParseQuantity(strings.TrimSpace(a[AnnotationRootfsDiskSize])); err != nil || size.Sign() <= 0 {
		return fmt.Errorf("invalid %s", AnnotationRootfsDiskSize)
	}
	volumeName := claim
	for _, v := range pod.Spec.Volumes {
		if v.Name == volumeName {
			if v.PersistentVolumeClaim == nil || v.PersistentVolumeClaim.ClaimName != claim {
				return fmt.Errorf("volume %s conflicts with system disk", volumeName)
			}
			goto rootfs
		}
	}
	pod.Spec.Volumes = append(pod.Spec.Volumes, corev1.Volume{Name: volumeName, VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: claim}}})
rootfs:
	if strings.TrimSpace(a[AnnotationRootfsRwLayer]) != "" {
		var entries []RootfsRwLayerEntry
		if err := json.Unmarshal([]byte(a[AnnotationRootfsRwLayer]), &entries); err != nil {
			return fmt.Errorf("invalid %s: %w", AnnotationRootfsRwLayer, err)
		}
		for i := range entries {
			entries[i].VolumeName = volumeName
		}
		encoded, _ := json.Marshal(entries)
		a[AnnotationRootfsRwLayer] = string(encoded)
		return nil
	}
	entries := make([]RootfsRwLayerEntry, 0, len(pod.Spec.Containers))
	for _, c := range pod.Spec.Containers {
		if c.Name == SidecarContainerName {
			continue
		}
		entries = append(entries, RootfsRwLayerEntry{Name: c.Name, VolumeName: volumeName, Path: "rootfs/" + c.Name})
	}
	encoded, _ := json.Marshal(entries)
	a[AnnotationRootfsRwLayer] = string(encoded)
	return nil
}

// mutatePodWithDisk validates the complete Pod before provisioning its disk.
// Mutate remains a pure transformation for templates and unit callers.
func (m *Mutator) mutatePodWithDisk(ctx context.Context, pod *corev1.Pod, namespace string, dryRun bool) (*corev1.Pod, error) {
	copy := pod.DeepCopy()
	a := copy.Annotations
	if strings.TrimSpace(a[AnnotationRootfsDiskSize]) == "" && strings.TrimSpace(a[AnnotationRootfsDiskStorage]) == "" && strings.TrimSpace(a[AnnotationRootfsDiskVolume]) == "" {
		return m.Mutate(ctx, copy)
	}
	// 控制器模板已由 workload webhook 准备 PVC。子 Pod 重建不重新
	// 扩缩卷；否则外部扩容后，旧模板里的 size 会被误判为缩容。
	if metav1.GetControllerOf(copy) != nil && strings.TrimSpace(a[AnnotationRootfsDiskVolume]) != "" {
		return m.Mutate(ctx, copy)
	}
	if namespace == "" {
		namespace = copy.Namespace
	}
	if namespace == "" {
		return nil, fmt.Errorf("namespace is required for system disk")
	}
	if strings.TrimSpace(a[AnnotationRootfsDiskVolume]) == "" {
		if strings.TrimSpace(a[AnnotationRootfsDiskStorage]) == "" {
			return nil, fmt.Errorf("at least one of %s or %s is required", AnnotationRootfsDiskStorage, AnnotationRootfsDiskVolume)
		}
		a[AnnotationRootfsDiskVolume] = "disk-" + rand.String(10)
	}
	mutated, err := m.Mutate(ctx, copy)
	if err != nil {
		return nil, err
	}
	if m.pvcs == nil {
		return nil, fmt.Errorf("PVC client unavailable")
	}
	if _, err := prepareDiskClaim(ctx, m.pvcs.PersistentVolumeClaims(namespace), mutated.Annotations, dryRun); err != nil {
		return nil, err
	}
	return mutated, nil
}

// prepareDiskClaim validates or creates the claim before publishing its name in
// the workload template. Kubernetes handles supported PVC expansion natively.
func prepareDiskClaim(ctx context.Context, claims coreclient.PersistentVolumeClaimInterface, annotations map[string]string, dryRun bool) (string, error) {
	if claims == nil {
		return "", fmt.Errorf("PVC client unavailable")
	}
	size, err := resource.ParseQuantity(strings.TrimSpace(annotations[AnnotationRootfsDiskSize]))
	if err != nil || size.Sign() <= 0 {
		return "", fmt.Errorf("invalid %s", AnnotationRootfsDiskSize)
	}
	storage := strings.TrimSpace(annotations[AnnotationRootfsDiskStorage])
	name := strings.TrimSpace(annotations[AnnotationRootfsDiskVolume])
	if storage == "" && name == "" {
		return "", fmt.Errorf("at least one of %s or %s is required", AnnotationRootfsDiskStorage, AnnotationRootfsDiskVolume)
	}
	createOptions := metav1.CreateOptions{}
	updateOptions := metav1.UpdateOptions{}
	if dryRun {
		createOptions.DryRun = []string{metav1.DryRunAll}
		updateOptions.DryRun = []string{metav1.DryRunAll}
	}
	if name != "" {
		claim, err := claims.Get(ctx, name, metav1.GetOptions{})
		if err == nil {
			if storage != "" && (claim.Spec.StorageClassName == nil || *claim.Spec.StorageClassName != storage) {
				return "", fmt.Errorf("PVC %s uses a different storage class", name)
			}
			current := claim.Spec.Resources.Requests[corev1.ResourceStorage]
			if current.Cmp(size) > 0 {
				return "", fmt.Errorf("PVC %s cannot be shrunk", name)
			}
			if current.Cmp(size) < 0 {
				claim.Spec.Resources.Requests[corev1.ResourceStorage] = size
				if _, err := claims.Update(ctx, claim, updateOptions); err != nil {
					return "", fmt.Errorf("expand PVC %s: %w", name, err)
				}
			}
			annotations[AnnotationRootfsDiskSize] = current.String()
			if current.Cmp(size) < 0 {
				annotations[AnnotationRootfsDiskSize] = size.String()
			}
			return name, nil
		}
		if !errors.IsNotFound(err) {
			return "", err
		}
		if storage == "" {
			return "", fmt.Errorf("PVC %s does not exist; %s is required to create it", name, AnnotationRootfsDiskStorage)
		}
	}
	if name == "" {
		name = "disk-" + rand.String(10)
	}
	pvc := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: name}, Spec: corev1.PersistentVolumeClaimSpec{
		AccessModes:      []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
		StorageClassName: &storage,
		Resources:        corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: size}},
	}}
	created, err := claims.Create(ctx, pvc, createOptions)
	if err != nil {
		return "", err
	}
	annotations[AnnotationRootfsDiskVolume] = created.Name
	annotations[AnnotationRootfsDiskSize] = size.String()
	return created.Name, nil
}

func parseSpecialMounts(annotations map[string]string) ([]string, error) {
	raw := strings.TrimSpace(annotations[AnnotationRootfsSpecialMounts])
	if raw == "" {
		return nil, nil
	}
	var paths []string
	if err := json.Unmarshal([]byte(raw), &paths); err != nil {
		return nil, fmt.Errorf("invalid %s: %w", AnnotationRootfsSpecialMounts, err)
	}
	all := append([]string(nil), builtinSpecialPaths...)
	for _, p := range paths {
		cleaned, err := validateSpecialPath(p)
		if err != nil {
			return nil, err
		}
		for _, existing := range all {
			if pathsOverlap(cleaned, existing) {
				return nil, fmt.Errorf("special mount %q overlaps %q", p, existing)
			}
		}
		all = append(all, cleaned)
	}
	return paths, nil
}
