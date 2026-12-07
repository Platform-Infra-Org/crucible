package labs

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	ap "crucible/internal/agentproto"
	"crucible/internal/apperr"
	"crucible/internal/auth"
	"crucible/internal/content"
	"crucible/internal/rbac"
)

const fullMsg = "Crucible's cluster is full right now (2 labs running). Try again later, or pick a cluster of your own."

// hostedFx is a service whose cluster labs run on Crucible's cluster (at most two at once) or on the trainee's own
// kind-dev. Hosted installs never finish, so a started hosted lab stays provisioning until the test ends; trainee,
// senior and leader may all start the cluster lab.
func hostedFx(t *testing.T) *fx {
	t.Helper()
	f := setup(t, true)
	f.completeFirstLab(t)
	ctx := context.Background()
	p := f.plat.Teams["forge"].Programs["forge-101"]
	p.Access.Participants = append(p.Access.Participants, f.other.Email, f.leader.Email)
	f.plat.Resolve()
	for _, it := range [][2]string{{"01-welcome", "how-we-work"}, {"01-welcome", "quiz"}, {"02-first-lab", "before-the-lab"}, {"02-first-lab", "lab"}} {
		for _, u := range []*auth.User{f.other, f.leader} {
			if err := f.s.Learn.SetItem(ctx, u.ID, "forge", "forge-101", it[0], it[1], "complete", 1); err != nil {
				t.Fatal(err)
			}
		}
	}
	agent, _ := agentFake(true, ap.KubeContext{Name: "kind-dev"})
	cs := hostedCluster(func(*corev1.Pod) {}) // the installer never finishes
	f.s.Runners["cluster"] = ClusterLabRunner{Agent: agent, Hosted: hostedRunner(cs, &fakeExec{}), MaxHosted: 2, MaxNamespaceHosted: 2, CrucibleNamespace: "crucible"}
	f.s.Estimators["cluster"] = FixedRates{}
	t.Cleanup(func() { settleHosted(t, f, cs) })
	return f
}

// settleHosted fails the pending installers and waits for their labs to end, so no provisioning goroutine outlives
// the test database.
func settleHosted(t *testing.T, f *fx, cs *fake.Clientset) {
	ctx := context.Background()
	for range 500 {
		pods, _ := cs.CoreV1().Pods("").List(ctx, metav1.ListOptions{}) // again each round: a provision may not have made its installer yet
		for _, p := range pods.Items {
			if p.Name == installerName && p.Status.Phase != corev1.PodFailed {
				p.Status.Phase = corev1.PodFailed
				_, _ = cs.CoreV1().Pods(p.Namespace).UpdateStatus(ctx, &p, metav1.UpdateOptions{})
			}
		}
		var n int
		if err := f.s.DB.QueryRow(ctx, `SELECT count(*) FROM lab_instances WHERE state IN ('provisioning', 'destroying')`).Scan(&n); err != nil || n == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Error("hosted labs still provisioning after their installers failed")
}

func (f *fx) hostedRow(t *testing.T, u *auth.User, module string, st State) *Instance {
	t.Helper()
	now := f.clk.Now()
	in := &Instance{ID: newLabID(), UserID: u.ID, Team: "forge", Training: "forge-101", Module: module, SHA: "abc",
		Runtime: "cluster", State: st, CreatedAt: now, LastActivityAt: now, TTL: time.Hour, IdleTimeout: 30 * time.Minute,
		Tier: "auto", ClusterContext: HostedContext}
	if err := f.s.insert(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	return in
}

func TestHostedLabsAreCapped(t *testing.T) {
	f := hostedFx(t)
	ctx := context.Background()
	running := f.hostedRow(t, f.leader, "03-cluster-heat", Provisioning)
	f.hostedRow(t, f.admin, "03-cluster-heat", Ready)
	f.hostedRow(t, f.other, "03-cluster-heat", Destroyed) // ended labs hold no slot
	f.hostedRow(t, f.other, "03-cluster-heat", Failed)

	_, err := f.s.Start(ctx, f.u, "forge", "forge-101", "03-cluster-heat", StartOptions{Context: HostedContext})
	if !errors.Is(err, apperr.Conflict) || !strings.HasPrefix(err.Error(), fullMsg) {
		t.Fatalf("a third hosted lab: %v", err)
	}
	if v, err := f.s.Start(ctx, f.u, "forge", "forge-101", "03-cluster-heat", StartOptions{Context: "kind-dev"}); err != nil || v.ClusterContext != "kind-dev" {
		t.Fatalf("the trainee's own cluster isn't capped: %+v %v", v, err)
	}
	if _, err := f.s.DB.Exec(ctx, `UPDATE lab_instances SET state = 'failed' WHERE id = $1`, running.ID); err != nil {
		t.Fatal(err)
	}
	if v, err := f.s.Start(ctx, f.other, "forge", "forge-101", "03-cluster-heat", StartOptions{Context: HostedContext}); err != nil || v.ClusterContext != HostedContext {
		t.Fatalf("a freed slot: %+v %v", v, err)
	}
}

// Two hosted starts racing for the last slot: exactly one gets it.
func TestHostedLabsRaceForTheLastSlot(t *testing.T) {
	f := hostedFx(t)
	ctx := context.Background()
	f.hostedRow(t, f.leader, "03-cluster-heat", Ready)
	var wg sync.WaitGroup
	errs := make([]error, 2)
	gate := make(chan struct{})
	for i, u := range []*auth.User{f.u, f.other} {
		wg.Go(func() {
			<-gate
			_, errs[i] = f.s.Start(ctx, u, "forge", "forge-101", "03-cluster-heat", StartOptions{Context: HostedContext})
		})
	}
	close(gate)
	wg.Wait()
	won, full := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			won++
		case errors.Is(err, apperr.Conflict) && strings.HasPrefix(err.Error(), fullMsg):
			full++
		default:
			t.Fatalf("unexpected: %v", err)
		}
	}
	var n int
	if err := f.s.DB.QueryRow(ctx, `SELECT count(*) FROM lab_instances WHERE cluster_context = $1 AND state NOT IN ('destroyed', 'failed')`, HostedContext).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if won != 1 || full != 1 || n != 2 {
		t.Fatalf("won %d, refused %d, hosted labs %d", won, full, n)
	}
}

// sizeLab gives the fixture's cluster lab a size of its own.
func (f *fx) sizeLab(t *testing.T, r content.LabResources) {
	t.Helper()
	f.s.Learn.State().Trainings["forge-101@abc"].Module("03-cluster-heat").Lab.Cluster.Resources = &r
}

// fillCluster reserves cpu and memory in another lab's quota, leaving that much less free.
func fillCluster(t *testing.T, f *fx, cpu, mem string) {
	t.Helper()
	cs := f.s.Runners["cluster"].(ClusterLabRunner).Hosted.Kube.Client
	if _, err := cs.CoreV1().ResourceQuotas("lab-other").Create(context.Background(), quota("lab-other", cpu, mem), metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
}

const noRoomMsg = "Crucible's cluster doesn't have room for this lab right now: it needs 0.75 CPU and 2Gi of memory, and 0.5 CPU and 1Gi are free. Try again later, or pick a cluster of your own."

func TestHostedLabAboveDefaultWaitsForAnApprover(t *testing.T) {
	f := hostedFx(t)
	ctx := context.Background()
	start := func(u *auth.User, pick string) *View {
		t.Helper()
		v, err := f.s.Start(ctx, u, "forge", "forge-101", "03-cluster-heat", StartOptions{Context: pick})
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	tierOf := func(id string) (tier string) {
		t.Helper()
		if err := f.s.DB.QueryRow(ctx, `SELECT tier FROM lab_instances WHERE id = $1`, id).Scan(&tier); err != nil {
			t.Fatal(err)
		}
		return tier
	}
	if v := start(f.u, HostedContext); v.State != Provisioning || tierOf(v.ID) != rbac.TierAuto {
		t.Fatalf("a default-size hosted lab: %s %s", v.State, tierOf(v.ID))
	}
	f.sizeLab(t, content.LabResources{Memory: "4Gi"})
	want := rbac.Checker{P: f.plat}.Route(rbac.TierApprover, "forge", "forge-101", f.other.Email)
	if v := start(f.other, HostedContext); v.State != PendingApproval || tierOf(v.ID) != want {
		t.Fatalf("a hosted lab above the default: %s %s, want %s", v.State, tierOf(v.ID), want)
	}
	if v := start(f.leader, "kind-dev"); v.State == PendingApproval || tierOf(v.ID) != rbac.TierAuto {
		t.Fatalf("the trainee's own cluster ignores the size: %s %s", v.State, tierOf(v.ID))
	}
}

// A tier from the estimate that is higher than approver stays.
func TestHostedLabAboveDefaultKeepsAHigherTier(t *testing.T) {
	f := hostedFx(t)
	f.s.Estimators["cluster"] = FixedRates{"crucible-heat": 10} // 1h → $10: above tier1 $5
	p, err := f.s.quote(context.Background(), f.plat, f.u, "forge", "forge-101", "03-cluster-heat", f.s.Learn.State().Trainings["forge-101@abc"].Module("03-cluster-heat").Lab, nil)
	if err != nil || p.Tier == rbac.TierAuto || p.Tier == rbac.TierApprover {
		t.Fatalf("the estimate's own tier: %+v %v", p, err)
	}
	f.sizeLab(t, content.LabResources{Memory: "4Gi"})
	cl := f.s.Runners["cluster"].(ClusterLabRunner)
	q, err := f.s.quote(context.Background(), f.plat, f.u, "forge", "forge-101", "03-cluster-heat", f.s.Learn.State().Trainings["forge-101@abc"].Module("03-cluster-heat").Lab, &cl)
	if err != nil || q.Tier != p.Tier {
		t.Fatalf("hosted above the default: %+v %v, want tier %s", q, err, p.Tier)
	}
}

func TestHostedLabOverTheCeilingOrWithoutRoomIsRefused(t *testing.T) {
	f := hostedFx(t)
	ctx := context.Background()
	f.sizeLab(t, content.LabResources{Memory: "12Gi"})
	_, err := f.s.Start(ctx, f.u, "forge", "forge-101", "03-cluster-heat", StartOptions{Context: HostedContext})
	if !errors.Is(err, apperr.Conflict) || !strings.HasPrefix(err.Error(), "This lab asks for 12Gi of memory; Crucible's cluster allows at most 8Gi per lab. Tell the training's editors.") {
		t.Fatalf("over the ceiling: %v", err)
	}
	if v, err := f.s.Start(ctx, f.u, "forge", "forge-101", "03-cluster-heat", StartOptions{Context: "kind-dev"}); err != nil || v.State != Provisioning && v.State != Ready {
		t.Fatalf("the trainee's own cluster has no ceiling: %+v %v", v, err)
	}

	f.sizeLab(t, content.LabResources{})
	fillCluster(t, f, "7500m", "31Gi") // the node has 8 CPU and 32Gi
	_, err = f.s.Start(ctx, f.other, "forge", "forge-101", "03-cluster-heat", StartOptions{Context: HostedContext})
	if !errors.Is(err, apperr.Conflict) || !strings.HasPrefix(err.Error(), noRoomMsg) {
		t.Fatalf("no room: %v", err)
	}
}

// The room is checked again when an approved lab starts: it may have gone while the request waited.
func TestApprovedHostedLabWithoutRoomFails(t *testing.T) {
	f := hostedFx(t)
	ctx := context.Background()
	f.sizeLab(t, content.LabResources{CPU: "1500m", Memory: "4Gi"})
	v, err := f.s.Start(ctx, f.u, "forge", "forge-101", "03-cluster-heat", StartOptions{Context: HostedContext})
	if err != nil || v.State != PendingApproval {
		t.Fatalf("%+v %v", v, err)
	}
	fillCluster(t, f, "7", "30Gi")
	if _, err := f.s.Decide(ctx, f.leader, v.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	got := f.waitState(t, f.u, v.ID, Failed)
	want := "Crucible's cluster doesn't have room for this lab right now: it needs 1.5 CPU and 4Gi of memory, and 1 CPU and 2Gi are free. Try again later, or pick a cluster of your own."
	if got.Error != want {
		t.Fatalf("error:\n got %q\nwant %q", got.Error, want)
	}
}

// The lobby shows a hosted lab's size beside the ceiling and whether it fits; the cluster itself only to those who
// may approve the lab. The approver's request card carries all of it.
func TestHostedLabCapacityViews(t *testing.T) {
	f := hostedFx(t)
	ctx := context.Background()
	f.sizeLab(t, content.LabResources{Memory: "4Gi"})
	ml, err := f.s.ModuleLab(ctx, f.u, "forge", "forge-101", "03-cluster-heat")
	if err != nil {
		t.Fatal(err)
	}
	c := ml.Capacity
	if c == nil || c.Requested.Memory != "4Gi" || c.Requested.CPU != "750m" || c.Requested.Pods != "40" || c.Ceiling.Memory != "8Gi" ||
		c.Ceiling.Storage != "50Gi" || !c.Fits || c.Cluster != nil || c.Isolation != "vcluster" {
		t.Fatalf("trainee's lobby: %+v", c)
	}
	ml, err = f.s.ModuleLab(ctx, f.leader, "forge", "forge-101", "03-cluster-heat")
	if err != nil {
		t.Fatal(err)
	}
	if c := ml.Capacity; c == nil || c.Cluster == nil || c.Cluster.Allocatable != (ResourcePair{8000, 32 * gi}) || c.Cluster.HostedMax != 2 {
		t.Fatalf("an approver's lobby: %+v", ml.Capacity)
	}

	v, err := f.s.Start(ctx, f.u, "forge", "forge-101", "03-cluster-heat", StartOptions{Context: HostedContext})
	if err != nil {
		t.Fatal(err)
	}
	fillCluster(t, f, "7", "30Gi")
	list, err := f.s.Approvals(ctx, f.leader)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(list, func(a Approval) bool { return a.ID == v.ID })
	if i < 0 {
		t.Fatalf("not in the approver's list: %+v", list)
	}
	c = list[i].Capacity
	if c == nil || c.Requested.Memory != "4Gi" || c.Fits || c.Cluster == nil || c.Cluster.Labs != (ResourcePair{7000, 30 * gi}) ||
		c.Cluster.HostedRunning != 0 || c.Cluster.HostedMax != 2 { // a request waiting for an approver holds no slot
		t.Fatalf("the request card: %+v", c)
	}
	ml, err = f.s.ModuleLab(ctx, f.u, "forge", "forge-101", "03-cluster-heat")
	if err != nil || ml.Capacity == nil || ml.Capacity.Fits {
		t.Fatalf("the lobby once the room is gone: %+v %v", ml.Capacity, err)
	}
}

// The lobby says, for a pick of Crucible's cluster, whether the lab would wait for an approver or be refused.
func TestHostedLabCapacityFlags(t *testing.T) {
	f := hostedFx(t)
	for _, tc := range []struct {
		size        content.LabResources
		above, over bool
	}{
		{content.LabResources{}, false, false},
		{content.LabResources{Memory: "4Gi"}, true, false},
		{content.LabResources{Storage: "60Gi"}, true, true},
		{content.LabResources{Storage: "20Gi"}, true, false},
		{content.LabResources{CPU: "6"}, true, true},
	} {
		f.sizeLab(t, tc.size)
		ml, err := f.s.ModuleLab(context.Background(), f.u, "forge", "forge-101", "03-cluster-heat")
		if err != nil || ml.Capacity == nil || ml.Capacity.AboveDefault != tc.above || ml.Capacity.OverCeiling != tc.over {
			t.Errorf("%+v: %+v %v", tc.size, ml.Capacity, err)
		}
	}
}

// When Crucible's cluster can't be read, the trainee gets a plain message, never the Kubernetes error behind it.
func TestHostedLabWhenTheClusterCantBeRead(t *testing.T) {
	f := hostedFx(t)
	ctx := context.Background()
	const msg = "Crucible's cluster can't be checked right now. Try again later, or pick a cluster of your own."
	f.sizeLab(t, content.LabResources{Memory: "4Gi"})
	pending, err := f.s.Start(ctx, f.u, "forge", "forge-101", "03-cluster-heat", StartOptions{Context: HostedContext})
	if err != nil || pending.State != PendingApproval {
		t.Fatalf("%+v %v", pending, err)
	}
	cs := f.s.Runners["cluster"].(ClusterLabRunner).Hosted.Kube.Client.(*fake.Clientset)
	cs.PrependReactor("list", "nodes", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New(`nodes is forbidden: User "system:serviceaccount:crucible:crucible" cannot list resource "nodes"`)
	})
	_, err = f.s.Start(ctx, f.other, "forge", "forge-101", "03-cluster-heat", StartOptions{Context: HostedContext})
	if !errors.Is(err, apperr.Unavailable) || !strings.HasPrefix(err.Error(), msg) || strings.Contains(err.Error(), "forbidden") {
		t.Fatalf("start: %v", err)
	}
	if _, err := f.s.Decide(ctx, f.leader, pending.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	if got := f.waitState(t, f.u, pending.ID, Failed); got.Error != msg {
		t.Fatalf("an approved lab's error: %q", got.Error)
	}
}

// A request waiting for an approver holds no slot; approving it takes one, and is refused while the cluster is full.
func TestHostedApprovalTakesASlot(t *testing.T) {
	f := hostedFx(t)
	ctx := context.Background()
	f.sizeLab(t, content.LabResources{Memory: "4Gi"}) // above the default: waits for an approver
	pending, err := f.s.Start(ctx, f.u, "forge", "forge-101", "03-cluster-heat", StartOptions{Context: HostedContext})
	if err != nil || pending.State != PendingApproval {
		t.Fatalf("%+v %v", pending, err)
	}
	f.sizeLab(t, content.LabResources{})
	for _, u := range []*auth.User{f.other, f.leader} { // two default labs fill both slots beside the request
		if v, err := f.s.Start(ctx, u, "forge", "forge-101", "03-cluster-heat", StartOptions{Context: HostedContext}); err != nil || v.State != Provisioning {
			t.Fatalf("a pending request must not hold a slot: %+v %v", v, err)
		}
	}
	_, err = f.s.Decide(ctx, f.leader, pending.ID, true, "")
	const want = "Crucible's cluster is full right now (2 labs running). Approve it again when a lab ends."
	if !errors.Is(err, apperr.Conflict) || !strings.HasPrefix(err.Error(), want) {
		t.Fatalf("approving into a full cluster: %v", err)
	}
	if v, _ := f.s.Get(ctx, f.u, pending.ID); v.State != PendingApproval {
		t.Fatalf("the refused request must stay pending: %s", v.State)
	}
	if _, err := f.s.DB.Exec(ctx, `UPDATE lab_instances SET state = 'failed' WHERE user_id = $1`, f.other.ID); err != nil {
		t.Fatal(err)
	}
	if st, err := f.s.Decide(ctx, f.leader, pending.ID, true, ""); err != nil || st != Provisioning {
		t.Fatalf("approving once a slot is free: %s %v", st, err)
	}
}

// An approval and a start racing for the last slot: exactly one gets it.
func TestHostedApprovalAndStartRaceForTheLastSlot(t *testing.T) {
	f := hostedFx(t)
	ctx := context.Background()
	f.sizeLab(t, content.LabResources{Memory: "4Gi"})
	pending, err := f.s.Start(ctx, f.u, "forge", "forge-101", "03-cluster-heat", StartOptions{Context: HostedContext})
	if err != nil || pending.State != PendingApproval {
		t.Fatalf("%+v %v", pending, err)
	}
	f.sizeLab(t, content.LabResources{})
	f.hostedRow(t, f.admin, "03-cluster-heat", Ready)
	var approveErr, startErr error
	var wg sync.WaitGroup
	gate := make(chan struct{})
	wg.Go(func() { <-gate; _, approveErr = f.s.Decide(ctx, f.leader, pending.ID, true, "") })
	wg.Go(func() {
		<-gate
		_, startErr = f.s.Start(ctx, f.other, "forge", "forge-101", "03-cluster-heat", StartOptions{Context: HostedContext})
	})
	close(gate)
	wg.Wait()
	if (approveErr == nil) == (startErr == nil) {
		t.Fatalf("exactly one may take the last slot: approve %v, start %v", approveErr, startErr)
	}
	for _, err := range []error{approveErr, startErr} {
		if err != nil && (!errors.Is(err, apperr.Conflict) || !strings.Contains(err.Error(), "Crucible's cluster is full right now (2 labs running).")) {
			t.Fatalf("the loser must be told the cluster is full: %v", err)
		}
	}
	var n int
	if err := f.s.DB.QueryRow(ctx, hostedCountSQL, HostedContext).Scan(&n); err != nil || n != 2 {
		t.Fatalf("slots held: %d %v", n, err)
	}
}

// A double click on the last slot gets the lab the first click started, not "full".
func TestHostedDoubleClickOnTheLastSlotGetsTheLab(t *testing.T) {
	f := hostedFx(t)
	ctx := context.Background()
	f.hostedRow(t, f.leader, "03-cluster-heat", Ready)
	for range 5 { // both clicks usually pass the "already has one" check before either inserts
		var wg sync.WaitGroup
		views := make([]*View, 2)
		errs := make([]error, 2)
		gate := make(chan struct{})
		for i := range 2 {
			wg.Go(func() {
				<-gate
				views[i], errs[i] = f.s.Start(ctx, f.u, "forge", "forge-101", "03-cluster-heat", StartOptions{Context: HostedContext})
			})
		}
		close(gate)
		wg.Wait()
		if errs[0] != nil || errs[1] != nil || views[0].ID != views[1].ID {
			t.Fatalf("a double click: %v %v", errs, views)
		}
		if _, err := f.s.DB.Exec(ctx, `UPDATE lab_instances SET state = 'failed' WHERE id = $1`, views[0].ID); err != nil {
			t.Fatal(err)
		}
	}
}

// A hosted lab gets 30 minutes of provisioning before the sweep calls it hung (it may take 25).
func TestHostedProvisionIsNotSweptAsHungEarly(t *testing.T) {
	f := hostedFx(t)
	ctx := context.Background()
	in := f.hostedRow(t, f.leader, "03-cluster-heat", Provisioning)
	if _, err := f.s.DB.Exec(ctx, `UPDATE lab_instances SET created_at = $2 WHERE id = $1`, in.ID, f.clk.Now().Add(-28*time.Minute)); err != nil {
		t.Fatal(err)
	}
	f.s.Sweep(ctx)
	if v, _ := f.s.Get(ctx, f.leader, in.ID); v.State != Provisioning {
		t.Fatalf("28 minutes is not hung: %s", v.State)
	}
	f.clk.Add(3 * time.Minute)
	f.s.Sweep(ctx)
	for range 300 {
		if v, _ := f.s.Get(ctx, f.leader, in.ID); v.State != Provisioning {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("31 minutes of provisioning is hung")
}
