package labs

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"crucible/internal/apperr"
	"crucible/internal/auth"
	"crucible/internal/config"
)

type stubMetrics struct {
	cpu, mem string
	err      error
	calls    int
}

func (m *stubMetrics) PodMetrics(context.Context, string) (c, mem resource.Quantity, err error) {
	m.calls++
	if m.err != nil {
		return c, mem, m.err
	}
	return resource.MustParse(m.cpu), resource.MustParse(m.mem), nil
}

func labQuota(ns string) *corev1.ResourceQuota {
	q := resource.MustParse
	return &corev1.ResourceQuota{ObjectMeta: metav1.ObjectMeta{Name: "lab-quota", Namespace: ns},
		Spec: corev1.ResourceQuotaSpec{Hard: corev1.ResourceList{corev1.ResourceRequestsCPU: q("250m"), corev1.ResourceRequestsMemory: q("512Mi"),
			corev1.ResourceLimitsCPU: q("2"), corev1.ResourceLimitsMemory: q("2Gi"), corev1.ResourcePods: q("10"), corev1.ResourceRequestsStorage: q("5Gi")}},
		Status: corev1.ResourceQuotaStatus{Used: corev1.ResourceList{corev1.ResourceRequestsCPU: q("150m"), corev1.ResourceRequestsMemory: q("192Mi"),
			corev1.ResourcePods: q("3"), corev1.ResourceRequestsStorage: q("0")}}}
}

func TestUsageReadsQuotaAndMetrics(t *testing.T) {
	ctx := context.Background()
	other := labQuota("lab-x")
	other.Name, other.Spec.Hard = reservedQuotaName, corev1.ResourceList{corev1.ResourcePods: resource.MustParse("0")}
	cs := fake.NewClientset(other, labQuota("lab-x"))
	// Crucible's RBAC lists quotas (capacity.go) but never gets one (deploy/helm rbac.yaml); kind found Usage asking get.
	cs.PrependReactor("get", "resourcequotas", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(corev1.Resource("resourcequotas"), "lab-quota", errors.New("no get"))
	})
	r := &ClusterRunner{Client: cs, Metrics: &stubMetrics{cpu: "12m", mem: "141Mi"}}
	v, err := r.Usage(ctx, "lab-x", ResourcePair{4000, 16 << 30})
	if err != nil {
		t.Fatal(err)
	}
	if v.Reserved.CPU != "250m" || v.Reserved.Memory != "512Mi" || v.Reserved.CPULimit != "2" || v.Reserved.MemoryLimit != "2Gi" ||
		v.Reserved.Pods != "10" || v.Reserved.Storage != "5Gi" {
		t.Errorf("reserved: %+v", v.Reserved)
	}
	if v.Requested != (UsedView{"150m", "192Mi", "3", "0"}) {
		t.Errorf("requested: %+v", v.Requested)
	}
	if v.Live == nil || *v.Live != (LivePair{"12m", "141Mi"}) {
		t.Errorf("live: %+v", v.Live)
	}
	if v.Share != (SharePair{6.3, 3.1}) { // 250m of 4 CPU, 512Mi of 16Gi
		t.Errorf("share: %+v", v.Share)
	}

	// no metrics API: live is nil, not an error; unknown allocatable: no share, no division by zero
	r.Metrics = &stubMetrics{err: errors.New("the server could not find the requested resource")}
	v, err = r.Usage(ctx, "lab-x", ResourcePair{})
	if err != nil || v.Live != nil || v.Share != (SharePair{}) {
		t.Errorf("without metrics or allocatable: %+v %v", v, err)
	}
	if _, err := r.Usage(ctx, "lab-missing", ResourcePair{}); err == nil {
		t.Error("a lab without its quota reads as an error")
	}
}

func TestLabViewUsageHostedReadyOnly(t *testing.T) {
	f := hostedFx(t)
	ctx := context.Background()
	cl := f.s.Runners["cluster"].(ClusterLabRunner)
	m := &stubMetrics{cpu: "12m", mem: "141Mi"}
	cl.Hosted.Kube.Metrics = m
	cs := cl.Hosted.Kube.Client.(*fake.Clientset)

	ready := f.hostedRow(t, f.u, "03-cluster-heat", Ready)
	if _, err := f.s.DB.Exec(ctx, `UPDATE lab_instances SET cluster_isolation = 'namespace' WHERE id = $1`, ready.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := cs.CoreV1().ResourceQuotas(labNamespace(ready.ID)).Create(ctx, labQuota(labNamespace(ready.ID)), metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	v, err := f.s.Get(ctx, f.u, ready.ID)
	if err != nil || v.Usage == nil || v.Usage.Isolation != "namespace" || v.Usage.Reserved.CPU != "250m" || v.Usage.Live == nil || v.Usage.Share.CPUPercent != 3.1 {
		t.Fatalf("a ready hosted lab: %+v %v", v.Usage, err)
	}
	// within 10 s the same view, without reading again; after it, a fresh read
	again, _ := f.s.Get(ctx, f.u, ready.ID)
	if again.Usage != v.Usage || m.calls != 1 {
		t.Errorf("cache: same=%v calls=%d", again.Usage == v.Usage, m.calls)
	}
	f.clk.Add(11 * time.Second)
	if _, err := f.s.Get(ctx, f.u, ready.ID); err != nil || m.calls != 2 {
		t.Errorf("after the ttl: calls=%d %v", m.calls, err)
	}

	// not ready, or no quota to read: no usage, and the page still loads
	prov := f.hostedRow(t, f.other, "03-cluster-heat", Failed)
	if v, err := f.s.Get(ctx, f.other, prov.ID); err != nil || v.Usage != nil {
		t.Errorf("not ready: %+v %v", v.Usage, err)
	}
	f.s.Runners["cluster"] = ClusterLabRunner{Hosted: cl.Hosted, MaxHosted: 2, CrucibleNamespace: "crucible"}
	gone := f.hostedRow(t, f.leader, "03-cluster-heat", Ready)
	if v, err := f.s.Get(ctx, f.leader, gone.ID); err != nil || v.Usage != nil {
		t.Errorf("no quota: %+v %v", v.Usage, err)
	}
}

func TestHostedLabsList(t *testing.T) {
	f := hostedFx(t)
	ctx := context.Background()
	cl := f.s.Runners["cluster"].(ClusterLabRunner)
	cl.Hosted.Kube.Metrics = &stubMetrics{err: errors.New("no metrics")}
	cs := cl.Hosted.Kube.Client.(*fake.Clientset)
	for _, iso := range []string{vclusterIsolation, namespaceIsolation} {
		in := f.hostedRow(t, f.other, "03-"+iso, Ready)
		if _, err := f.s.DB.Exec(ctx, `UPDATE lab_instances SET cluster_isolation = $2 WHERE id = $1`, in.ID, iso); err != nil {
			t.Fatal(err)
		}
		if _, err := cs.CoreV1().ResourceQuotas(labNamespace(in.ID)).Create(ctx, labQuota(labNamespace(in.ID)), metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	// a second team's lab: its leader sees only it, forge's leader only forge's, an admin all three
	f.plat.Teams["ops"] = &config.Team{Name: "ops", Leaders: []string{"ops-lead@crucible.local"}, Programs: map[string]*config.Program{"ops-101": {}}}
	ops := f.hostedRow(t, f.admin, "ops-mod", Ready)
	if _, err := f.s.DB.Exec(ctx, `UPDATE lab_instances SET team = 'ops', training = 'ops-101' WHERE id = $1`, ops.ID); err != nil {
		t.Fatal(err)
	}
	opsLead := &auth.User{Email: "ops-lead@crucible.local"}
	if l, err := f.s.HostedLabs(ctx, opsLead); err != nil || len(l) != 1 || l[0].ID != ops.ID || l[0].Reserved != nil || l[0].Requested != nil {
		t.Fatalf("ops leader (no quota: numbers unknown, row kept): %+v %v", l, err)
	}
	if l, err := f.s.HostedLabs(ctx, f.admin); err != nil || len(l) != 3 {
		t.Fatalf("admin: %+v %v", l, err)
	}
	if _, err := f.s.HostedLabs(ctx, f.u); !errors.Is(err, apperr.Forbidden) {
		t.Fatalf("a trainee: %v", err)
	}
	list, err := f.s.HostedLabs(ctx, f.leader)
	if err != nil || len(list) != 2 || slices.ContainsFunc(list, func(h HostedLab) bool { return h.ID == ops.ID }) {
		t.Fatalf("an approver: %+v %v", list, err)
	}
	if list[0].Isolation != vclusterIsolation || list[1].Isolation != namespaceIsolation || list[0].Reserved.CPU != "250m" ||
		list[0].Requested.Memory != "192Mi" || list[0].Live != nil || list[0].User == "" {
		t.Errorf("rows: %+v", list)
	}
	// Crucible's cluster not offered: no list at all (the Approvals page then shows no panel)
	cl.Hosted = nil
	f.s.Runners["cluster"] = cl
	if l, err := f.s.HostedLabs(ctx, f.admin); !errors.Is(err, apperr.NotFound) {
		t.Fatalf("hosted labs off: %+v %v", l, err)
	}
}
