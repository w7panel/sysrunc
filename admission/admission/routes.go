package admission

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"reflect"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

const adapterLabelPrefix = "sysrunc.io/dispatch-"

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

const (
	AnnotationOriginalRuntimeClass = "sysrunc.io/original-runtimeclass"
	AnnotationUpstreamHandler      = "sysrunc.io/upstream-handler"
)

// 模板只验证；实际 Pod 保存原始选择后清空 RuntimeClass。
func (m *Mutator) routePod(ctx context.Context, pod *corev1.Pod, rewrite bool) error {
	if m.routes == nil || m.routes.Client == nil {
		return fmt.Errorf("runtime route resolver unavailable")
	}
	spec := &pod.Spec
	class := ""
	if spec.RuntimeClassName != nil {
		class = *spec.RuntimeClassName
	}
	saved, hasSaved := pod.Annotations[AnnotationOriginalRuntimeClass]
	expected, hasHandler := pod.Annotations[AnnotationUpstreamHandler]
	if hasSaved != hasHandler {
		return fmt.Errorf("incomplete Sysrunc route annotations")
	}
	if hasSaved {
		if !rewrite {
			return fmt.Errorf("route annotations belong to Pods, not workload templates")
		}
		if class != "" && class != saved {
			return fmt.Errorf("conflicting RuntimeClass route annotation")
		}
		class = saved
	}
	handler := ""
	if class != "" {
		rc, err := m.routes.Client.NodeV1().RuntimeClasses().Get(ctx, class, metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("RuntimeClass %q: %w", class, err)
		}
		if rc.Handler == "" {
			return fmt.Errorf("RuntimeClass %q has no handler", class)
		}
		if rc.Overhead != nil && len(rc.Overhead.PodFixed) > 0 {
			return fmt.Errorf("RuntimeClass %q overhead cannot be preserved through the default handler", class)
		}
		handler = rc.Handler
		if rewrite && rc.Scheduling != nil {
			if spec.NodeSelector == nil {
				spec.NodeSelector = map[string]string{}
			}
			for k, v := range rc.Scheduling.NodeSelector {
				if old, ok := spec.NodeSelector[k]; ok && old != v {
					return fmt.Errorf("RuntimeClass nodeSelector conflict for %s", k)
				}
				spec.NodeSelector[k] = v
			}
			for _, t := range rc.Scheduling.Tolerations {
				found := false
				for _, existing := range spec.Tolerations {
					found = found || reflect.DeepEqual(existing, t)
				}
				if !found {
					spec.Tolerations = append(spec.Tolerations, t)
				}
			}
		}
	}
	if len(spec.Overhead) > 0 {
		return fmt.Errorf("Pod overhead cannot be preserved through the default handler")
	}
	if hasHandler && expected != handler {
		return fmt.Errorf("upstream handler annotation does not match RuntimeClass")
	}
	labels := []string{AdapterNodeLabel("")}
	if handler != "" {
		labels = append(labels, AdapterNodeLabel(handler))
	}
	selector := labels[0] + "=ready"
	if len(labels) > 1 {
		selector += "," + labels[1] + "=ready"
	}
	nodes, err := m.routes.Client.CoreV1().Nodes().List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		return err
	}
	if len(nodes.Items) == 0 {
		return fmt.Errorf("RuntimeClass %q has no node with a ready default adapter and eligible delegate", class)
	}
	if spec.NodeName != "" {
		found := false
		for _, node := range nodes.Items {
			found = found || node.Name == spec.NodeName
		}
		if !found {
			return fmt.Errorf("node %q has no ready Sysrunc route", spec.NodeName)
		}
	}
	if rewrite {
		for _, label := range labels {
			if err := requireAdapterNode(spec, label); err != nil {
				return err
			}
		}
		if pod.Annotations == nil {
			pod.Annotations = map[string]string{}
		}
		pod.Annotations[AnnotationOriginalRuntimeClass] = class
		pod.Annotations[AnnotationUpstreamHandler] = handler
		spec.RuntimeClassName = nil
	}
	return nil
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
