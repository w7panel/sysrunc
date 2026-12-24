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
	require.ErrorContains(t, err, "sysrunc.io/rootfs-disk-storage is required")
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
