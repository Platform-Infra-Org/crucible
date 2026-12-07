package labs

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"

	"crucible/internal/content"
)

const gi = int64(1) << 30

func rl(cpu, mem string) corev1.ResourceList {
	return corev1.ResourceList{corev1.ResourceCPU: resource.MustParse(cpu), corev1.ResourceMemory: resource.MustParse(mem)}
}

func node(name string, ready, cordoned bool, cpu, mem string) *corev1.Node {
	st := corev1.ConditionFalse
	if ready {
		st = corev1.ConditionTrue
	}
	return &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: name}, Spec: corev1.NodeSpec{Unschedulable: cordoned},
		Status: corev1.NodeStatus{Allocatable: rl(cpu, mem), Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: st}}}}
}

func quota(ns, cpu, mem string) *corev1.ResourceQuota {
	return &corev1.ResourceQuota{ObjectMeta: metav1.ObjectMeta{Name: "lab-quota", Namespace: ns}, Spec: corev1.ResourceQuotaSpec{
		Hard: corev1.ResourceList{corev1.ResourceRequestsCPU: resource.MustParse(cpu), corev1.ResourceRequestsMemory: resource.MustParse(mem),
			corev1.ResourceLimitsCPU: resource.MustParse("8")}}}
}

func pod(ns, name string, phase corev1.PodPhase, init corev1.ResourceList, containers ...corev1.ResourceList) *corev1.Pod {
	p := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns}, Status: corev1.PodStatus{Phase: phase}}
	if init != nil {
		p.Spec.InitContainers = []corev1.Container{{Name: "init", Resources: corev1.ResourceRequirements{Requests: init}}}
	}
	for _, c := range containers {
		p.Spec.Containers = append(p.Spec.Containers, corev1.Container{Name: "c", Resources: corev1.ResourceRequirements{Requests: c}})
	}
	return p
}

func TestCapacitySumsTheCluster(t *testing.T) {
	objs := []runtime.Object{
		node("down", false, false, "8", "32Gi"),
		node("cordoned", true, true, "8", "32Gi"),
		node("up", true, false, "4", "16Gi"),
		quota("lab-a", "1500m", "3Gi"),
		quota("lab-b", "500m", "1Gi"),
		quota("default", "10", "10Gi"), // not a lab namespace
		pod("crucible", "api", corev1.PodRunning, nil, rl("250m", "512Mi"), rl("50m", "512Mi")),
		pod("crucible", "postgres", corev1.PodRunning, rl("1", "1Gi"), rl("200m", "512Mi")), // init container is larger
		pod("crucible", "backup-done", corev1.PodSucceeded, nil, rl("1", "1Gi")),            // finished: holds nothing
		pod("other", "x", corev1.PodRunning, nil, rl("1", "1Gi")),
	}
	c, err := (&ClusterRunner{Client: fake.NewClientset(objs...)}).Capacity(context.Background(), "crucible", ResourcePair{500, gi})
	if err != nil {
		t.Fatal(err)
	}
	want := Capacity{
		Allocatable: ResourcePair{4000, 16 * gi},
		Labs:        ResourcePair{2000, 4 * gi},
		Crucible:    ResourcePair{1300, 2 * gi},
		System:      ResourcePair{500, gi},
		Free:        ResourcePair{200, 9 * gi},
	}
	if c != want {
		t.Fatalf("capacity:\n got %+v\nwant %+v", c, want)
	}
	// more reserved than allocatable: nothing is free, never a negative amount
	c, err = (&ClusterRunner{Client: fake.NewClientset(objs...)}).Capacity(context.Background(), "crucible", ResourcePair{4000, gi})
	if err != nil || c.Free != (ResourcePair{0, 9 * gi}) {
		t.Fatalf("over-reserved: %+v %v", c.Free, err)
	}
}

func sized(f func(*content.LabResources)) Resources {
	lr := &content.LabResources{}
	f(lr)
	return ResourcesOf(&content.Lab{Cluster: &content.ClusterLab{Resources: lr}})
}

func TestCheckCeilingNamesTheValueOver(t *testing.T) {
	ceiling := DefaultCeiling()
	pods := 150
	for _, tc := range []struct {
		r    Resources
		want string
	}{
		{DefaultResources(), ""},
		{sized(func(r *content.LabResources) { r.CPU = "4" }), ""}, // at the ceiling is allowed
		{sized(func(r *content.LabResources) { r.CPU = "6" }), "This lab asks for 6 CPU; Crucible's cluster allows at most 4 CPU per lab. Tell the training's editors."},
		{sized(func(r *content.LabResources) { r.Memory = "12Gi" }), "This lab asks for 12Gi of memory; Crucible's cluster allows at most 8Gi per lab. Tell the training's editors."},
		{sized(func(r *content.LabResources) { r.CPULimit = "20" }), "This lab asks for a limit of 20 CPU; Crucible's cluster allows at most 16 CPU per lab. Tell the training's editors."},
		{sized(func(r *content.LabResources) { r.MemoryLimit = "24Gi" }), "This lab asks for a limit of 24Gi of memory; Crucible's cluster allows at most 16Gi per lab. Tell the training's editors."},
		{sized(func(r *content.LabResources) { r.Pods = &pods }), "This lab asks for 150 pods; Crucible's cluster allows at most 100 per lab. Tell the training's editors."},
		{sized(func(r *content.LabResources) { r.Storage = "60Gi" }), "This lab asks for 60Gi of storage; Crucible's cluster allows at most 50Gi per lab. Tell the training's editors."},
		// the first value over is named
		{sized(func(r *content.LabResources) { r.Memory, r.Storage = "12Gi", "60Gi" }), "This lab asks for 12Gi of memory; Crucible's cluster allows at most 8Gi per lab. Tell the training's editors."},
	} {
		err := CheckCeiling(tc.r, ceiling)
		if got := errText(err); got != tc.want {
			t.Errorf("CheckCeiling(%+v):\n got %q\nwant %q", tc.r, got, tc.want)
		}
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestCheckFit(t *testing.T) {
	r := sized(func(r *content.LabResources) { r.CPU, r.Memory = "3", "6Gi" })
	room := Capacity{Free: ResourcePair{1200, 5 * gi / 2}}
	want := "Crucible's cluster doesn't have room for this lab right now: it needs 3 CPU and 6Gi of memory, and 1.2 CPU and 2.5Gi are free. Try again later, or pick a cluster of your own."
	if got := errText(CheckFit(r, room)); got != want {
		t.Fatalf("no room:\n got %q\nwant %q", got, want)
	}
	if err := CheckFit(r, Capacity{Free: ResourcePair{3000, 6 * gi}}); err != nil {
		t.Fatalf("exactly enough room: %v", err)
	}
	if err := CheckFit(r, Capacity{Free: ResourcePair{3000, 6*gi - 1}}); err == nil {
		t.Fatal("a byte short of memory fits")
	}
}

func TestAboveDefault(t *testing.T) {
	for _, tc := range []struct {
		r    Resources
		want bool
	}{
		{DefaultResources(), false},
		{sized(func(r *content.LabResources) {
			r.CPU, r.Memory, r.CPULimit, r.MemoryLimit, r.Storage = "750m", "2Gi", "8", "8Gi", "10Gi"
		}), false},
		{sized(func(r *content.LabResources) { r.CPU, r.Memory = "500m", "1Gi" }), false},
		{sized(func(r *content.LabResources) { r.CPU = "800m" }), true},
		{sized(func(r *content.LabResources) { r.Memory = "3Gi" }), true},
		{sized(func(r *content.LabResources) { r.CPULimit = "9" }), true},
		{sized(func(r *content.LabResources) { r.MemoryLimit = "9Gi" }), true},
		{sized(func(r *content.LabResources) { r.Storage = "11Gi" }), true},
		{sized(func(r *content.LabResources) { n := 41; r.Pods = &n }), true},
	} {
		if got := AboveDefault(tc.r, false); got != tc.want {
			t.Errorf("AboveDefault(%+v) = %v", tc.r, got)
		}
	}
}

func TestNamespaceLabDefaultsAndAboveDefault(t *testing.T) {
	ns := func(f func(*content.LabResources)) Resources {
		lr := &content.LabResources{}
		f(lr)
		return ResourcesOf(&content.Lab{Cluster: &content.ClusterLab{Isolation: "namespace", Resources: lr}})
	}
	d := ns(func(*content.LabResources) {})
	if d.CPU.String() != "250m" || d.Memory.String() != "512Mi" || d.CPULimit.String() != "2" || d.MemoryLimit.String() != "2Gi" || d.Storage.String() != "5Gi" || d.Pods != 10 {
		t.Fatalf("namespace defaults: %+v", d)
	}
	if v := DefaultResources(); v.CPU.String() != "750m" {
		t.Fatal("DefaultResources stays the vCluster default")
	}
	if AboveDefault(d, true) || AboveDefault(DefaultResources(), false) {
		t.Fatal("a default lab is never above its own default")
	}
	if !AboveDefault(DefaultResources(), true) { // a vCluster-sized lab is large for a namespace one
		t.Fatal("750m is above the namespace default")
	}
	if !AboveDefault(ns(func(r *content.LabResources) { r.CPU = "300m" }), true) || !AboveDefault(ns(func(r *content.LabResources) { n := 11; r.Pods = &n }), true) {
		t.Fatal("above the namespace default waits for an approver")
	}
	if AboveDefault(ns(func(r *content.LabResources) { r.CPU = "100m" }), true) {
		t.Fatal("below the default is not above it")
	}
}
