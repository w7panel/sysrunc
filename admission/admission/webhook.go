package admission

import (
	"fmt"

	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const WebhookName = "sysrunc-webhook-mutator"

const SysruncPodMatchConditionExpression = `has(object.metadata.annotations) && ("sysrunc.io/original-runtimeclass" in object.metadata.annotations || "sysrunc.io/upstream-handler" in object.metadata.annotations || "sysrunc.io/system-container" in object.metadata.annotations || "sysrunc.io/nested-system-container" in object.metadata.annotations || "sysrunc.io/systemd-cgroup-prepared" in object.metadata.annotations || "sysrunc.io/persistent-special" in object.metadata.annotations || "sysrunc.io/rootfs-rw-layer" in object.metadata.annotations || "sysrunc.io/rootfs-specialmounts" in object.metadata.annotations || "sysrunc.io/rootfs-disk-size" in object.metadata.annotations || "sysrunc.io/rootfs-disk-storage" in object.metadata.annotations || "sysrunc.io/rootfs-disk-volume" in object.metadata.annotations || "sysrunc.io/fs" in object.metadata.annotations || "sysrunc.io/seccomp-scenario" in object.metadata.annotations || "sysrunc.io/ticker" in object.metadata.annotations)`

type WebhookConfig struct {
	Name        string
	ServiceName string
	Namespace   string
	ServicePort int32
	CABundle    []byte
}

func BuildMutatingWebhookConfiguration(config WebhookConfig) (*admissionregistrationv1.MutatingWebhookConfiguration, error) {
	if config.Name == "" {
		return nil, fmt.Errorf("webhook name is required")
	}
	if config.ServiceName == "" {
		return nil, fmt.Errorf("service name is required")
	}
	if config.Namespace == "" {
		return nil, fmt.Errorf("namespace is required")
	}
	path := "/mutate"
	port := config.ServicePort
	failurePolicy := admissionregistrationv1.Fail
	reinvocationPolicy := admissionregistrationv1.IfNeededReinvocationPolicy
	sideEffects := admissionregistrationv1.SideEffectClassNoneOnDryRun
	workloadSideEffects := admissionregistrationv1.SideEffectClassNoneOnDryRun
	timeoutSeconds := int32(10)
	return &admissionregistrationv1.MutatingWebhookConfiguration{
		ObjectMeta: metav1ObjectMeta(config.Name),
		Webhooks: []admissionregistrationv1.MutatingWebhook{
			{
				Name:                    "pod.sysrunc.io",
				AdmissionReviewVersions: []string{"v1"},
				ClientConfig: admissionregistrationv1.WebhookClientConfig{
					Service: &admissionregistrationv1.ServiceReference{
						Namespace: config.Namespace,
						Name:      config.ServiceName,
						Path:      &path,
						Port:      &port,
					},
					CABundle: config.CABundle,
				},
				Rules: []admissionregistrationv1.RuleWithOperations{
					{
						Operations: []admissionregistrationv1.OperationType{admissionregistrationv1.Create, admissionregistrationv1.Update},
						Rule: admissionregistrationv1.Rule{
							APIGroups:   []string{""},
							APIVersions: []string{"v1"},
							Resources:   []string{"pods", "pods/ephemeralcontainers"},
						},
					},
				},
				FailurePolicy:      &failurePolicy,
				ReinvocationPolicy: &reinvocationPolicy,
				SideEffects:        &sideEffects,
				TimeoutSeconds:     &timeoutSeconds,
				MatchConditions: []admissionregistrationv1.MatchCondition{
					{Name: "uses-sysrunc-annotations", Expression: SysruncPodMatchConditionExpression},
				},
			},
			{
				Name:                    "workload.sysrunc.io",
				AdmissionReviewVersions: []string{"v1"},
				ClientConfig: admissionregistrationv1.WebhookClientConfig{Service: &admissionregistrationv1.ServiceReference{
					Namespace: config.Namespace, Name: config.ServiceName, Path: &path, Port: &port,
				}, CABundle: config.CABundle},
				Rules: []admissionregistrationv1.RuleWithOperations{
					{Operations: []admissionregistrationv1.OperationType{admissionregistrationv1.Create, admissionregistrationv1.Update}, Rule: admissionregistrationv1.Rule{APIGroups: []string{"apps"}, APIVersions: []string{"v1"}, Resources: []string{"replicasets", "deployments", "statefulsets", "daemonsets"}}},
					{Operations: []admissionregistrationv1.OperationType{admissionregistrationv1.Create, admissionregistrationv1.Update}, Rule: admissionregistrationv1.Rule{APIGroups: []string{""}, APIVersions: []string{"v1"}, Resources: []string{"replicationcontrollers"}}},
					{Operations: []admissionregistrationv1.OperationType{admissionregistrationv1.Create, admissionregistrationv1.Update}, Rule: admissionregistrationv1.Rule{APIGroups: []string{"batch"}, APIVersions: []string{"v1"}, Resources: []string{"jobs", "cronjobs"}}},
				},
				FailurePolicy: &failurePolicy, ReinvocationPolicy: &reinvocationPolicy, SideEffects: &workloadSideEffects, TimeoutSeconds: &timeoutSeconds,
			},
		},
	}, nil
}

func metav1ObjectMeta(name string) metav1.ObjectMeta {
	return metav1.ObjectMeta{Name: name}
}

// Final validation also sees changes made by other mutating webhooks.
func BuildValidatingWebhookConfiguration(config WebhookConfig) (*admissionregistrationv1.ValidatingWebhookConfiguration, error) {
	mutation, err := BuildMutatingWebhookConfiguration(config)
	if err != nil {
		return nil, err
	}
	result := &admissionregistrationv1.ValidatingWebhookConfiguration{ObjectMeta: metav1ObjectMeta(config.Name + "-security")}
	for _, entry := range mutation.Webhooks {
		path := "/validate"
		entry.ClientConfig.Service.Path = &path
		sideEffects := admissionregistrationv1.SideEffectClassNone
		result.Webhooks = append(result.Webhooks, admissionregistrationv1.ValidatingWebhook{
			Name: "security." + entry.Name, AdmissionReviewVersions: entry.AdmissionReviewVersions,
			ClientConfig: entry.ClientConfig, Rules: entry.Rules, FailurePolicy: entry.FailurePolicy,
			SideEffects: &sideEffects, TimeoutSeconds: entry.TimeoutSeconds, MatchConditions: entry.MatchConditions,
		})
	}
	return result, nil
}
