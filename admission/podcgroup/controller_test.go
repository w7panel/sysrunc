package podcgroup

import (
	"os"
	"path/filepath"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

func testPod() *corev1.Pod {
	runtime := "sysrunc"
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{UID: types.UID("1234-5678"), Annotations: map[string]string{fsAnnotation: "true"}},
		Spec: corev1.PodSpec{RuntimeClassName: &runtime, Containers: []corev1.Container{
			{Name: "limited", Resources: corev1.ResourceRequirements{Limits: corev1.ResourceList{
				corev1.ResourceCPU: resource.MustParse("250m"), corev1.ResourceMemory: resource.MustParse("128Mi"),
			}}},
			{Name: "unlimited"},
		}},
		Status: corev1.PodStatus{QOSClass: corev1.PodQOSBurstable},
	}
}

func TestLimitsUseMaximumInitStageAndIgnoreEphemeralContainers(t *testing.T) {
	pod := testPod()
	pod.Spec.InitContainers = []corev1.Container{{Name: "init", Resources: corev1.ResourceRequirements{Limits: corev1.ResourceList{
		corev1.ResourceCPU: resource.MustParse("500m"),
	}}}}
	pod.Spec.EphemeralContainers = []corev1.EphemeralContainer{{EphemeralContainerCommon: corev1.EphemeralContainerCommon{
		Name: "debug", Resources: corev1.ResourceRequirements{Limits: corev1.ResourceList{
			corev1.ResourceMemory: resource.MustParse("64Mi"),
		}},
	}}}
	cpu, memory, err := Limits(pod)
	if err != nil {
		t.Fatal(err)
	}
	if cpu != 500 || memory != 128*1024*1024 {
		t.Fatalf("limits = %dm, %d bytes", cpu, memory)
	}
}

func TestLimitsIncludeRestartableInitAndPodOverhead(t *testing.T) {
	pod := testPod()
	policy := corev1.ContainerRestartPolicyAlways
	pod.Spec.InitContainers = []corev1.Container{
		{Name: "sidecar", RestartPolicy: &policy, Resources: corev1.ResourceRequirements{Limits: corev1.ResourceList{
			corev1.ResourceCPU: resource.MustParse("100m"), corev1.ResourceMemory: resource.MustParse("64Mi"),
		}}},
		{Name: "init", Resources: corev1.ResourceRequirements{Limits: corev1.ResourceList{
			corev1.ResourceCPU: resource.MustParse("500m"), corev1.ResourceMemory: resource.MustParse("32Mi"),
		}}},
	}
	pod.Spec.Overhead = corev1.ResourceList{
		corev1.ResourceCPU: resource.MustParse("10m"), corev1.ResourceMemory: resource.MustParse("16Mi"),
	}
	cpu, memory, err := Limits(pod)
	if err != nil {
		t.Fatal(err)
	}
	// The init stage needs 600m, while the app plus sidecar needs 350m and 192Mi.
	if cpu != 610 || memory != 208*1024*1024 {
		t.Fatalf("limits = %dm, %d bytes", cpu, memory)
	}
}

func TestLimitsPodLevelResourcesOverrideContainerAggregation(t *testing.T) {
	pod := testPod()
	pod.Spec.Resources = &corev1.ResourceRequirements{Limits: corev1.ResourceList{
		corev1.ResourceCPU: resource.MustParse("1"), corev1.ResourceMemory: resource.MustParse("512Mi"),
	}}
	cpu, memory, err := Limits(pod)
	if err != nil {
		t.Fatal(err)
	}
	if cpu != 1000 || memory != 512*1024*1024 {
		t.Fatalf("limits = %dm, %d bytes", cpu, memory)
	}
}

func TestApplyV2UpdatesPodParentAndClearsOmittedLimits(t *testing.T) {
	root := t.TempDir()
	pod := testPod()
	mustWrite(t, filepath.Join(root, "cgroup.controllers"), "cpu memory")
	path := filepath.Join(root, "kubepods.slice", "kubepods-burstable.slice", "kubepods-burstable-pod1234_5678.slice")
	if err := os.MkdirAll(path, 0755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(path, "cpu.max"), "max 50000")
	mustWrite(t, filepath.Join(path, "memory.max"), "max")
	if err := Apply(root, pod); err != nil {
		t.Fatal(err)
	}
	assertFile(t, filepath.Join(path, "cpu.max"), "12500 50000")
	assertFile(t, filepath.Join(path, "memory.max"), "134217728")
	pod.Spec.Containers[0].Resources.Limits = nil
	if err := Apply(root, pod); err != nil {
		t.Fatal(err)
	}
	assertFile(t, filepath.Join(path, "cpu.max"), "max 50000")
	assertFile(t, filepath.Join(path, "memory.max"), "max")
}

func TestApplyV1Cgroupfs(t *testing.T) {
	root := t.TempDir()
	pod := testPod()
	cpu := filepath.Join(root, "cpu", "kubepods", "burstable", "pod1234-5678")
	memory := filepath.Join(root, "memory", "kubepods", "burstable", "pod1234-5678")
	for _, path := range []string{cpu, memory} {
		if err := os.MkdirAll(path, 0755); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite(t, filepath.Join(cpu, "cpu.cfs_period_us"), "50000")
	mustWrite(t, filepath.Join(cpu, "cpu.cfs_quota_us"), "-1")
	mustWrite(t, filepath.Join(memory, "memory.limit_in_bytes"), "-1")
	if err := Apply(root, pod); err != nil {
		t.Fatal(err)
	}
	assertFile(t, filepath.Join(cpu, "cpu.cfs_quota_us"), "12500")
	assertFile(t, filepath.Join(cpu, "cpu.cfs_period_us"), "50000")
	assertFile(t, filepath.Join(memory, "memory.limit_in_bytes"), "134217728")
}

func TestCPUQuotaUsesKernelMinimum(t *testing.T) {
	if got := cpuQuota(1, 100000); got != 1000 {
		t.Fatalf("1m quota = %d", got)
	}
	if got := cpuQuota(250, 100000); got != 25000 {
		t.Fatalf("250m quota = %d", got)
	}
}

func mustWrite(t *testing.T, path, value string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(value), 0644); err != nil {
		t.Fatal(err)
	}
}

func assertFile(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatalf("%s = %q, want %q", path, got, want)
	}
}
