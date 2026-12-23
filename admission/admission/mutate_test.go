package admission_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/stretchr/testify/require"
	"github.com/w7panel/sysrunc/admission/admission"
)

const testSandboxImage = "registry.example/pause:9.9"

func TestMutator_injectsSidecar_whenAnnotationIsValid(t *testing.T) {
	mutator := newTestMutator()
	pod := validRootfsPod()

	mutated, err := mutator.Mutate(context.Background(), pod)

	require.NoError(t, err)
	require.Len(t, mutated.Spec.Containers, 3)
	sidecar := mutated.Spec.Containers[0]
	require.Equal(t, admission.SidecarContainerName, sidecar.Name)
	require.Equal(t, testSandboxImage, sidecar.Image)
	require.Empty(t, sidecar.Command)
	require.Len(t, sidecar.VolumeMounts, 1)
	require.Equal(t, "rootfs", sidecar.VolumeMounts[0].Name)
	require.Equal(t, filepath.Join(admission.SidecarMountPath, "rootfs"), sidecar.VolumeMounts[0].MountPath)
	require.Empty(t, sidecar.VolumeMounts[0].SubPath)
	require.Empty(t, sidecar.Env)
	require.Equal(t, "c1", mutated.Spec.Containers[1].Name)
	require.Empty(t, mutated.Spec.Containers[1].VolumeMounts)
	require.Equal(t, "c2", mutated.Spec.Containers[2].Name)
	require.Empty(t, mutated.Spec.Containers[2].VolumeMounts)
}

func TestMutator_injectsSidecarForCrunAdapterRuntime(t *testing.T) {
	pod := validRootfsPod()
	runtimeClass := admission.RuntimeClassSysruncCrun
	pod.Spec.RuntimeClassName = &runtimeClass

	mutated, err := newTestMutator().Mutate(context.Background(), pod)

	require.NoError(t, err)
	require.Equal(t, runtimeClass, *mutated.Spec.RuntimeClassName)
	require.Equal(t, admission.SidecarContainerName, mutated.Spec.Containers[0].Name)
}

func TestMutator_allowsConfiguredAdapterRuntime(t *testing.T) {
	runtimeClass := "sysrunc-extra"
	mutator := admission.NewMutator(admission.Config{SandboxImage: testSandboxImage, AdditionalRuntimeClasses: []string{runtimeClass}})
	pod := validRootfsPod()
	pod.Spec.RuntimeClassName = &runtimeClass
	pod.Annotations[admission.AnnotationFS] = "true"
	mutated, err := mutator.Mutate(context.Background(), pod)
	require.NoError(t, err)
	require.Equal(t, admission.SidecarContainerName, mutated.Spec.Containers[0].Name)
	require.Nil(t, mutated.Spec.Containers[1].SecurityContext)
	other := "unmanaged"
	pod.Spec.RuntimeClassName = &other
	_, err = mutator.Mutate(context.Background(), pod)
	require.ErrorContains(t, err, "requires the sysrunc or default runtime")
}

func TestMutator_keepsSpecialMountConfigScopedToAnnotationEntry(t *testing.T) {
	mutator := newTestMutator()
	pod := validRootfsPod()

	mutated, err := mutator.Mutate(context.Background(), pod)

	require.NoError(t, err)
	require.Len(t, mutated.Spec.Containers, 3)
	require.Equal(t, admission.SidecarContainerName, mutated.Spec.Containers[0].Name)
	require.Empty(t, mutated.Spec.Containers[1].VolumeMounts)
	require.Empty(t, mutated.Spec.Containers[2].VolumeMounts)
}

func TestMutator_rejectsSpecialPathWithoutOptIn(t *testing.T) {
	mutator := newTestMutator()
	pod := validRootfsPod()
	pod.Annotations[admission.AnnotationRootfsRwLayer] = `[{"name":"c1","volumeName":"rootfs","path":"containers/c1","specialPath":["/srv/data"]}]`

	_, err := mutator.Mutate(context.Background(), pod)

	require.ErrorContains(t, err, "specialPath requires persistentSpecialMounts")
}

func TestMutator_rejectsReservedSidecarAsRootfsTarget(t *testing.T) {
	pod := validRootfsPod()
	pod.Spec.Containers = append(pod.Spec.Containers, corev1.Container{Name: admission.SidecarContainerName})
	pod.Annotations[admission.AnnotationRootfsRwLayer] = `[{"name":"sysrunc-rootfs","volumeName":"rootfs","path":"containers/sidecar"}]`

	_, err := newTestMutator().Mutate(context.Background(), pod)
	require.ErrorContains(t, err, "reserved for the rootfs sidecar")
}

func TestMutator_rejectsInitContainerAsRootfsTarget(t *testing.T) {
	pod := validRootfsPod()
	pod.Spec.InitContainers = []corev1.Container{{Name: "setup"}}
	pod.Annotations[admission.AnnotationRootfsRwLayer] = `[{"name":"setup","volumeName":"rootfs","path":"containers/setup"}]`

	_, err := newTestMutator().Mutate(context.Background(), pod)
	require.ErrorContains(t, err, "container setup not found in pod spec")
}

func TestMutator_allowsHostUsersTrueForSysrunc(t *testing.T) {
	pod := validRootfsPod()
	runtimeClass := admission.RuntimeClassSysrunc
	hostUsers := false
	pod.Spec.RuntimeClassName = &runtimeClass
	pod.Spec.HostUsers = &hostUsers
	_, err := newTestMutator().Mutate(context.Background(), pod)
	require.NoError(t, err)

	hostUsers = true
	_, err = newTestMutator().Mutate(context.Background(), pod)
	require.NoError(t, err)
}

func TestMutator_sysruncFSDoesNotSetHostUsers(t *testing.T) {
	runtimeClass := admission.RuntimeClassSysrunc
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{admission.AnnotationFS: "true"}},
		Spec: corev1.PodSpec{
			RuntimeClassName: &runtimeClass,
			Containers:       []corev1.Container{{Name: "app"}},
		},
	}
	mutated, err := newTestMutator().Mutate(context.Background(), pod)
	require.NoError(t, err)
	require.Nil(t, mutated.Spec.HostUsers)
}

func TestMutator_FSDoesNotInjectSeccompProfile(t *testing.T) {
	runtimeClass := admission.RuntimeClassSysrunc
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{admission.AnnotationFS: "true"}}, Spec: corev1.PodSpec{RuntimeClassName: &runtimeClass, InitContainers: []corev1.Container{{Name: "init"}}, Containers: []corev1.Container{{Name: "app"}}}}
	mutator := newTestMutator()
	mutated, err := mutator.Mutate(context.Background(), pod)
	require.NoError(t, err)
	require.Equal(t, pod, mutated)
	// A retired annotation does not restore the removed injection path.
	pod.Annotations["sysrunc.io/seccomp-profile"] = "true"
	mutated, err = mutator.Mutate(context.Background(), pod)
	require.NoError(t, err)
	require.Equal(t, pod, mutated)
}

func TestMutator_preservesFSSecurityProfiles(t *testing.T) {
	runtimeClass := admission.RuntimeClassSysrunc
	for _, kind := range []corev1.SeccompProfileType{corev1.SeccompProfileTypeRuntimeDefault, corev1.SeccompProfileTypeLocalhost} {
		for _, level := range []string{"pod", "container", "init"} {
			t.Run(string(kind)+"/"+level, func(t *testing.T) {
				profile := &corev1.SeccompProfile{Type: kind}
				if kind == corev1.SeccompProfileTypeLocalhost {
					path := "custom.json"
					profile.LocalhostProfile = &path
				}
				pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{admission.AnnotationFS: "true"}}, Spec: corev1.PodSpec{RuntimeClassName: &runtimeClass, InitContainers: []corev1.Container{{Name: "init"}}, Containers: []corev1.Container{{Name: "app"}}}}
				switch level {
				case "pod":
					pod.Spec.SecurityContext = &corev1.PodSecurityContext{SeccompProfile: profile}
				case "container":
					pod.Spec.Containers[0].SecurityContext = &corev1.SecurityContext{SeccompProfile: profile}
				case "init":
					pod.Spec.InitContainers[0].SecurityContext = &corev1.SecurityContext{SeccompProfile: profile}
				}
				mutated, err := newTestMutator().Mutate(context.Background(), pod)
				require.NoError(t, err)
				require.Equal(t, pod, mutated)
			})
		}
	}
}

func TestMutator_rejectsFSUnconfinedAndPrivileged(t *testing.T) {
	runtimeClass := admission.RuntimeClassSysrunc
	privileged := true
	for _, sc := range []*corev1.SecurityContext{{Privileged: &privileged}, {SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeUnconfined}}} {
		for _, init := range []bool{false, true} {
			pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{admission.AnnotationFS: "true"}}, Spec: corev1.PodSpec{RuntimeClassName: &runtimeClass, Containers: []corev1.Container{{Name: "app"}}}}
			if init {
				pod.Spec.InitContainers = []corev1.Container{{Name: "init", SecurityContext: sc}}
			} else {
				pod.Spec.Containers[0].SecurityContext = sc
			}
			_, err := newTestMutator().Mutate(context.Background(), pod)
			require.Error(t, err)
			pod.Annotations[admission.AnnotationFS] = "false"
			_, err = newTestMutator().Mutate(context.Background(), pod)
			require.NoError(t, err)
		}
	}
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{admission.AnnotationFS: "true"}}, Spec: corev1.PodSpec{RuntimeClassName: &runtimeClass, SecurityContext: &corev1.PodSecurityContext{SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeUnconfined}}, Containers: []corev1.Container{{Name: "app"}}}}
	_, err := newTestMutator().Mutate(context.Background(), pod)
	require.ErrorContains(t, err, "Unconfined")
	pod.Spec.Containers[0].SecurityContext = &corev1.SecurityContext{SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault}}
	_, err = newTestMutator().Mutate(context.Background(), pod)
	require.NoError(t, err)
}

func TestMutator_keepsRootfsContainersWithoutInjectedProfile(t *testing.T) {
	pod := validRootfsPod()
	pod.Annotations[admission.AnnotationFS] = "true"
	mutated, err := newTestMutator().Mutate(context.Background(), pod)
	require.NoError(t, err)
	require.Len(t, mutated.Spec.Containers, 3)
	require.Nil(t, mutated.Spec.Containers[1].SecurityContext)
	require.Nil(t, mutated.Spec.Containers[0].SecurityContext)
}

func TestMutator_doesNotAcceptRetiredRootfsAnnotation(t *testing.T) {
	pod := validRootfsPod()
	delete(pod.Annotations, admission.AnnotationRootfsRwLayer)
	pod.Annotations["sysbox/rootfs-rw-layer"] = `[{"name":"c1","volumeName":"rootfs","path":"containers/c1"}]`
	mutated, err := newTestMutator().Mutate(context.Background(), pod)
	require.NoError(t, err)
	require.Len(t, mutated.Spec.Containers, 2)
}

func TestMutator_rejectsTickerWithoutFS(t *testing.T) {
	pod := validRootfsPod()
	runtimeClass := admission.RuntimeClassSysrunc
	pod.Spec.RuntimeClassName = &runtimeClass
	pod.Annotations[admission.AnnotationTicker] = "true"
	_, err := newTestMutator().Mutate(context.Background(), pod)
	require.ErrorContains(t, err, "requires sysrunc.io/fs=true")
}

func TestMutator_doesNotInjectFuseDeviceForPlainSysruncPod(t *testing.T) {
	mutator := newTestMutator()
	runtimeClass := admission.RuntimeClassSysrunc
	pod := &corev1.Pod{Spec: corev1.PodSpec{
		RuntimeClassName: &runtimeClass,
		Containers:       []corev1.Container{{Name: "ckm"}},
	}}

	mutated, err := mutator.Mutate(context.Background(), pod)
	require.NoError(t, err)
	require.Empty(t, mutated.Spec.Volumes)
	require.Empty(t, mutated.Spec.Containers[0].VolumeMounts)
}

func TestMutator_rejectsOverlappingSpecialPath(t *testing.T) {
	mutator := newTestMutator()
	pod := validRootfsPod()
	pod.Annotations[admission.AnnotationRootfsRwLayer] = `[{"name":"c1","volumeName":"rootfs","path":"containers/c1","persistentSpecialMounts":true,"specialPath":["/var/lib/rancher/k3s/server"]}]`

	_, err := mutator.Mutate(context.Background(), pod)

	require.ErrorContains(t, err, "overlaps")
}

func TestMutator_injectsSidecar_whenPodNameIsEmpty(t *testing.T) {
	// Given
	mutator := newTestMutator()
	pod := validRootfsPod()
	pod.Name = ""
	pod.GenerateName = "rootfs-demo-"

	// When
	mutated, err := mutator.Mutate(context.Background(), pod)

	// Then
	require.NoError(t, err)
	require.Equal(t, admission.SidecarContainerName, mutated.Spec.Containers[0].Name)
	require.Empty(t, mutated.Spec.Containers[0].Env)
}

func TestServer_acceptsWorkloadWithoutDiskAnnotations(t *testing.T) {
	// Given
	server := admission.NewServer(newTestMutator())
	request := httptest.NewRequest(http.MethodPost, "/mutate", bytes.NewReader(admissionReviewBody(t, "deployments", validRootfsPod())))
	recorder := httptest.NewRecorder()

	// When
	server.ServeHTTP(recorder, request)

	// Then
	require.Equal(t, http.StatusOK, recorder.Code)
	assertAdmissionAllowed(t, recorder.Body.Bytes())
}

func TestServer_rejectsRootfsConfigurationWithOtherRuntimeClass(t *testing.T) {
	for _, test := range []struct {
		name         string
		configurePod func(*corev1.Pod)
		message      string
	}{
		{name: "wrong runtime", configurePod: func(pod *corev1.Pod) { runtime := "runc"; pod.Spec.RuntimeClassName = &runtime }, message: "requires the sysrunc or default runtime"},
	} {
		t.Run(test.name, func(t *testing.T) {
			pod := validRootfsPod()
			test.configurePod(pod)
			request := httptest.NewRequest(http.MethodPost, "/mutate", bytes.NewReader(admissionReviewBody(t, "pods", pod)))
			recorder := httptest.NewRecorder()

			admission.NewServer(newTestMutator()).ServeHTTP(recorder, request)

			require.Equal(t, http.StatusOK, recorder.Code)
			assertAdmissionDenied(t, recorder.Body.Bytes(), test.message)
		})
	}
}

func TestMutator_rejectsDuplicateContainerEntries(t *testing.T) {
	mutator := newTestMutator()
	pod := validRootfsPod()
	pod.Annotations[admission.AnnotationRootfsRwLayer] = `[
		{"name":"c1","volumeName":"rootfs","path":"containers/c1"},
		{"name":"c1","volumeName":"rootfs","path":"containers/c1b"}
	]`

	_, err := mutator.Mutate(context.Background(), pod)

	require.ErrorContains(t, err, "configured more than once")
}

func TestMutator_rejectsNonPVCVolume(t *testing.T) {
	mutator := newTestMutator()
	pod := validRootfsPod()
	pod.Spec.Volumes[0].PersistentVolumeClaim = nil
	pod.Spec.Volumes[0].EmptyDir = &corev1.EmptyDirVolumeSource{}

	_, err := mutator.Mutate(context.Background(), pod)

	require.ErrorContains(t, err, "must be a persistentVolumeClaim volume")
}

func TestMutator_rejectsInvalidPath(t *testing.T) {
	mutator := newTestMutator()
	pod := validRootfsPod()
	pod.Annotations[admission.AnnotationRootfsRwLayer] = `[
		{"name":"c1","volumeName":"rootfs","path":"../escape"}
	]`

	_, err := mutator.Mutate(context.Background(), pod)

	require.ErrorContains(t, err, "path")
}

func TestMutator_rejectsRootfsAnnotationWhenRuntimeClassIsNotSysbox(t *testing.T) {
	mutator := newTestMutator()
	pod := validRootfsPod()
	otherRuntime := "runc"
	pod.Spec.RuntimeClassName = &otherRuntime

	_, err := mutator.Mutate(context.Background(), pod)

	require.ErrorContains(t, err, "requires the sysrunc or default runtime")
}

func TestMutator_injectsRootfsSidecarWithoutRuntimeClass(t *testing.T) {
	pod := validRootfsPod()
	pod.Spec.RuntimeClassName = nil

	mutated, err := newDefaultRuncTestMutator().Mutate(context.Background(), pod)

	require.NoError(t, err)
	require.Nil(t, mutated.Spec.RuntimeClassName)
	require.Len(t, mutated.Spec.Containers, 3)
	require.Equal(t, admission.SidecarContainerName, mutated.Spec.Containers[0].Name)
}

func TestMutator_defaultAdapterDoesNotInjectProfile(t *testing.T) {
	pod := validRootfsPod()
	pod.Spec.RuntimeClassName = nil
	pod.Annotations[admission.AnnotationFS] = "true"

	mutated, err := newDefaultRuncTestMutator().Mutate(context.Background(), pod)

	require.NoError(t, err)
	require.Nil(t, mutated.Spec.RuntimeClassName)
	require.Nil(t, mutated.Spec.Containers[1].SecurityContext)
	require.Nil(t, mutated.Spec.Containers[0].SecurityContext)
}

func TestMutator_rejectsDefaultRuntimeAnnotationsWithoutAdapter(t *testing.T) {
	pod := validRootfsPod()
	pod.Spec.RuntimeClassName = nil
	delete(pod.Annotations, admission.AnnotationRootfsRwLayer)
	pod.Annotations[admission.AnnotationFS] = "true"

	_, err := newTestMutator().Mutate(context.Background(), pod)

	require.ErrorContains(t, err, "require the default runc OCI adapter")
}

func TestMutator_rejectsSysruncAnnotationsOnOtherRuntime(t *testing.T) {
	pod := validRootfsPod()
	delete(pod.Annotations, admission.AnnotationRootfsRwLayer)
	pod.Annotations[admission.AnnotationFS] = "true"
	otherRuntime := "sysbox-runc"
	pod.Spec.RuntimeClassName = &otherRuntime

	_, err := newDefaultRuncTestMutator().Mutate(context.Background(), pod)

	require.ErrorContains(t, err, "Sysrunc annotations require the sysrunc or default runtime")
}

func TestMutator_rejectsIncompleteSystemDiskOnDirectPod(t *testing.T) {
	pod := validRootfsPod()
	pod.Spec.RuntimeClassName = nil
	delete(pod.Annotations, admission.AnnotationRootfsRwLayer)
	pod.Annotations[admission.AnnotationRootfsDiskSize] = "1Gi"
	pod.Annotations[admission.AnnotationRootfsDiskStorage] = "local-path"

	_, err := newDefaultRuncTestMutator().Mutate(context.Background(), pod)

	require.ErrorContains(t, err, "sysrunc.io/rootfs-disk-volume is required on Pod templates")
}

func TestMutator_rejectsSpecialMountsWithoutRootfs(t *testing.T) {
	pod := validRootfsPod()
	delete(pod.Annotations, admission.AnnotationRootfsRwLayer)
	pod.Annotations[admission.AnnotationRootfsSpecialMounts] = `["/var/lib/example"]`

	_, err := newTestMutator().Mutate(context.Background(), pod)

	require.ErrorContains(t, err, "requires an enabled sysrunc.io/rootfs-rw-layer")
}

func TestMutator_leavesOtherRuntimeWithoutSysruncAnnotationsUnchanged(t *testing.T) {
	pod := validRootfsPod()
	delete(pod.Annotations, admission.AnnotationRootfsRwLayer)
	otherRuntime := "sysbox-runc"
	pod.Spec.RuntimeClassName = &otherRuntime

	mutated, err := newDefaultRuncTestMutator().Mutate(context.Background(), pod)

	require.NoError(t, err)
	require.Equal(t, pod, mutated)
}

func TestMutator_rejectsDefaultRuntimeRootfsWithoutSnapshotter(t *testing.T) {
	pod := validRootfsPod()
	pod.Spec.RuntimeClassName = nil
	mutator := admission.NewMutator(admission.Config{SandboxImage: testSandboxImage, DefaultRuncAdapter: true})

	_, err := mutator.Mutate(context.Background(), pod)

	require.ErrorContains(t, err, "requires the default runc snapshotter")
}

func TestMutator_disabledRootfsAnnotationCreatesNoSidecar(t *testing.T) {
	for _, value := range []string{"", " ", "false"} {
		pod := validRootfsPod()
		pod.Annotations[admission.AnnotationRootfsRwLayer] = value
		mutated, err := newTestMutator().Mutate(context.Background(), pod)
		require.NoError(t, err)
		require.Len(t, mutated.Spec.Containers, len(pod.Spec.Containers))
	}
}

func TestMutator_leavesUnconfiguredDefaultRuntimePodUnchanged(t *testing.T) {
	pod := validRootfsPod()
	delete(pod.Annotations, admission.AnnotationRootfsRwLayer)
	pod.Spec.RuntimeClassName = nil

	mutated, err := newTestMutator().Mutate(context.Background(), pod)

	require.NoError(t, err)
	require.Nil(t, mutated.Spec.RuntimeClassName)
	require.Len(t, mutated.Spec.Containers, 2)
}

func newTestMutator() *admission.Mutator {
	return admission.NewMutator(admission.Config{SandboxImage: testSandboxImage})
}

func newDefaultRuncTestMutator() *admission.Mutator {
	return admission.NewMutator(admission.Config{SandboxImage: testSandboxImage, DefaultRuncAdapter: true, DefaultRuncRootfs: true})
}

func validRootfsPod() *corev1.Pod {
	runtimeClass := "sysrunc"
	hostUsers := false
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "rootfs-demo",
			Namespace: "default",
			UID:       "pod-uid-123",
			Annotations: map[string]string{
				admission.AnnotationRootfsRwLayer: `[
					{"name":"c1","volumeName":"rootfs","path":"containers/c1","persistentSpecialMounts":true,"specialPath":["/srv/data"]},
					{"name":"c2","volumeName":"rootfs","path":"containers/c2"}
				]`,
			},
		},
		Spec: corev1.PodSpec{
			RuntimeClassName: &runtimeClass,
			HostUsers:        &hostUsers,
			Containers:       []corev1.Container{{Name: "c1"}, {Name: "c2"}},
			Volumes: []corev1.Volume{{
				Name:         "rootfs",
				VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: "sysrunc-rootfs-pvc"}},
			}},
		},
	}
}

func TestMutator_rootfsSidecarDoesNotInheritFSValidation(t *testing.T) {
	pod := validRootfsPod()
	pod.Annotations[admission.AnnotationFS] = "true"
	pod.Spec.SecurityContext = &corev1.PodSecurityContext{SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeUnconfined}}
	for i := range pod.Spec.Containers {
		pod.Spec.Containers[i].SecurityContext = &corev1.SecurityContext{SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault}}
	}
	m := newTestMutator()
	mutated, err := m.Mutate(context.Background(), pod)
	require.NoError(t, err)
	require.Equal(t, admission.SidecarContainerName, mutated.Spec.Containers[0].Name)
	require.Nil(t, mutated.Spec.Containers[0].SecurityContext)
	again, err := m.Mutate(context.Background(), mutated)
	require.NoError(t, err)
	require.Equal(t, mutated, again)
}
