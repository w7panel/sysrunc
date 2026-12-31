package admission

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	clienttesting "k8s.io/client-go/testing"
)

func TestPodDiskCreatesReusesAndValidates(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset()
	m := NewMutator(Config{PVCs: client.CoreV1(), SandboxImage: "sandbox:test"})
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{AnnotationRootfsDiskSize: "1Gi", AnnotationRootfsDiskStorage: "local-path"}}, Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app", Image: "busybox"}}}}
	mutated, err := m.mutatePodWithDisk(ctx, pod, "test", false)
	require.NoError(t, err)
	require.Empty(t, pod.Annotations[AnnotationRootfsDiskVolume])
	name := mutated.Annotations[AnnotationRootfsDiskVolume]
	claim, err := client.CoreV1().PersistentVolumeClaims("test").Get(ctx, name, metav1.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, "local-path", *claim.Spec.StorageClassName)
	require.Contains(t, mutated.Annotations[AnnotationRootfsRwLayer], "rootfs/app")
	require.Equal(t, name, mutated.Spec.Volumes[0].PersistentVolumeClaim.ClaimName)
	client.ClearActions()
	delete(mutated.Annotations, AnnotationRootfsDiskStorage)
	_, err = m.mutatePodWithDisk(ctx, mutated, "test", false)
	require.NoError(t, err)
	for _, a := range client.Actions() {
		require.Equal(t, "get", a.GetVerb(), "reuse must not create or update PVC")
	}
	mutated.Annotations[AnnotationRootfsDiskVolume] = "absent"
	_, err = m.mutatePodWithDisk(ctx, mutated, "test", false)
	require.ErrorContains(t, err, "does not exist")
}

func TestPodDiskDryRunAndInvalidPod(t *testing.T) {
	client := fake.NewSimpleClientset()
	client.PrependReactor("create", "persistentvolumeclaims", func(a clienttesting.Action) (bool, runtime.Object, error) {
		create := a.(clienttesting.CreateActionImpl)
		require.Equal(t, []string{metav1.DryRunAll}, create.CreateOptions.DryRun)
		return true, create.GetObject(), nil
	})
	m := NewMutator(Config{PVCs: client.CoreV1(), SandboxImage: "sandbox:test"})
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "test", Annotations: map[string]string{AnnotationRootfsDiskSize: "1Gi", AnnotationRootfsDiskStorage: "local-path"}}, Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app", Image: "busybox"}}}}
	_, err := m.mutatePodWithDisk(context.Background(), pod, "", true)
	require.NoError(t, err)
	claims, err := client.CoreV1().PersistentVolumeClaims("test").List(context.Background(), metav1.ListOptions{})
	require.NoError(t, err)
	require.Empty(t, claims.Items)
	client.ClearActions()
	pod.Annotations[AnnotationRootfsRwLayer] = "invalid json"
	_, err = m.mutatePodWithDisk(context.Background(), pod, "test", false)
	require.Error(t, err)
	require.Empty(t, client.Actions(), "invalid Pod must not provision a PVC")
	delete(pod.Annotations, AnnotationRootfsRwLayer)
	delete(pod.Annotations, AnnotationRootfsDiskStorage)
	_, err = m.mutatePodWithDisk(context.Background(), pod, "test", false)
	require.ErrorContains(t, err, "at least one")
}

func TestControllerPodUsesPreparedDiskWithoutResizing(t *testing.T) {
	client := fake.NewSimpleClientset()
	m := NewMutator(Config{PVCs: client.CoreV1(), SandboxImage: "sandbox:test"})
	controller := true
	p := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "test", OwnerReferences: []metav1.OwnerReference{{APIVersion: "apps/v1", Kind: "ReplicaSet", Name: "owner", Controller: &controller}}, Annotations: map[string]string{AnnotationRootfsDiskSize: "1Gi", AnnotationRootfsDiskVolume: "prepared"}}, Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app", Image: "busybox"}}}}
	mutated, err := m.mutatePodWithDisk(context.Background(), p, "test", false)
	require.NoError(t, err)
	require.Contains(t, mutated.Annotations[AnnotationRootfsRwLayer], "prepared")
	require.Empty(t, client.Actions())
}

func TestOwnedWorkloadDoesNotResizePreparedPVC(t *testing.T) {
	client := fake.NewSimpleClientset()
	m := NewMutator(Config{PVCs: client.CoreV1()})
	controller := true
	w := workloadEnvelope{Metadata: metav1.ObjectMeta{Namespace: "test", OwnerReferences: []metav1.OwnerReference{{APIVersion: "apps/v1", Kind: "Deployment", Name: "owner", Controller: &controller}}}}
	w.Spec.Template.ObjectMeta.Annotations = map[string]string{AnnotationRootfsDiskSize: "1Gi", AnnotationRootfsDiskVolume: "prepared"}
	w.Spec.Template.Spec.Containers = []corev1.Container{{Name: "app", Image: "busybox"}}
	raw, err := json.Marshal(w)
	require.NoError(t, err)
	_, err = m.MutateWorkload(context.Background(), raw, "replicasets", "test", false)
	require.NoError(t, err)
	require.Empty(t, client.Actions(), "scaling a child controller must not resize its owner's PVC")
}
