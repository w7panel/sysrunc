package admission

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"

	admissionv1 "k8s.io/api/admission/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

const admissionReviewBodyLimit = 1 << 20

type Server struct {
	mutator *Mutator
}

func NewServer(mutator *Mutator) *Server {
	return &Server{mutator: mutator}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/healthz" {
		w.WriteHeader(http.StatusOK)
		return
	}
	if r.URL.Path != "/mutate" && r.URL.Path != "/validate" {
		http.NotFound(w, r)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, admissionReviewBodyLimit))
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			err = fmt.Errorf("request body too large: limit is %d bytes", admissionReviewBodyLimit)
		}
		writeAdmissionError(w, "", err)
		return
	}
	var review admissionv1.AdmissionReview
	if err := json.Unmarshal(body, &review); err != nil {
		writeAdmissionError(w, "", err)
		return
	}
	response := s.mutate(r, &review)
	writeAdmissionResponse(w, review.TypeMeta, response)
}

func (s *Server) mutate(r *http.Request, review *admissionv1.AdmissionReview) *admissionv1.AdmissionResponse {
	if review.Request == nil {
		return admissionError("", fmt.Errorf("missing admission request"))
	}
	if r.URL.Path == "/validate" {
		if err := s.authorizeSystemContainer(r.Context(), review.Request); err != nil {
			return admissionError(review.Request.UID, err)
		}
		if err := s.validateFinalRoute(r, review.Request); err != nil {
			return admissionError(review.Request.UID, err)
		}
		return &admissionv1.AdmissionResponse{UID: review.Request.UID, Allowed: true}
	}
	patch, err := s.patch(r, review.Request)
	if err != nil {
		return admissionError(review.Request.UID, err)
	}
	patchType := admissionv1.PatchTypeJSONPatch
	return &admissionv1.AdmissionResponse{
		UID:       review.Request.UID,
		Allowed:   true,
		PatchType: &patchType,
		Patch:     patch,
	}
}

func (s *Server) patch(r *http.Request, request *admissionv1.AdmissionRequest) ([]byte, error) {
	if err := s.authorizeSystemContainer(r.Context(), request); err != nil {
		return nil, err
	}
	if request.Resource.Resource == "pods" && request.Operation == admissionv1.Update {
		if err := validateRouteUpdate(request); err != nil {
			return nil, err
		}
		return []byte("[]"), nil
	}
	if request.SubResource == "ephemeralcontainers" {
		return []byte("[]"), nil
	}
	switch request.Resource.Resource {
	case "pods":
		var pod corev1.Pod
		if err := json.Unmarshal(request.Object.Raw, &pod); err != nil {
			return nil, err
		}
		mutated, err := s.mutator.mutatePodWithDisk(r.Context(), &pod, request.Namespace, request.DryRun != nil && *request.DryRun)
		if err != nil {
			return nil, err
		}
		return patchForPod(&pod, mutated)
	case "replicasets", "deployments", "statefulsets", "daemonsets", "replicationcontrollers", "jobs", "cronjobs":
		return s.mutator.MutateWorkload(r.Context(), request.Object.Raw, request.Resource.Resource, request.Namespace, request.DryRun != nil && *request.DryRun)
	default:
		return nil, fmt.Errorf("unsupported resource %s", request.Resource.Resource)
	}
}

func writeAdmissionError(w http.ResponseWriter, uid types.UID, err error) {
	writeAdmissionResponse(w, metav1.TypeMeta{APIVersion: "admission.k8s.io/v1", Kind: "AdmissionReview"}, admissionError(uid, err))
}

func admissionError(uid types.UID, err error) *admissionv1.AdmissionResponse {
	return &admissionv1.AdmissionResponse{
		UID:     uid,
		Allowed: false,
		Result:  &metav1.Status{Message: err.Error()},
	}
}

func writeAdmissionResponse(w http.ResponseWriter, typeMeta metav1.TypeMeta, response *admissionv1.AdmissionResponse) {
	w.Header().Set("Content-Type", "application/json")
	review := admissionv1.AdmissionReview{TypeMeta: typeMeta, Response: response}
	_ = json.NewEncoder(w).Encode(review)
}

// 存活 Pod 的路由不可变，旧 Pod UPDATE 不触发新路由转换。
func validateRouteUpdate(request *admissionv1.AdmissionRequest) error {
	var old, pod corev1.Pod
	if err := json.Unmarshal(request.OldObject.Raw, &old); err != nil {
		return fmt.Errorf("read old Pod route: %w", err)
	}
	if err := json.Unmarshal(request.Object.Raw, &pod); err != nil {
		return err
	}
	for _, key := range []string{AnnotationOriginalRuntimeClass, AnnotationUpstreamHandler} {
		a, hasA := old.Annotations[key]
		b, hasB := pod.Annotations[key]
		if a != b || hasA != hasB {
			return fmt.Errorf("Pod route annotation %s is immutable", key)
		}
	}
	if !reflect.DeepEqual(old.Spec.RuntimeClassName, pod.Spec.RuntimeClassName) {
		return fmt.Errorf("Pod RuntimeClass is immutable")
	}
	return nil
}

func (s *Server) validateFinalRoute(r *http.Request, request *admissionv1.AdmissionRequest) error {
	if request.Resource.Resource != "pods" {
		return nil
	}
	if request.Operation == admissionv1.Update {
		return validateRouteUpdate(request)
	}
	if s.mutator.routes == nil {
		return nil
	}
	var pod corev1.Pod
	if err := json.Unmarshal(request.Object.Raw, &pod); err != nil {
		return err
	}
	if !hasManagedAnnotations(pod.Annotations) {
		for _, key := range []string{AnnotationOriginalRuntimeClass, AnnotationUpstreamHandler} {
			if _, ok := pod.Annotations[key]; ok {
				return fmt.Errorf("route annotations require FS or rootfs")
			}
		}
		return nil
	}
	copy := pod.DeepCopy()
	if err := s.mutator.routePod(r.Context(), copy, true); err != nil {
		return err
	}
	if !reflect.DeepEqual(copy.Spec.RuntimeClassName, pod.Spec.RuntimeClassName) || !reflect.DeepEqual(copy.Annotations, pod.Annotations) || !reflect.DeepEqual(copy.Spec.Affinity, pod.Spec.Affinity) || !reflect.DeepEqual(copy.Spec.NodeSelector, pod.Spec.NodeSelector) || !reflect.DeepEqual(copy.Spec.Tolerations, pod.Spec.Tolerations) {
		return fmt.Errorf("Pod route was modified after Sysrunc admission")
	}
	return nil
}
