package admission

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	admissionv1 "k8s.io/api/admission/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
)

func TestExistingPodUpdateDoesNotMigrateRoute(t *testing.T) {
	class := "crun"
	old := corev1.Pod{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{AnnotationFS: "true"}}, Spec: corev1.PodSpec{RuntimeClassName: &class, HostUsers: new(bool)}}
	pod := old.DeepCopy()
	pod.Labels = map[string]string{"review": "true"}
	oldData, _ := json.Marshal(old)
	data, _ := json.Marshal(pod)
	request := &admissionv1.AdmissionRequest{Operation: admissionv1.Update, Resource: metav1.GroupVersionResource{Resource: "pods"}, OldObject: runtime.RawExtension{Raw: oldData}, Object: runtime.RawExtension{Raw: data}}
	server := NewServer(NewMutator(Config{Routes: &RouteResolver{Client: fake.NewSimpleClientset()}}))
	patch, err := server.patch(httptest.NewRequest("POST", "/mutate", nil), request)
	if err != nil || string(patch) != "[]" {
		t.Fatalf("old Pod update tried to migrate: %s %v", patch, err)
	}
	pod.Annotations[AnnotationOriginalRuntimeClass] = "crun"
	pod.Annotations[AnnotationUpstreamHandler] = "crun"
	request.Object.Raw, _ = json.Marshal(pod)
	if _, err := server.patch(httptest.NewRequest("POST", "/mutate", nil), request); err == nil {
		t.Fatal("Pod route mutation accepted")
	}
}

func TestFinalValidationRejectsUnroutedPod(t *testing.T) {
	client := fake.NewSimpleClientset(&corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "ready", Labels: map[string]string{AdapterNodeLabel(""): "ready"}}})
	server := NewServer(NewMutator(Config{Routes: &RouteResolver{Client: client}}))
	p := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{AnnotationFS: "true"}}, Spec: corev1.PodSpec{HostUsers: new(bool)}}
	request := &admissionv1.AdmissionRequest{Operation: admissionv1.Create, Resource: metav1.GroupVersionResource{Resource: "pods"}}
	request.Object.Raw, _ = json.Marshal(p)
	http := httptest.NewRequest("POST", "/validate", nil)
	if err := server.validateFinalRoute(http, request); err == nil {
		t.Fatal("missing route metadata accepted")
	}
	if err := server.mutator.routePod(http.Context(), p, true); err != nil {
		t.Fatal(err)
	}
	request.Object.Raw, _ = json.Marshal(p)
	if err := server.validateFinalRoute(http, request); err != nil {
		t.Fatal(err)
	}
	p.Spec.Affinity = nil
	request.Object.Raw, _ = json.Marshal(p)
	if err := server.validateFinalRoute(http, request); err == nil {
		t.Fatal("removed scheduling guard accepted")
	}
}
