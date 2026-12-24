package admission

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

const adapterLabelPrefix = "sysrunc.io/adapter-"

func AdapterNodeLabel(handler string) string {
	if handler == "" {
		return adapterLabelPrefix + "default"
	}
	sum := sha256.Sum256([]byte(handler))
	return adapterLabelPrefix + hex.EncodeToString(sum[:6])
}

type RouteResolver struct {
	Client kubernetes.Interface
}

func (r *RouteResolver) NodeLabel(ctx context.Context, class string) (string, error) {
	if r == nil || r.Client == nil {
		return "", fmt.Errorf("runtime route resolver unavailable")
	}
	label := AdapterNodeLabel("")
	if class != "" {
		runtimeClass, err := r.Client.NodeV1().RuntimeClasses().Get(ctx, class, metav1.GetOptions{})
		if err != nil {
			return "", fmt.Errorf("RuntimeClass %q: %w", class, err)
		}
		if runtimeClass.Handler == "" {
			return "", fmt.Errorf("RuntimeClass %q has no handler", class)
		}
		label = AdapterNodeLabel(runtimeClass.Handler)
	}
	nodes, err := r.Client.CoreV1().Nodes().List(ctx, metav1.ListOptions{LabelSelector: label + "=ready"})
	if err != nil {
		return "", err
	}
	if len(nodes.Items) == 0 {
		return "", fmt.Errorf("RuntimeClass %q has no node with a ready Sysrunc OCI adapter", class)
	}
	return label, nil
}

func requireAdapterNode(spec *corev1.PodSpec, label string) error {
	if spec.NodeName != "" {
		// A pinned Pod is checked by the resolver before admission in routePod.
		return nil
	}
	if spec.Affinity == nil {
		spec.Affinity = &corev1.Affinity{}
	}
	if spec.Affinity.NodeAffinity == nil {
		spec.Affinity.NodeAffinity = &corev1.NodeAffinity{}
	}
	nodeAffinity := spec.Affinity.NodeAffinity
	if nodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution == nil {
		nodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution = &corev1.NodeSelector{NodeSelectorTerms: []corev1.NodeSelectorTerm{{}}}
	}
	selector := nodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution
	if len(selector.NodeSelectorTerms) == 0 {
		return fmt.Errorf("Pod node affinity has no eligible terms")
	}
	for i := range selector.NodeSelectorTerms {
		term := &selector.NodeSelectorTerms[i]
		found := false
		for _, expression := range term.MatchExpressions {
			if expression.Key == label {
				if expression.Operator != corev1.NodeSelectorOpIn || len(expression.Values) != 1 || expression.Values[0] != "ready" {
					return fmt.Errorf("conflicting Sysrunc adapter node affinity")
				}
				found = true
			}
		}
		if !found {
			term.MatchExpressions = append(term.MatchExpressions, corev1.NodeSelectorRequirement{Key: label, Operator: corev1.NodeSelectorOpIn, Values: []string{"ready"}})
		}
	}
	return nil
}
