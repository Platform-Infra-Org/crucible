package labs

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ResourcePair is the CPU and memory a hosted lab reserves, weighed against what Crucible's cluster has free.
type ResourcePair struct {
	CPUMilli    int64 `json:"cpu_milli"`
	MemoryBytes int64 `json:"memory_bytes"`
}

func (a ResourcePair) add(b ResourcePair) ResourcePair {
	return ResourcePair{a.CPUMilli + b.CPUMilli, a.MemoryBytes + b.MemoryBytes}
}

// Capacity is Crucible's cluster as read just now (spec 2026-12-01 §9). Free = Allocatable − Labs − Crucible − System,
// never below zero. HostedRunning and HostedMax come from the database, not the cluster.
type Capacity struct {
	Allocatable      ResourcePair `json:"allocatable"` // Ready, schedulable nodes
	Labs             ResourcePair `json:"labs"`        // requests in the quotas of lab-* namespaces (hosted and aws labs)
	Crucible         ResourcePair `json:"crucible"`    // requests of the pods in Crucible's own namespace
	System           ResourcePair `json:"system"`      // the operator's reserve for k3s's own pods
	Free             ResourcePair `json:"free"`
	HostedRunning    int          `json:"hosted_running"` // vCluster labs
	HostedMax        int          `json:"hosted_max"`
	NamespaceRunning int          `json:"namespace_running"`
	NamespaceMax     int          `json:"namespace_max"`
}

// DefaultSystemReserve is CRUCIBLE_HOSTED_CLUSTER_SYSTEM_RESERVE unset: k3s's own pods.
var DefaultSystemReserve = ResourcePair{500, 1 << 30}

// DefaultCeiling is the most one hosted lab may ask for when the operator sets none (CRUCIBLE_HOSTED_CLUSTER_MAX_LAB).
func DefaultCeiling() Resources {
	m := resource.MustParse
	return Resources{CPU: m("4"), Memory: m("8Gi"), CPULimit: m("16"), MemoryLimit: m("16Gi"), Storage: m("50Gi"), Pods: 100}
}

// Capacity reads the cluster's room for hosted labs: three lists, all read-only (nodes and resource quotas
// cluster-wide, pods in crucibleNS only).
func (c *ClusterRunner) Capacity(ctx context.Context, crucibleNS string, system ResourcePair) (Capacity, error) {
	out := Capacity{System: system}
	core := c.Client.CoreV1()
	nodes, err := core.Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return out, fmt.Errorf("listing nodes: %w", err)
	}
	for _, n := range nodes.Items {
		if !n.Spec.Unschedulable && nodeReady(&n) {
			out.Allocatable = out.Allocatable.add(pairOf(n.Status.Allocatable, corev1.ResourceCPU, corev1.ResourceMemory))
		}
	}
	quotas, err := core.ResourceQuotas("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return out, fmt.Errorf("listing resource quotas: %w", err)
	}
	for _, q := range quotas.Items {
		if strings.HasPrefix(q.Namespace, "lab-") {
			out.Labs = out.Labs.add(pairOf(q.Spec.Hard, corev1.ResourceRequestsCPU, corev1.ResourceRequestsMemory))
		}
	}
	pods, err := core.Pods(crucibleNS).List(ctx, metav1.ListOptions{})
	if err != nil {
		return out, fmt.Errorf("listing Crucible's pods: %w", err)
	}
	for _, p := range pods.Items {
		if p.Status.Phase != corev1.PodSucceeded && p.Status.Phase != corev1.PodFailed {
			out.Crucible = out.Crucible.add(podRequests(&p))
		}
	}
	used := out.Labs.add(out.Crucible).add(system)
	out.Free = ResourcePair{max(0, out.Allocatable.CPUMilli-used.CPUMilli), max(0, out.Allocatable.MemoryBytes-used.MemoryBytes)}
	return out, nil
}

func nodeReady(n *corev1.Node) bool {
	for _, c := range n.Status.Conditions {
		if c.Type == corev1.NodeReady {
			return c.Status == corev1.ConditionTrue
		}
	}
	return false
}

func pairOf(l corev1.ResourceList, cpu, mem corev1.ResourceName) ResourcePair {
	p := ResourcePair{}
	if q, ok := l[cpu]; ok {
		p.CPUMilli = q.MilliValue()
	}
	if q, ok := l[mem]; ok {
		p.MemoryBytes = q.Value()
	}
	return p
}

// podRequests is what the scheduler holds for a pod: its containers' requests, or its largest init container's
// when that is more (pod overhead left out: k3s sets none).
func podRequests(p *corev1.Pod) ResourcePair {
	var sum, init ResourcePair
	for _, c := range p.Spec.Containers {
		sum = sum.add(pairOf(c.Resources.Requests, corev1.ResourceCPU, corev1.ResourceMemory))
	}
	for _, c := range p.Spec.InitContainers {
		r := pairOf(c.Resources.Requests, corev1.ResourceCPU, corev1.ResourceMemory)
		init = ResourcePair{max(init.CPUMilli, r.CPUMilli), max(init.MemoryBytes, r.MemoryBytes)}
	}
	return ResourcePair{max(sum.CPUMilli, init.CPUMilli), max(sum.MemoryBytes, init.MemoryBytes)}
}

// CheckCeiling refuses a lab that asks for more than Crucible's cluster allows one lab, naming the first value over.
func CheckCeiling(r, ceiling Resources) error {
	gi := func(q resource.Quantity) string { return fmtGi(q.Value()) }
	cpu := func(q resource.Quantity) string { return fmtCPU(q.MilliValue()) }
	for _, f := range []struct {
		over      bool
		ask, most string
	}{
		{r.CPU.Cmp(ceiling.CPU) > 0, cpu(r.CPU), cpu(ceiling.CPU)},
		{r.Memory.Cmp(ceiling.Memory) > 0, gi(r.Memory) + " of memory", gi(ceiling.Memory)},
		{r.CPULimit.Cmp(ceiling.CPULimit) > 0, "a limit of " + cpu(r.CPULimit), cpu(ceiling.CPULimit)},
		{r.MemoryLimit.Cmp(ceiling.MemoryLimit) > 0, "a limit of " + gi(r.MemoryLimit) + " of memory", gi(ceiling.MemoryLimit)},
		{r.Pods > ceiling.Pods, fmt.Sprintf("%d pods", r.Pods), strconv.FormatInt(ceiling.Pods, 10)},
		{r.Storage.Cmp(ceiling.Storage) > 0, gi(r.Storage) + " of storage", gi(ceiling.Storage)},
	} {
		if f.over {
			return fmt.Errorf("This lab asks for %s; Crucible's cluster allows at most %s per lab. Tell the training's editors.", f.ask, f.most)
		}
	}
	return nil
}

// CheckFit refuses a lab whose reservation is more than the cluster has free.
func CheckFit(r Resources, c Capacity) error {
	need := ResourcePair{r.CPU.MilliValue(), r.Memory.Value()}
	if need.CPUMilli <= c.Free.CPUMilli && need.MemoryBytes <= c.Free.MemoryBytes {
		return nil
	}
	return fmt.Errorf("Crucible's cluster doesn't have room for this lab right now: it needs %s and %s of memory, and %s and %s are free. Try again later, or pick a cluster of your own.",
		fmtCPU(need.CPUMilli), fmtGi(need.MemoryBytes), fmtCPU(c.Free.CPUMilli), fmtGi(c.Free.MemoryBytes))
}

// AboveDefault: any part of the lab's size is more than a lab of its kind that sets none, so an approver decides.
func AboveDefault(r Resources, namespaceOnly bool) bool {
	d := DefaultResourcesFor(namespaceOnly)
	return r.CPU.Cmp(d.CPU) > 0 || r.Memory.Cmp(d.Memory) > 0 || r.CPULimit.Cmp(d.CPULimit) > 0 ||
		r.MemoryLimit.Cmp(d.MemoryLimit) > 0 || r.Storage.Cmp(d.Storage) > 0 || r.Pods > d.Pods
}

func fmtCPU(milli int64) string { return trimFloat(float64(milli)/1000) + " CPU" }
func fmtGi(bytes int64) string  { return trimFloat(float64(bytes)/(1<<30)) + "Gi" }

// trimFloat: at most two decimals, none when whole (1.5, 3, 0.25).
func trimFloat(f float64) string { return strconv.FormatFloat(math.Round(f*100)/100, 'f', -1, 64) }

// ResourcesView is a lab size for the UI, as Kubernetes quantities ("1500m", "3Gi", "40").
type ResourcesView struct {
	CPU         string `json:"cpu"`
	Memory      string `json:"memory"`
	CPULimit    string `json:"cpu_limit"`
	MemoryLimit string `json:"memory_limit"`
	Storage     string `json:"storage"`
	Pods        string `json:"pods"`
}

func viewOf(r Resources) ResourcesView {
	return ResourcesView{CPU: r.CPU.String(), Memory: r.Memory.String(), CPULimit: r.CPULimit.String(),
		MemoryLimit: r.MemoryLimit.String(), Storage: r.Storage.String(), Pods: strconv.FormatInt(r.Pods, 10)}
}

// CapacityView is what the lobby and an approver see of a hosted lab's size: what it asks for beside the per-lab
// ceiling, whether its reservation fits what is free now, and (for those who may approve it) the cluster itself.
type CapacityView struct {
	Isolation    string        `json:"isolation"` // vcluster | namespace: which kind of hosted lab this is, before it starts
	Requested    ResourcesView `json:"requested"`
	Ceiling      ResourcesView `json:"ceiling"`
	Cluster      *Capacity     `json:"cluster,omitempty"`
	Fits         bool          `json:"fits"`          // its reservation fits what is free now
	AboveDefault bool          `json:"above_default"` // on Crucible's cluster it waits for an approver
	OverCeiling  bool          `json:"over_ceiling"`  // on Crucible's cluster it is refused
}
