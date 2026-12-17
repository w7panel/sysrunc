package podcgroup

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/tools/cache"
	"k8s.io/client-go/util/workqueue"
)

const fsAnnotation = "sysrunc.io/fs"

// Run watches only Pods scheduled to this node. Kubelet owns pod cgroup
// creation and deletion; this controller only repairs CPU and memory limits.
func Run(ctx context.Context, client v1.CoreV1Interface, node, root string) error {
	if node == "" {
		return errors.New("node name is required")
	}
	if _, err := os.Stat(root); err != nil {
		return fmt.Errorf("cgroup root: %w", err)
	}
	selector := fields.OneTermEqualSelector("spec.nodeName", node).String()
	listWatch := &cache.ListWatch{
		ListFunc: func(options metav1.ListOptions) (runtime.Object, error) {
			options.FieldSelector = selector
			return client.Pods(metav1.NamespaceAll).List(ctx, options)
		},
		WatchFunc: func(options metav1.ListOptions) (watch.Interface, error) {
			options.FieldSelector = selector
			return client.Pods(metav1.NamespaceAll).Watch(ctx, options)
		},
	}
	informer := cache.NewSharedIndexInformer(listWatch, &corev1.Pod{}, 0, cache.Indexers{})
	queue := workqueue.NewTypedRateLimitingQueue(workqueue.DefaultTypedControllerRateLimiter[string]())
	defer queue.ShutDown()
	go func() { <-ctx.Done(); queue.ShutDown() }()
	enqueue := func(obj interface{}) {
		key, err := cache.DeletionHandlingMetaNamespaceKeyFunc(obj)
		if err == nil {
			queue.Add(key)
		}
	}
	_, err := informer.AddEventHandler(cache.ResourceEventHandlerFuncs{
		AddFunc:    enqueue,
		UpdateFunc: func(_, current interface{}) { enqueue(current) },
		DeleteFunc: enqueue,
	})
	if err != nil {
		return err
	}
	go informer.Run(ctx.Done())
	if !cache.WaitForCacheSync(ctx.Done(), informer.HasSynced) {
		return errors.New("pod cache did not sync")
	}
	for {
		item, quit := queue.Get()
		if quit {
			return nil
		}
		func() {
			defer queue.Done(item)
			obj, exists, err := informer.GetIndexer().GetByKey(item)
			if err != nil {
				queue.AddRateLimited(item)
				return
			}
			if !exists {
				queue.Forget(item)
				return
			}
			pod := obj.(*corev1.Pod)
			if pod.Annotations[fsAnnotation] != "true" || pod.Spec.RuntimeClassName == nil || *pod.Spec.RuntimeClassName != "sysrunc" {
				queue.Forget(item)
				return
			}
			if pod.Status.Phase == corev1.PodSucceeded || pod.Status.Phase == corev1.PodFailed {
				queue.Forget(item)
				return
			}
			if err := Apply(root, pod); err != nil {
				log.Printf("pod cgroup %s/%s (%s): %v", pod.Namespace, pod.Name, pod.UID, err)
				queue.AddRateLimited(item)
				return
			}
			queue.Forget(item)
		}()
		select {
		case <-ctx.Done():
			return nil
		default:
		}
	}
}

// Limits follows Kubernetes' effective Pod limit: application containers run
// together, while regular init containers run one at a time. Restartable init
// containers also run alongside later stages. Ephemeral containers are excluded.
func Limits(pod *corev1.Pod) (cpuMilli, memoryBytes int64, err error) {
	read := func(name string, resources corev1.ResourceRequirements) (int64, int64, error) {
		cpu := resources.Limits.Cpu().MilliValue()
		memory := resources.Limits.Memory().Value()
		if cpu < 0 || memory < 0 {
			return 0, 0, fmt.Errorf("negative limit in container %s", name)
		}
		return cpu, memory, nil
	}
	add := func(cpu, memory, addCPU, addMemory int64) (int64, int64, error) {
		if addCPU > math.MaxInt64-cpu || addMemory > math.MaxInt64-memory {
			return 0, 0, errors.New("pod limit sum overflows")
		}
		return cpu + addCPU, memory + addMemory, nil
	}
	for _, container := range pod.Spec.Containers {
		cpu, memory, err := read(container.Name, container.Resources)
		if err != nil {
			return 0, 0, err
		}
		cpuMilli, memoryBytes, err = add(cpuMilli, memoryBytes, cpu, memory)
		if err != nil {
			return 0, 0, err
		}
	}
	var sidecarCPU, sidecarMemory, initCPU, initMemory int64
	for _, container := range pod.Spec.InitContainers {
		cpu, memory, err := read(container.Name, container.Resources)
		if err != nil {
			return 0, 0, err
		}
		if container.RestartPolicy != nil && *container.RestartPolicy == corev1.ContainerRestartPolicyAlways {
			sidecarCPU, sidecarMemory, err = add(sidecarCPU, sidecarMemory, cpu, memory)
			cpu, memory = sidecarCPU, sidecarMemory
		} else {
			cpu, memory, err = add(sidecarCPU, sidecarMemory, cpu, memory)
		}
		if err != nil {
			return 0, 0, err
		}
		initCPU = max(initCPU, cpu)
		initMemory = max(initMemory, memory)
	}
	cpuMilli, memoryBytes, err = add(cpuMilli, memoryBytes, sidecarCPU, sidecarMemory)
	if err != nil {
		return 0, 0, err
	}
	cpuMilli = max(cpuMilli, initCPU)
	memoryBytes = max(memoryBytes, initMemory)
	if pod.Spec.Resources != nil {
		if cpu, ok := pod.Spec.Resources.Limits[corev1.ResourceCPU]; ok {
			cpuMilli = cpu.MilliValue()
		}
		if memory, ok := pod.Spec.Resources.Limits[corev1.ResourceMemory]; ok {
			memoryBytes = memory.Value()
		}
		if cpuMilli < 0 || memoryBytes < 0 {
			return 0, 0, errors.New("negative pod limit")
		}
	}
	overheadCPU := pod.Spec.Overhead.Cpu().MilliValue()
	overheadMemory := pod.Spec.Overhead.Memory().Value()
	if overheadCPU < 0 || overheadMemory < 0 {
		return 0, 0, errors.New("negative pod overhead")
	}
	if cpuMilli > 0 {
		cpuMilli, _, err = add(cpuMilli, 0, overheadCPU, 0)
		if err != nil {
			return 0, 0, err
		}
	}
	if memoryBytes > 0 {
		_, memoryBytes, err = add(0, memoryBytes, 0, overheadMemory)
		if err != nil {
			return 0, 0, err
		}
	}
	return cpuMilli, memoryBytes, nil
}

func Apply(root string, pod *corev1.Pod) error {
	cpuMilli, memoryBytes, err := Limits(pod)
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(root, "cgroup.controllers")); err == nil {
		path, err := podPath(root, pod)
		if err != nil {
			return err
		}
		cpuFile := filepath.Join(path, "cpu.max")
		currentCPU, err := os.ReadFile(cpuFile)
		if err != nil {
			return err
		}
		fields := strings.Fields(string(currentCPU))
		if len(fields) != 2 {
			return fmt.Errorf("invalid cpu.max in %s", cpuFile)
		}
		period, err := positivePeriod(fields[1])
		if err != nil {
			return err
		}
		quota := "max"
		if cpuMilli > 0 {
			if cpuMilli > math.MaxInt64/period {
				return errors.New("CPU quota overflows")
			}
			quota = strconv.FormatInt(cpuQuota(cpuMilli, period), 10)
		}
		if err := writeControl(cpuFile, quota+" "+strconv.FormatInt(period, 10)); err != nil {
			return err
		}
		memory := "max"
		if memoryBytes > 0 {
			memory = strconv.FormatInt(memoryBytes, 10)
		}
		return writeControl(filepath.Join(path, "memory.max"), memory)
	}
	// cgroup v1 uses separate CPU and memory hierarchies.
	cpuRoot, err := firstExisting(root, "cpu,cpuacct", "cpu")
	if err != nil {
		return err
	}
	memoryRoot, err := firstExisting(root, "memory")
	if err != nil {
		return err
	}
	cpuPath, err := podPath(cpuRoot, pod)
	if err != nil {
		return err
	}
	memoryPath, err := podPath(memoryRoot, pod)
	if err != nil {
		return err
	}
	periodFile := filepath.Join(cpuPath, "cpu.cfs_period_us")
	periodData, err := os.ReadFile(periodFile)
	if err != nil {
		return err
	}
	period, err := positivePeriod(strings.TrimSpace(string(periodData)))
	if err != nil {
		return err
	}
	quota := int64(-1)
	if cpuMilli > 0 {
		if cpuMilli > math.MaxInt64/period {
			return errors.New("CPU quota overflows")
		}
		quota = cpuQuota(cpuMilli, period)
	}
	if err := writeControl(filepath.Join(cpuPath, "cpu.cfs_quota_us"), strconv.FormatInt(quota, 10)); err != nil {
		return err
	}
	memory := int64(-1)
	if memoryBytes > 0 {
		memory = memoryBytes
	}
	return writeControl(filepath.Join(memoryPath, "memory.limit_in_bytes"), strconv.FormatInt(memory, 10))
}

func positivePeriod(raw string) (int64, error) {
	period, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || period <= 0 {
		return 0, fmt.Errorf("invalid CPU period %q", raw)
	}
	return period, nil
}

func cpuQuota(milli, period int64) int64 {
	quota := milli * period / 1000
	if milli*period%1000 != 0 {
		quota++
	}
	if quota < 1000 {
		return 1000
	}
	return quota
}

func firstExisting(root string, names ...string) (string, error) {
	for _, name := range names {
		path := filepath.Join(root, name)
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			return path, nil
		}
	}
	return "", fmt.Errorf("no cgroup controller directory under %s for %v", root, names)
}

func podPath(root string, pod *corev1.Pod) (string, error) {
	uid := string(pod.UID)
	if uid == "" || strings.ContainsAny(uid, `/\\`) {
		return "", errors.New("invalid pod UID")
	}
	qos := strings.ToLower(string(pod.Status.QOSClass))
	if qos == "" {
		qos = podQOS(pod)
	}
	if qos != "guaranteed" && qos != "burstable" && qos != "besteffort" {
		return "", fmt.Errorf("invalid pod QoS %q", qos)
	}
	uidSlice := strings.ReplaceAll(uid, "-", "_")
	base := filepath.Join(root, "kubepods.slice")
	parts := []string{base}
	if qos != "guaranteed" {
		parts = append(parts, "kubepods-"+qos+".slice")
	}
	parts = append(parts, "kubepods"+func() string {
		if qos == "guaranteed" {
			return ""
		}
		return "-" + qos
	}()+"-pod"+uidSlice+".slice")
	systemd := filepath.Join(parts...)
	if info, err := os.Stat(systemd); err == nil && info.IsDir() {
		return systemd, nil
	}
	parts = []string{root, "kubepods"}
	if qos != "guaranteed" {
		parts = append(parts, qos)
	}
	parts = append(parts, "pod"+uid)
	cgroupfs := filepath.Join(parts...)
	if info, err := os.Stat(cgroupfs); err == nil && info.IsDir() {
		return cgroupfs, nil
	}
	return "", fmt.Errorf("pod cgroup for %s not present yet", uid)
}

func podQOS(pod *corev1.Pod) string {
	any := false
	guaranteed := true
	for _, c := range append(append([]corev1.Container{}, pod.Spec.Containers...), pod.Spec.InitContainers...) {
		r := c.Resources.Requests
		l := c.Resources.Limits
		if len(r) > 0 || len(l) > 0 {
			any = true
		}
		if r.Cpu().Cmp(*l.Cpu()) != 0 || r.Memory().Cmp(*l.Memory()) != 0 || l.Cpu().IsZero() || l.Memory().IsZero() {
			guaranteed = false
		}
	}
	if !any {
		return "besteffort"
	}
	if guaranteed {
		return "guaranteed"
	}
	return "burstable"
}

func writeControl(path, wanted string) error {
	current, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(current)) == wanted {
		return nil
	}
	if err := os.WriteFile(path, []byte(wanted), 0); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}
