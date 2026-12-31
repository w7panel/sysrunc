package admission

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	nodev1 "k8s.io/api/node/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
)

func TestRouteResolverSavesClassAndNodeAffinity(t *testing.T) {
	class := &nodev1.RuntimeClass{ObjectMeta: metav1.ObjectMeta{Name: "vendor"}, Handler: "crun-vendor"}
	label := AdapterNodeLabel(class.Handler)
	client := fake.NewSimpleClientset(class,
		&corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "ready", Labels: map[string]string{label: "ready", AdapterNodeLabel(""): "ready"}}},
		&corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "unready"}},
	)
	m := NewMutator(Config{Routes: &RouteResolver{Client: client}})
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{AnnotationFS: "true"}}, Spec: corev1.PodSpec{HostUsers: new(bool), RuntimeClassName: &class.Name, Containers: []corev1.Container{{Name: "app"}}}}
	mutated, err := m.Mutate(context.Background(), pod)
	if err != nil {
		t.Fatal(err)
	}
	if mutated.Spec.RuntimeClassName != nil || mutated.Annotations[AnnotationOriginalRuntimeClass] != class.Name || pod.Spec.Affinity != nil {
		t.Fatal("runtime class or original Pod was modified")
	}
	terms := mutated.Spec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms
	if len(terms) != 1 || len(terms[0].MatchExpressions) != 2 || terms[0].MatchExpressions[1].Key != label {
		t.Fatalf("route affinity: %+v", terms)
	}
	if _, err := m.Mutate(context.Background(), mutated); err != nil {
		t.Fatalf("idempotent mutation: %v", err)
	}
	bad := "missing"
	pod.Spec.RuntimeClassName = &bad
	if _, err := m.Mutate(context.Background(), pod); err == nil {
		t.Fatal("unknown RuntimeClass accepted")
	}
	pod.Spec.RuntimeClassName = &class.Name
	pod.Spec.NodeName = "unready"
	if _, err := m.Mutate(context.Background(), pod); err == nil {
		t.Fatal("pinned node without adapter accepted")
	}
}

func TestRuncAndCrunRuntimeClassesSelectTheirOwnHandlers(t *testing.T) {
	classes := []*nodev1.RuntimeClass{
		{ObjectMeta: metav1.ObjectMeta{Name: "runc"}, Handler: "runc"},
		{ObjectMeta: metav1.ObjectMeta{Name: "crun"}, Handler: "crun"},
	}
	objects := []runtime.Object{
		classes[0], classes[1],
		&corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "ready", Labels: map[string]string{
			AdapterNodeLabel(""): "ready", AdapterNodeLabel("runc"): "ready", AdapterNodeLabel("crun"): "ready",
		}}},
	}
	m := NewMutator(Config{Routes: &RouteResolver{Client: fake.NewSimpleClientset(objects...)}})
	for _, class := range classes {
		t.Run(class.Name, func(t *testing.T) {
			pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{AnnotationFS: "true"}}, Spec: corev1.PodSpec{HostUsers: new(bool), RuntimeClassName: &class.Name, Containers: []corev1.Container{{Name: "app"}}}}
			mutated, err := m.Mutate(context.Background(), pod)
			if err != nil || mutated.Spec.RuntimeClassName != nil || mutated.Annotations[AnnotationOriginalRuntimeClass] != class.Name {
				t.Fatalf("runtime class changed: %v", err)
			}
			terms := mutated.Spec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms
			if terms[0].MatchExpressions[1].Key != AdapterNodeLabel(class.Handler) {
				t.Fatalf("wrong adapter handler for %s: %+v", class.Name, terms)
			}
		})
	}
}

func TestDefaultRouteAndUnsupportedClass(t *testing.T) {
	client := fake.NewSimpleClientset(
		&corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "ready", Labels: map[string]string{AdapterNodeLabel(""): "ready"}}},
		&nodev1.RuntimeClass{ObjectMeta: metav1.ObjectMeta{Name: "kata"}, Handler: "kata-qemu"},
	)
	m := NewMutator(Config{Routes: &RouteResolver{Client: client}})
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{AnnotationFS: "true"}}, Spec: corev1.PodSpec{HostUsers: new(bool), Containers: []corev1.Container{{Name: "app"}}}}
	mutated, err := m.Mutate(context.Background(), pod)
	if err != nil || mutated.Spec.RuntimeClassName != nil {
		t.Fatalf("default class changed: %v %+v", err, mutated.Spec.RuntimeClassName)
	}
	if mutated.Spec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms[0].MatchExpressions[0].Key != AdapterNodeLabel("") {
		t.Fatal("default node route missing")
	}
	kata := "kata"
	pod.Spec.RuntimeClassName = &kata
	if _, err := m.Mutate(context.Background(), pod); err == nil {
		t.Fatal("unsupported handler accepted")
	}
}

func TestRouteSchedulingAndForgery(t *testing.T) {
	class := &nodev1.RuntimeClass{ObjectMeta: metav1.ObjectMeta{Name: "custom"}, Handler: "vendor", Scheduling: &nodev1.Scheduling{NodeSelector: map[string]string{"vendor": "enabled"}, Tolerations: []corev1.Toleration{{Key: "vendor", Operator: corev1.TolerationOpExists}}}}
	client := fake.NewSimpleClientset(class, &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "ready", Labels: map[string]string{AdapterNodeLabel(""): "ready", AdapterNodeLabel("vendor"): "ready"}}})
	m := NewMutator(Config{Routes: &RouteResolver{Client: client}})
	p := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{AnnotationFS: "true"}}, Spec: corev1.PodSpec{HostUsers: new(bool), RuntimeClassName: &class.Name, Containers: []corev1.Container{{Name: "app"}}}}
	got, err := m.Mutate(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	if got.Spec.NodeSelector["vendor"] != "enabled" || len(got.Spec.Tolerations) != 1 || got.Annotations[AnnotationUpstreamHandler] != "vendor" {
		t.Fatal("RuntimeClass semantics lost")
	}
	got.Annotations[AnnotationUpstreamHandler] = "/bin/sh"
	if _, err := m.Mutate(context.Background(), got); err == nil {
		t.Fatal("forged route accepted")
	}
	p.Spec.NodeSelector = map[string]string{"vendor": "disabled"}
	if _, err := m.Mutate(context.Background(), p); err == nil {
		t.Fatal("selector conflict accepted")
	}
	p.Spec.NodeSelector = nil
	p.Annotations = nil
	ordinary, err := m.Mutate(context.Background(), p)
	if err != nil || ordinary.Spec.RuntimeClassName == nil || *ordinary.Spec.RuntimeClassName != class.Name {
		t.Fatal("ordinary third party Pod modified")
	}
}
