package admission

import (
	"encoding/json"
	"reflect"

	corev1 "k8s.io/api/core/v1"
)

type jsonPatch struct {
	Op    string `json:"op"`
	Path  string `json:"path"`
	Value any    `json:"value"`
}

func patchForPod(original *corev1.Pod, mutated *corev1.Pod) ([]byte, error) {
	patches := []jsonPatch{}
	if !reflect.DeepEqual(original.Spec.RuntimeClassName, mutated.Spec.RuntimeClassName) {
		op := "add"
		if original.Spec.RuntimeClassName != nil {
			op = "replace"
		}
		if mutated.Spec.RuntimeClassName == nil {
			op = "remove"
		}
		patches = append(patches, jsonPatch{Op: op, Path: "/spec/runtimeClassName", Value: mutated.Spec.RuntimeClassName})
	}
	if !reflect.DeepEqual(original.Spec.NodeSelector, mutated.Spec.NodeSelector) {
		patches = append(patches, jsonPatch{Op: "add", Path: "/spec/nodeSelector", Value: mutated.Spec.NodeSelector})
	}
	if !reflect.DeepEqual(original.Spec.Tolerations, mutated.Spec.Tolerations) {
		patches = append(patches, jsonPatch{Op: "add", Path: "/spec/tolerations", Value: mutated.Spec.Tolerations})
	}

	if !reflect.DeepEqual(original.Spec.HostUsers, mutated.Spec.HostUsers) {
		op := "add"
		if original.Spec.HostUsers != nil {
			op = "replace"
		}
		patches = append(patches, jsonPatch{Op: op, Path: "/spec/hostUsers", Value: mutated.Spec.HostUsers})
	}
	if !reflect.DeepEqual(original.Spec.Affinity, mutated.Spec.Affinity) {
		op := "add"
		if original.Spec.Affinity != nil {
			op = "replace"
		}
		patches = append(patches, jsonPatch{Op: op, Path: "/spec/affinity", Value: mutated.Spec.Affinity})
	}
	if !reflect.DeepEqual(original.Spec.Containers, mutated.Spec.Containers) {
		patches = append(patches, jsonPatch{Op: "replace", Path: "/spec/containers", Value: mutated.Spec.Containers})
	}
	if !reflect.DeepEqual(original.Spec.InitContainers, mutated.Spec.InitContainers) {
		patches = append(patches, jsonPatch{Op: "replace", Path: "/spec/initContainers", Value: mutated.Spec.InitContainers})
	}
	if !reflect.DeepEqual(original.Spec.Volumes, mutated.Spec.Volumes) {
		patches = append(patches, jsonPatch{Op: "add", Path: "/spec/volumes", Value: mutated.Spec.Volumes})
	}
	if !reflect.DeepEqual(original.Annotations, mutated.Annotations) {
		op := "add"
		if original.Annotations != nil {
			op = "replace"
		}
		patches = append(patches, jsonPatch{Op: op, Path: "/metadata/annotations", Value: mutated.Annotations})
	}
	if reflect.DeepEqual(original.Labels, mutated.Labels) {
		return json.Marshal(patches)
	}
	path := "/metadata/labels"
	op := "add"
	if original.Labels != nil {
		op = "replace"
	}
	patches = append(patches, jsonPatch{Op: op, Path: path, Value: mutated.Labels})
	return json.Marshal(patches)
}
