package admission

import (
	"context"
	"encoding/json"
	"fmt"

	admissionv1 "k8s.io/api/admission/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func validateSystemContainer(annotations map[string]string, spec *corev1.PodSpec) error {
	return validateSystemContainerWithRootfsOnly(annotations, spec, false)
}

func validateSystemContainerWithRootfsOnly(annotations map[string]string, spec *corev1.PodSpec, rootfsOnly bool) error {
	for _, key := range []string{"sysrunc.io/system-container", "sysrunc.io/nested-system-container", "sysrunc.io/systemd-cgroup-prepared", "sysrunc.io/persistent-special", "sysrunc.io/fs-view-only"} {
		if _, ok := annotations[key]; ok {
			return fmt.Errorf("internal annotation %s is forbidden", key)
		}
	}
	raw, exists := annotations[AnnotationFS]
	if value, present := annotations["sysrunc.io/inner-shim-proxy"]; present {
		if value != "true" || rootfsOnly || raw != "true" || spec.HostUsers == nil || *spec.HostUsers {
			return fmt.Errorf("sysrunc.io/inner-shim-proxy requires hostUsers:false and host FS mode")
		}
		found := false
		for _, container := range spec.Containers {
			found = found || container.Name == "k3s-server"
		}
		if !found {
			return fmt.Errorf("sysrunc.io/inner-shim-proxy requires a k3s-server container")
		}
	}
	if rootfsOnly && raw == "true" {
		return fmt.Errorf("inner Sysrunc supports rootfs only; %s=true is unsupported", AnnotationFS)
	}
	if scenario, exists := annotations["sysrunc.io/seccomp-scenario"]; exists {
		if scenario != "normal" && scenario != "sysinfo-only" {
			return fmt.Errorf("sysrunc.io/seccomp-scenario=%q is unsupported", scenario)
		}
		if raw != "true" {
			return fmt.Errorf("sysrunc.io/seccomp-scenario requires %s=true", AnnotationFS)
		}
	}
	if exists && raw != "true" && raw != "false" {
		return fmt.Errorf("%s must be true or false", AnnotationFS)
	}
	if raw != "true" {
		return nil
	}
	if spec.HostPID || spec.HostIPC || spec.HostNetwork {
		return fmt.Errorf("system-container forbids hostPID, hostIPC and hostNetwork")
	}
	check := func(name string, sc *corev1.SecurityContext) error {
		if sc != nil && sc.Privileged != nil && *sc.Privileged {
			return fmt.Errorf("system-container %s forbids privileged; request individual capabilities explicitly", name)
		}
		return nil
	}
	for _, c := range append(append([]corev1.Container{}, spec.Containers...), spec.InitContainers...) {
		if err := check(c.Name, c.SecurityContext); err != nil {
			return err
		}
	}
	for _, c := range spec.EphemeralContainers {
		if err := check(c.Name, c.SecurityContext); err != nil {
			return err
		}
	}
	return nil
}

// When RBAC checks are enabled, every caller including controllers needs a grant. Owner
// references and workload service accounts are never proof of caller authority.
func (s *Server) authorizeSystemContainer(ctx context.Context, request *admissionv1.AdmissionRequest) error {
	var annotations map[string]string
	var spec corev1.PodSpec
	if request.Resource.Resource == "pods" {
		var pod corev1.Pod
		if err := json.Unmarshal(request.Object.Raw, &pod); err != nil {
			return err
		}
		annotations, spec = pod.Annotations, pod.Spec
	} else {
		var workload workloadEnvelope
		if err := json.Unmarshal(request.Object.Raw, &workload); err != nil {
			return err
		}
		template := workload.Spec.Template
		if request.Resource.Resource == "cronjobs" {
			template = workload.Spec.JobTemplate.Spec.Template
		}
		annotations, spec = template.Annotations, template.Spec
		// System-container intent belongs to the template only, never an inferred
		// workload-level setting that could evade checks on an intermediate object.
		if _, ok := workload.Metadata.Annotations[AnnotationFS]; ok {
			return fmt.Errorf("put %s on the Pod template", AnnotationFS)
		}
		for _, key := range []string{"sysrunc.io/system-container", "sysrunc.io/nested-system-container", "sysrunc.io/systemd-cgroup-prepared", "sysrunc.io/persistent-special", "sysrunc.io/fs-view-only"} {
			if _, ok := workload.Metadata.Annotations[key]; ok {
				return fmt.Errorf("internal annotation %s is forbidden", key)
			}
		}
	}
	if err := validateSystemContainerWithRootfsOnly(annotations, &spec, s.mutator.rootfsOnly); err != nil {
		return err
	}
	if annotations[AnnotationFS] != "true" || !s.mutator.systemContainerRequireRBAC {
		return nil
	}
	if s.mutator.authorization == nil || request.Namespace == "" || request.UserInfo.Username == "" {
		return fmt.Errorf("system-container authorization unavailable")
	}
	extra := map[string]authorizationv1.ExtraValue{}
	for key, value := range request.UserInfo.Extra {
		extra[key] = authorizationv1.ExtraValue(value)
	}
	result, err := s.mutator.authorization.SubjectAccessReviews().Create(ctx, &authorizationv1.SubjectAccessReview{Spec: authorizationv1.SubjectAccessReviewSpec{
		User: request.UserInfo.Username, UID: request.UserInfo.UID, Groups: request.UserInfo.Groups, Extra: extra,
		ResourceAttributes: &authorizationv1.ResourceAttributes{Namespace: request.Namespace, Verb: "use", Group: "sysrunc.io", Resource: "systemcontainers"},
	}}, metav1.CreateOptions{})
	if err != nil {
		return fmt.Errorf("system-container authorization failed: %w", err)
	}
	if result == nil || !result.Status.Allowed || result.Status.Denied || result.Status.EvaluationError != "" {
		return fmt.Errorf("caller is not authorized to use sysrunc.io/systemcontainers in namespace %s", request.Namespace)
	}
	return nil
}
