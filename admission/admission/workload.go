package admission

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type workloadEnvelope struct {
	Metadata metav1.ObjectMeta `json:"metadata"`
	Spec     struct {
		Template    corev1.PodTemplateSpec `json:"template"`
		JobTemplate struct {
			Spec struct {
				Template corev1.PodTemplateSpec `json:"template"`
			} `json:"spec"`
		} `json:"jobTemplate"`
	} `json:"spec"`
}

func (m *Mutator) MutateWorkload(ctx context.Context, raw []byte, resourceName, namespace string, dryRun bool) ([]byte, error) {
	var workload workloadEnvelope
	if err := json.Unmarshal(raw, &workload); err != nil {
		return nil, err
	}
	originalAnnotations := map[string]string{}
	for key, value := range workload.Metadata.Annotations {
		originalAnnotations[key] = value
	}
	var template *corev1.PodTemplateSpec
	path := "/spec/template"
	if resourceName == "cronjobs" {
		template = &workload.Spec.JobTemplate.Spec.Template
		path = "/spec/jobTemplate/spec/template"
	} else {
		template = &workload.Spec.Template
	}
	if err := validateSystemContainerWithRootfsOnly(template.Annotations, &template.Spec, m.rootfsOnly); err != nil {
		return nil, err
	}
	for _, key := range []string{AnnotationOriginalRuntimeClass, AnnotationUpstreamHandler} {
		if _, ok := template.Annotations[key]; ok {
			return nil, fmt.Errorf("route annotations belong to actual Pods")
		}
	}
	original := *template.DeepCopy()
	if template.Annotations == nil {
		template.Annotations = map[string]string{}
	}
	// Settings on the workload are authoritative. The webhook copies them
	// into the template on create; retaining old template values here would
	// ignore later changes on the workload.
	for _, key := range []string{AnnotationRootfsDiskSize, AnnotationRootfsDiskStorage, AnnotationRootfsDiskVolume, AnnotationRootfsRwLayer, AnnotationRootfsSpecialMounts} {
		if value, ok := workload.Metadata.Annotations[key]; ok {
			template.Annotations[key] = value
		}
	}
	if hasManagedAnnotations(template.Annotations) {
		if m.routes != nil {
			if err := m.routePod(ctx, &corev1.Pod{ObjectMeta: template.ObjectMeta, Spec: template.Spec}, false); err != nil {
				return nil, err
			}
		}
	}
	if strings.TrimSpace(template.Annotations[AnnotationRootfsDiskSize]) == "" && strings.TrimSpace(template.Annotations[AnnotationRootfsDiskStorage]) == "" {
		if reflect.DeepEqual(original, *template) {
			return []byte("[]"), nil
		}
		return json.Marshal([]jsonPatch{{Op: "replace", Path: path, Value: template}})
	}
	if namespace == "" {
		namespace = workload.Metadata.Namespace
	}
	if namespace == "" {
		return nil, fmt.Errorf("namespace is required for system disk")
	}
	if m.pvcs == nil {
		return nil, fmt.Errorf("PVC client unavailable")
	}
	name := strings.TrimSpace(template.Annotations[AnnotationRootfsDiskVolume])
	// Deployment 的 ReplicaSet、CronJob 的 Job 继承已准备的卷。
	// 子控制器更新副本数时不能拿旧模板 size 再次扩缩 PVC。
	if metav1.GetControllerOf(&workload.Metadata) == nil || name == "" {
		var err error
		name, err = prepareDiskClaim(ctx, m.pvcs.PersistentVolumeClaims(namespace), template.Annotations, dryRun)
		if err != nil {
			return nil, err
		}
	}
	template.Annotations[AnnotationRootfsDiskVolume] = name
	if workload.Metadata.Annotations == nil {
		workload.Metadata.Annotations = map[string]string{}
	}
	workload.Metadata.Annotations[AnnotationRootfsDiskVolume] = name
	workload.Metadata.Annotations[AnnotationRootfsDiskSize] = template.Annotations[AnnotationRootfsDiskSize]
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Annotations: template.Annotations}, Spec: template.Spec}
	if err := applyDiskPodAnnotations(pod); err != nil {
		return nil, err
	}
	template.Annotations = pod.Annotations
	template.Spec = pod.Spec
	if reflect.DeepEqual(original, *template) && reflect.DeepEqual(originalAnnotations, workload.Metadata.Annotations) {
		return []byte("[]"), nil
	}
	patches := []jsonPatch{{Op: "replace", Path: path, Value: template}}
	if !reflect.DeepEqual(originalAnnotations, workload.Metadata.Annotations) {
		patches = append(patches, jsonPatch{Op: "add", Path: "/metadata/annotations", Value: workload.Metadata.Annotations})
	}
	return json.Marshal(patches)
}
