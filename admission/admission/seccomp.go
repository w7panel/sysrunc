package admission

import (
	"fmt"

	corev1 "k8s.io/api/core/v1"
)

func injectFSProfile(spec *corev1.PodSpec, sidecarInjected bool) error {
	// A Pod profile also applies to the sandbox. The sandbox has no FS
	// registration, so give the profile only to application containers.
	if spec.SecurityContext != nil && spec.SecurityContext.SeccompProfile != nil {
		return fmt.Errorf("%s conflicts with pod seccompProfile", AnnotationSeccompProfile)
	}
	for i := range spec.InitContainers {
		if err := setFSProfile(&spec.InitContainers[i]); err != nil {
			return err
		}
	}
	for i := range spec.Containers {
		if sidecarInjected && spec.Containers[i].Name == SidecarContainerName {
			continue
		}
		if err := setFSProfile(&spec.Containers[i]); err != nil {
			return err
		}
	}
	return nil
}

func setFSProfile(container *corev1.Container) error {
	if container.SecurityContext == nil {
		container.SecurityContext = &corev1.SecurityContext{}
	}
	if container.SecurityContext.Privileged != nil && *container.SecurityContext.Privileged {
		return fmt.Errorf("%s cannot apply to privileged container %s", AnnotationSeccompProfile, container.Name)
	}
	profile := container.SecurityContext.SeccompProfile
	if profile != nil {
		if profile.Type == corev1.SeccompProfileTypeLocalhost && profile.LocalhostProfile != nil && *profile.LocalhostProfile == FSProfileName {
			return nil
		}
		return fmt.Errorf("%s conflicts with container %s seccompProfile", AnnotationSeccompProfile, container.Name)
	}
	path := FSProfileName
	container.SecurityContext.SeccompProfile = &corev1.SeccompProfile{
		Type: corev1.SeccompProfileTypeLocalhost, LocalhostProfile: &path,
	}
	return nil
}
