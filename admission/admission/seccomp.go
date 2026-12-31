package admission

import (
	"fmt"

	corev1 "k8s.io/api/core/v1"
)

// Kubernetes profiles remain visible in the API; the unified FS policy is
// applied by the OCI adapter before installing mandatory FS notifications.
func validateFSSecurity(spec *corev1.PodSpec, sidecarInjected bool) error {
	for _, containers := range [][]corev1.Container{spec.InitContainers, spec.Containers} {
		for _, container := range containers {
			if sidecarInjected && container.Name == SidecarContainerName {
				continue
			}
			var profile *corev1.SeccompProfile
			if spec.SecurityContext != nil {
				profile = spec.SecurityContext.SeccompProfile
			}
			if sc := container.SecurityContext; sc != nil {
				if sc.Privileged != nil && *sc.Privileged {
					return fmt.Errorf("%s=true cannot apply to privileged container %s", AnnotationFS, container.Name)
				}
				if sc.SeccompProfile != nil {
					profile = sc.SeccompProfile
				}
			}
			if profile != nil && profile.Type == corev1.SeccompProfileTypeUnconfined {
				return fmt.Errorf("%s=true conflicts with Unconfined seccompProfile on container %s", AnnotationFS, container.Name)
			}
		}
	}
	return nil
}
