package admission

import (
	"testing"

	"github.com/stretchr/testify/require"
	admissionv1 "k8s.io/api/admissionregistration/v1"
)

func TestBuildMutatingWebhookConfiguration_setsExpectedMetadataAndClient(t *testing.T) {
	// Given: webhook configuration inputs for the release namespace and Service.
	config := WebhookConfig{
		Name:        WebhookName,
		ServiceName: "sysbox-admission",
		Namespace:   "sysbox-system",
		ServicePort: 443,
		CABundle:    []byte("ca-bundle"),
	}

	// When: the MutatingWebhookConfiguration is built.
	webhook, err := BuildMutatingWebhookConfiguration(config)

	// Then: metadata and clientConfig point apiserver at the Service backend.
	require.NoError(t, err)
	require.Equal(t, "sysrunc-webhook-mutator", webhook.Name)
	require.Len(t, webhook.Webhooks, 2)
	client := webhook.Webhooks[0].ClientConfig
	require.NotNil(t, client.Service)
	require.Equal(t, "sysbox-admission", client.Service.Name)
	require.Equal(t, "sysbox-system", client.Service.Namespace)
	require.Equal(t, "/mutate", *client.Service.Path)
	require.Equal(t, int32(443), *client.Service.Port)
	require.Equal(t, []byte("ca-bundle"), client.CABundle)
}

func TestBuildMutatingWebhookConfiguration_setsExactRulesAndMatchCondition(t *testing.T) {
	// Given: webhook configuration inputs.
	config := WebhookConfig{
		Name:        WebhookName,
		ServiceName: "sysbox-admission",
		Namespace:   "sysbox-system",
		ServicePort: 443,
		CABundle:    []byte("ca-bundle"),
	}

	// When: the MutatingWebhookConfiguration is built.
	webhook, err := BuildMutatingWebhookConfiguration(config)

	// Then: the webhook rules and match condition match the rootfs rw-layer contract.
	require.NoError(t, err)
	entry := webhook.Webhooks[0]
	require.Equal(t, "pod.sysrunc.io", entry.Name)
	require.Equal(t, []string{"v1"}, entry.AdmissionReviewVersions)
	require.Equal(t, admissionv1.SideEffectClassNoneOnDryRun, *entry.SideEffects)
	require.Equal(t, admissionv1.Fail, *entry.FailurePolicy)
	require.Equal(t, admissionv1.IfNeededReinvocationPolicy, *entry.ReinvocationPolicy)
	require.Equal(t, int32(10), *entry.TimeoutSeconds)
	require.Len(t, entry.Rules, 1)
	require.Equal(t, []admissionv1.OperationType{admissionv1.Create, admissionv1.Update}, entry.Rules[0].Operations)
	require.Equal(t, []string{""}, entry.Rules[0].Rule.APIGroups)
	require.Equal(t, []string{"v1"}, entry.Rules[0].Rule.APIVersions)
	require.Equal(t, []string{"pods", "pods/ephemeralcontainers"}, entry.Rules[0].Rule.Resources)
	require.Len(t, entry.MatchConditions, 1)
	require.Equal(t, "uses-sysrunc-annotations", entry.MatchConditions[0].Name)
	require.Equal(t, SysruncPodMatchConditionExpression, entry.MatchConditions[0].Expression)
}

func TestFinalSecurityWebhookCoversControllersAndEphemeralContainers(t *testing.T) {
	webhook, err := BuildValidatingWebhookConfiguration(WebhookConfig{Name: WebhookName, ServiceName: "admission", Namespace: "system", ServicePort: 443, CABundle: []byte("ca")})
	require.NoError(t, err)
	require.Equal(t, WebhookName+"-security", webhook.Name)
	resources := map[string]bool{}
	for _, entry := range webhook.Webhooks {
		require.Equal(t, "/validate", *entry.ClientConfig.Service.Path)
		require.Equal(t, admissionv1.Fail, *entry.FailurePolicy)
		require.Equal(t, admissionv1.SideEffectClassNone, *entry.SideEffects)
		for _, rule := range entry.Rules {
			require.Contains(t, rule.Operations, admissionv1.Update)
			for _, resource := range rule.Resources {
				resources[resource] = true
			}
		}
	}
	for _, resource := range []string{"pods", "pods/ephemeralcontainers", "deployments", "replicasets", "statefulsets", "daemonsets", "replicationcontrollers", "jobs", "cronjobs"} {
		require.True(t, resources[resource], resource)
	}
}
