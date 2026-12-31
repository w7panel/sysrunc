package admission

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"

	admissionv1 "k8s.io/api/admission/v1"
	authenticationv1 "k8s.io/api/authentication/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

func systemPod() corev1.Pod {
	no := false
	return corev1.Pod{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{AnnotationFS: "true"}}, Spec: corev1.PodSpec{HostUsers: &no, Containers: []corev1.Container{{Name: "app", Image: "systemd"}}}}
}

func TestInnerRootfsOnlyRejectsFS(t *testing.T) {
	pod := systemPod()
	inner := NewMutator(Config{RootfsOnly: true})
	if _, err := inner.Mutate(context.Background(), &pod); err == nil {
		t.Fatal("inner FS request accepted")
	}
	delete(pod.Annotations, AnnotationFS)
	if err := validateSystemContainerWithRootfsOnly(pod.Annotations, &pod.Spec, true); err != nil {
		t.Fatalf("rootfs-only pod rejected: %v", err)
	}
	if err := validateSystemContainerWithRootfsOnly(map[string]string{AnnotationFS: "true"}, &pod.Spec, false); err != nil {
		t.Fatalf("outer FS request rejected: %v", err)
	}
	if err := validateSystemContainer(map[string]string{AnnotationFS: "true", "sysrunc.io/seccomp-scenario": "normal"}, &pod.Spec); err != nil {
		t.Fatalf("explicit normal scenario rejected: %v", err)
	}
	if err := validateSystemContainer(map[string]string{AnnotationFS: "true", "sysrunc.io/seccomp-scenario": "mount-sysinfo"}, &pod.Spec); err == nil {
		t.Fatal("obsolete mount-sysinfo scenario accepted")
	}
	if err := validateSystemContainer(map[string]string{AnnotationFS: "true", "sysrunc.io/seccomp-scenario": "sysinfo-only"}, &pod.Spec); err != nil {
		t.Fatalf("sysinfo-only scenario rejected: %v", err)
	}
	if err := validateSystemContainer(map[string]string{"sysrunc.io/seccomp-scenario": "sysinfo-only"}, &pod.Spec); err == nil {
		t.Fatal("sysinfo-only without FS accepted")
	}
	if err := validateSystemContainer(map[string]string{"sysrunc.io/seccomp-scenario": "mount-sysinfo"}, &pod.Spec); err == nil {
		t.Fatal("mount-sysinfo without FS accepted")
	}
	if err := validateSystemContainer(map[string]string{"sysrunc.io/seccomp-scenario": "nested"}, &pod.Spec); err == nil {
		t.Fatal("obsolete nested scenario accepted")
	}
}

func TestHostShimProxyAdmissionIsExplicitAndOuterOnly(t *testing.T) {
	pod := systemPod()
	pod.Spec.Containers[0].Name = "k3s-server"
	pod.Annotations["sysrunc.io/inner-shim-proxy"] = "true"
	if err := validateSystemContainer(pod.Annotations, &pod.Spec); err != nil {
		t.Fatal(err)
	}
	if err := validateSystemContainerWithRootfsOnly(pod.Annotations, &pod.Spec, true); err == nil {
		t.Fatal("inner release accepted host shim proxy")
	}
	pod.Spec.Containers[0].Name = "app"
	if err := validateSystemContainer(pod.Annotations, &pod.Spec); err == nil {
		t.Fatal("non-K3s Pod accepted host shim proxy")
	}
	pod.Spec.Containers[0].Name = "k3s-server"
	trueValue := true
	pod.Spec.HostUsers = &trueValue
	if err := validateSystemContainer(pod.Annotations, &pod.Spec); err == nil {
		t.Fatal("host user namespace accepted host shim proxy")
	}
}

func TestSystemContainerAdmission(t *testing.T) {
	for _, tc := range []string{"allowed", "denied", "review-error", "evaluation-error", "conflicting-decision", "missing-client", "host-users", "omitted-users", "privileged", "host-network", "forged-internal", "removed-annotation", "invalid-boolean", "ordinary", "controller-denied"} {
		t.Run(tc, func(t *testing.T) {
			pod := systemPod()
			yes := true
			username := "alice"
			wantAllowed := tc == "allowed" || tc == "ordinary" || tc == "host-users" || tc == "omitted-users"
			switch tc {
			case "host-users":
				pod.Spec.HostUsers = &yes
			case "omitted-users":
				pod.Spec.HostUsers = nil
			case "privileged":
				pod.Spec.Containers[0].SecurityContext = &corev1.SecurityContext{Privileged: &yes}
			case "host-network":
				pod.Spec.HostNetwork = true
			case "removed-annotation":
				pod.Annotations["sysrunc.io/system-container"] = "true"
			case "forged-internal":
				pod.Annotations["sysrunc.io/systemd-cgroup-prepared"] = "true"
			case "invalid-boolean":
				pod.Annotations[AnnotationFS] = "yes"
			case "ordinary":
				pod.Annotations = nil
				pod.Spec.HostUsers = nil
			case "controller-denied":
				username = "system:kube-controller-manager"
			}
			client := fake.NewSimpleClientset()
			calls := 0
			client.PrependReactor("create", "subjectaccessreviews", func(action ktesting.Action) (bool, runtime.Object, error) {
				calls++
				review := action.(ktesting.CreateAction).GetObject().(*authorizationv1.SubjectAccessReview)
				if review.Spec.User != username || review.Spec.ResourceAttributes.Namespace != "tenant" || review.Spec.ResourceAttributes.Verb != "use" || review.Spec.ResourceAttributes.Resource != "systemcontainers" || review.Spec.ResourceAttributes.Group != "sysrunc.io" {
					t.Fatalf("incorrect authorization identity: %+v", review.Spec)
				}
				if tc == "review-error" {
					return true, nil, fmt.Errorf("unavailable")
				}
				status := authorizationv1.SubjectAccessReviewStatus{Allowed: tc != "denied" && tc != "controller-denied"}
				if tc == "evaluation-error" {
					status.EvaluationError = "incomplete"
				}
				if tc == "conflicting-decision" {
					status.Denied = true
				}
				return true, &authorizationv1.SubjectAccessReview{Status: status}, nil
			})
			config := Config{SystemContainerRequireRBAC: true, Authorization: client.AuthorizationV1()}
			if tc == "missing-client" {
				config.Authorization = nil
			}
			server := NewServer(NewMutator(config))
			raw, _ := json.Marshal(pod)
			request := &admissionv1.AdmissionRequest{Namespace: "tenant", Resource: metav1.GroupVersionResource{Resource: "pods"}, Object: runtime.RawExtension{Raw: raw}, UserInfo: authenticationv1.UserInfo{Username: username}}
			for _, path := range []string{"/mutate", "/validate"} {
				response := server.mutate(httptest.NewRequest("POST", path, nil), &admissionv1.AdmissionReview{Request: request})
				if response.Allowed != wantAllowed {
					t.Fatalf("%s allowed=%v result=%+v", path, response.Allowed, response.Result)
				}
			}
			if tc == "ordinary" && calls != 0 {
				t.Fatal("ordinary pod authorization changed")
			}
		})
	}
}

func TestSystemContainerWorkloadAuthorization(t *testing.T) {
	for _, resource := range []string{"deployments", "replicasets", "statefulsets", "daemonsets", "replicationcontrollers", "jobs", "cronjobs"} {
		t.Run(resource, func(t *testing.T) {
			pod := systemPod()
			workload := workloadEnvelope{}
			template := corev1.PodTemplateSpec{ObjectMeta: pod.ObjectMeta, Spec: pod.Spec}
			if resource == "cronjobs" {
				workload.Spec.JobTemplate.Spec.Template = template
			} else {
				workload.Spec.Template = template
			}
			raw, _ := json.Marshal(workload)
			request := &admissionv1.AdmissionRequest{Namespace: "tenant", Resource: metav1.GroupVersionResource{Resource: resource}, Object: runtime.RawExtension{Raw: raw}, UserInfo: authenticationv1.UserInfo{Username: "untrusted"}}
			server := NewServer(NewMutator(Config{SystemContainerRequireRBAC: true}))
			if err := server.authorizeSystemContainer(context.Background(), request); err == nil {
				t.Fatal("template bypassed authorization")
			}
		})
	}
}

func TestSystemContainerPreservesExplicitSecurity(t *testing.T) {
	pod := systemPod()
	no := false
	pod.Spec.Containers[0].SecurityContext = &corev1.SecurityContext{AllowPrivilegeEscalation: &no, Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}, Add: []corev1.Capability{"NET_BIND_SERVICE"}}, SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault}, AppArmorProfile: &corev1.AppArmorProfile{Type: corev1.AppArmorProfileTypeRuntimeDefault}}
	before, _ := json.Marshal(pod.Spec.Containers[0].SecurityContext)
	changed, err := NewMutator(Config{}).Mutate(context.Background(), &pod)
	if err != nil {
		t.Fatal(err)
	}
	after, _ := json.Marshal(changed.Spec.Containers[0].SecurityContext)
	if string(before) != string(after) {
		t.Fatal("explicit security changed")
	}
}

func TestSystemContainerRBACDefaultsOffWithoutWeakeningIsolation(t *testing.T) {
	for _, mode := range []string{"valid", "host-users", "privileged", "host-network", "forged", "forged-view"} {
		t.Run(mode, func(t *testing.T) {
			pod := systemPod()
			yes := true
			switch mode {
			case "host-users":
				pod.Spec.HostUsers = nil
			case "privileged":
				pod.Spec.Containers[0].SecurityContext = &corev1.SecurityContext{Privileged: &yes}
			case "host-network":
				pod.Spec.HostNetwork = true
			case "forged-view":
				pod.Annotations["sysrunc.io/fs-view-only"] = "true"
			case "forged":
				pod.Annotations["sysrunc.io/nested-system-container"] = "true"
			}
			raw, _ := json.Marshal(pod)
			request := &admissionv1.AdmissionRequest{Namespace: "tenant", Resource: metav1.GroupVersionResource{Resource: "pods"}, Object: runtime.RawExtension{Raw: raw}, UserInfo: authenticationv1.UserInfo{Username: "no-use-permission"}}
			// No authorization client: default mode must never issue SARs.
			server := NewServer(NewMutator(Config{}))
			for _, path := range []string{"/mutate", "/validate"} {
				response := server.mutate(httptest.NewRequest("POST", path, nil), &admissionv1.AdmissionReview{Request: request})
				if response.Allowed != (mode == "valid" || mode == "host-users") {
					t.Fatalf("%s: allowed=%v result=%+v", path, response.Allowed, response.Result)
				}
			}
		})
	}
}
