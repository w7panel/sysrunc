package admission

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestWorkloadCreatesDiskAndInjectsTemplate(t *testing.T) {
	client := fake.NewSimpleClientset()
	m := NewMutator(Config{PVCs: client.CoreV1()})
	d := appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "default", Annotations: map[string]string{
		AnnotationRootfsDiskSize: "1Gi", AnnotationRootfsDiskStorage: "local-path",
	}}}
	d.Spec.Template.Spec.Containers = []corev1.Container{{Name: "nginx", Image: "nginx"}}
	runtime := RuntimeClassSysrunc
	if d.Spec.Template.Spec.RuntimeClassName == nil {
		d.Spec.Template.Spec.RuntimeClassName = &runtime
	}
	raw, err := json.Marshal(d)
	require.NoError(t, err)
	patch, err := m.MutateWorkload(context.Background(), raw, "deployments", "default", false)
	require.NoError(t, err)
	var operations []jsonPatch
	require.NoError(t, json.Unmarshal(patch, &operations))
	require.Len(t, operations, 2)
	claims, err := client.CoreV1().PersistentVolumeClaims("default").List(context.Background(), metav1.ListOptions{})
	require.NoError(t, err)
	require.Len(t, claims.Items, 1)
	require.Contains(t, claims.Items[0].Name, "disk-")
	template, ok := operations[0].Value.(map[string]any)
	require.True(t, ok)
	require.Equal(t, RuntimeClassSysrunc, template["spec"].(map[string]any)["runtimeClassName"])
	annotations := template["metadata"].(map[string]any)["annotations"].(map[string]any)
	require.Equal(t, claims.Items[0].Name, annotations[AnnotationRootfsDiskVolume])
	require.Contains(t, annotations[AnnotationRootfsRwLayer], "rootfs/nginx")
}

func TestWorkloadRejectsIncompleteDiskBeforeCreatingPVC(t *testing.T) {
	client := fake.NewSimpleClientset()
	m := NewMutator(Config{PVCs: client.CoreV1()})
	d := appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "default", Annotations: map[string]string{AnnotationRootfsDiskSize: "1Gi"}}}
	raw, err := json.Marshal(d)
	require.NoError(t, err)
	_, err = m.MutateWorkload(context.Background(), raw, "deployments", "default", false)
	require.ErrorContains(t, err, "at least one of sysrunc.io/rootfs-disk-storage or sysrunc.io/rootfs-disk-volume is required")
	require.Empty(t, client.Actions())
}

func TestWorkloadKeepsCrunAdapterRuntimeForDisk(t *testing.T) {
	client := fake.NewSimpleClientset()
	m := NewMutator(Config{PVCs: client.CoreV1()})
	runtimeClass := RuntimeClassSysruncCrun
	d := appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "web-crun", Namespace: "default", Annotations: map[string]string{
		AnnotationRootfsDiskSize: "1Gi", AnnotationRootfsDiskStorage: "local-path",
	}}}
	d.Spec.Template.Spec.RuntimeClassName = &runtimeClass
	d.Spec.Template.Spec.Containers = []corev1.Container{{Name: "nginx", Image: "nginx"}}
	runtime := RuntimeClassSysrunc
	if d.Spec.Template.Spec.RuntimeClassName == nil {
		d.Spec.Template.Spec.RuntimeClassName = &runtime
	}
	raw, err := json.Marshal(d)
	require.NoError(t, err)

	patch, err := m.MutateWorkload(context.Background(), raw, "deployments", "default", false)

	require.NoError(t, err)
	var operations []jsonPatch
	require.NoError(t, json.Unmarshal(patch, &operations))
	require.Equal(t, runtimeClass, operations[0].Value.(map[string]any)["spec"].(map[string]any)["runtimeClassName"])
}

func TestWorkloadRejectsShrink(t *testing.T) {
	storage := "local-path"
	client := fake.NewSimpleClientset(&corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: "disk-fixed", Namespace: "default"}, Spec: corev1.PersistentVolumeClaimSpec{StorageClassName: &storage, Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("2Gi")}}}})
	m := NewMutator(Config{PVCs: client.CoreV1()})
	d := appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "default", Annotations: map[string]string{AnnotationRootfsDiskSize: "1Gi", AnnotationRootfsDiskStorage: storage, AnnotationRootfsDiskVolume: "disk-fixed"}}}
	runtime := RuntimeClassSysrunc
	if d.Spec.Template.Spec.RuntimeClassName == nil {
		d.Spec.Template.Spec.RuntimeClassName = &runtime
	}
	raw, err := json.Marshal(d)
	require.NoError(t, err)
	_, err = m.MutateWorkload(context.Background(), raw, "deployments", "default", false)
	require.ErrorContains(t, err, "cannot be shrunk")
}

func TestWorkloadExpandsDiskWhenTopLevelSizeChanges(t *testing.T) {
	storage := "local-path"
	client := fake.NewSimpleClientset(&corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: "disk-fixed", Namespace: "default"}, Spec: corev1.PersistentVolumeClaimSpec{StorageClassName: &storage, Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("1Gi")}}}})
	m := NewMutator(Config{PVCs: client.CoreV1()})
	d := appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "default", Annotations: map[string]string{
		AnnotationRootfsDiskSize: "2Gi", AnnotationRootfsDiskStorage: storage, AnnotationRootfsDiskVolume: "disk-fixed",
	}}}
	d.Spec.Template.Annotations = map[string]string{
		AnnotationRootfsDiskSize: "1Gi", AnnotationRootfsDiskStorage: storage, AnnotationRootfsDiskVolume: "disk-fixed",
	}
	d.Spec.Template.Spec.Containers = []corev1.Container{{Name: "nginx", Image: "nginx"}}
	runtime := RuntimeClassSysrunc
	if d.Spec.Template.Spec.RuntimeClassName == nil {
		d.Spec.Template.Spec.RuntimeClassName = &runtime
	}
	raw, err := json.Marshal(d)
	require.NoError(t, err)
	patch, err := m.MutateWorkload(context.Background(), raw, "deployments", "default", false)
	require.NoError(t, err)
	claim, err := client.CoreV1().PersistentVolumeClaims("default").Get(context.Background(), "disk-fixed", metav1.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, resource.MustParse("2Gi"), claim.Spec.Resources.Requests[corev1.ResourceStorage])
	var operations []jsonPatch
	require.NoError(t, json.Unmarshal(patch, &operations))
	template := operations[0].Value.(map[string]any)
	annotations := template["metadata"].(map[string]any)["annotations"].(map[string]any)
	require.Equal(t, "2Gi", annotations[AnnotationRootfsDiskSize])
}

func TestWorkloadAllowsFSWithoutRuntime(t *testing.T) {
	client := fake.NewSimpleClientset()
	m := NewMutator(Config{PVCs: client.CoreV1()})
	d := appsv1.Deployment{}
	d.Spec.Template.Annotations = map[string]string{AnnotationFS: "true"}
	d.Spec.Template.Spec.HostUsers = new(bool)
	raw, err := json.Marshal(d)
	require.NoError(t, err)
	patch, err := m.MutateWorkload(context.Background(), raw, "deployments", "default", false)
	require.NoError(t, err)
	require.Equal(t, "[]", string(patch))
	require.Empty(t, client.Actions())
}

func TestDiskClaimStorageOrVolume(t *testing.T) {
	storage := "local-path"
	for _, tc := range []struct {
		name, size, storage, volume, wantErr string
		exists                               bool
		class                                *string
	}{
		{name: "existing volume without storage", size: "1Gi", volume: "existing", exists: true, class: &storage},
		{name: "classless existing volume", size: "1Gi", volume: "existing", exists: true},
		{name: "expand without storage", size: "2Gi", volume: "existing", exists: true, class: &storage},
		{name: "reject shrink without storage", size: "512Mi", volume: "existing", exists: true, wantErr: "cannot be shrunk"},
		{name: "missing volume without storage", size: "1Gi", volume: "missing", wantErr: "does not exist"},
		{name: "whitespace is absent", size: "1Gi", volume: " ", storage: " ", wantErr: "at least one"},
		{name: "both matching", size: "1Gi", volume: "existing", storage: storage, exists: true, class: &storage},
		{name: "both conflicting", size: "1Gi", volume: "existing", storage: "other", exists: true, class: &storage, wantErr: "different storage class"},
		{name: "create named volume with storage", size: "1Gi", volume: "new", storage: storage},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := fake.NewSimpleClientset()
			claims := client.CoreV1().PersistentVolumeClaims("default")
			if tc.exists {
				_, err := claims.Create(context.Background(), &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: tc.volume}, Spec: corev1.PersistentVolumeClaimSpec{StorageClassName: tc.class, Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("1Gi")}}}}, metav1.CreateOptions{})
				require.NoError(t, err)
			}
			client.ClearActions()
			annotations := map[string]string{AnnotationRootfsDiskSize: tc.size, AnnotationRootfsDiskStorage: tc.storage, AnnotationRootfsDiskVolume: tc.volume}
			name, err := prepareDiskClaim(context.Background(), claims, annotations, false)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				for _, action := range client.Actions() {
					require.NotContains(t, []string{"create", "update"}, action.GetVerb())
				}
				return
			}
			require.NoError(t, err)
			creates, updates := 0, 0
			for _, action := range client.Actions() {
				if action.GetVerb() == "create" {
					creates++
				}
				if action.GetVerb() == "update" {
					updates++
				}
			}
			if tc.exists {
				require.Zero(t, creates, "已有 PVC 不得重复创建")
			} else {
				require.Equal(t, 1, creates)
			}
			if tc.name == "expand without storage" {
				require.Equal(t, 1, updates)
			} else {
				require.Zero(t, updates)
			}
			claim, err := claims.Get(context.Background(), name, metav1.GetOptions{})
			require.NoError(t, err)
			quantity := claim.Spec.Resources.Requests[corev1.ResourceStorage]
			require.Zero(t, quantity.Cmp(resource.MustParse(tc.size)))
		})
	}
}

func TestWorkloadDiskVolumeWithoutStorageReachesPod(t *testing.T) {
	client := fake.NewSimpleClientset(&corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: "disk-fixed", Namespace: "default"}, Spec: corev1.PersistentVolumeClaimSpec{Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("1Gi")}}}})
	m := NewMutator(Config{PVCs: client.CoreV1()})
	d := appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "default", Annotations: map[string]string{AnnotationRootfsDiskSize: "1Gi", AnnotationRootfsDiskVolume: "disk-fixed"}}}
	d.Spec.Template.Spec.Containers = []corev1.Container{{Name: "app", Image: "nginx"}}
	raw, err := json.Marshal(d)
	require.NoError(t, err)
	patch, err := m.MutateWorkload(context.Background(), raw, "deployments", "default", false)
	require.NoError(t, err)
	var operations []jsonPatch
	require.NoError(t, json.Unmarshal(patch, &operations))
	raw, err = json.Marshal(operations[0].Value)
	require.NoError(t, err)
	var template corev1.PodTemplateSpec
	require.NoError(t, json.Unmarshal(raw, &template))
	pod := &corev1.Pod{ObjectMeta: template.ObjectMeta, Spec: template.Spec}
	require.NoError(t, applyDiskPodAnnotations(pod))
	require.Empty(t, pod.Annotations[AnnotationRootfsDiskStorage])
	require.Equal(t, "disk-fixed", pod.Spec.Volumes[0].PersistentVolumeClaim.ClaimName)
	require.Contains(t, pod.Annotations[AnnotationRootfsRwLayer], "rootfs/app")
}
