package labs

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	ap "crucible/internal/agentproto"
	"crucible/internal/apperr"
	"crucible/internal/auth"
)

const fullMsg = "Crucible's cluster is full right now (2 labs running). Try again later, or pick a cluster of your own."

// hostedFx is a service whose cluster labs run on Crucible's cluster (at most two at once) or on the trainee's own
// kind-dev. Hosted installs never finish, so a started hosted lab stays provisioning until the test ends; trainee and
// senior may both start the cluster lab.
func hostedFx(t *testing.T) *fx {
	t.Helper()
	f := setup(t, true)
	f.completeFirstLab(t)
	ctx := context.Background()
	p := f.plat.Teams["forge"].Programs["forge-101"]
	p.Access.Participants = append(p.Access.Participants, f.other.Email)
	f.plat.Resolve()
	for _, it := range [][2]string{{"01-welcome", "how-we-work"}, {"01-welcome", "quiz"}, {"02-first-lab", "before-the-lab"}, {"02-first-lab", "lab"}} {
		if err := f.s.Learn.SetItem(ctx, f.other.ID, "forge", "forge-101", it[0], it[1], "complete", 1); err != nil {
			t.Fatal(err)
		}
	}
	agent, _ := agentFake(true, ap.KubeContext{Name: "kind-dev"})
	cs := hostedCluster(func(*corev1.Pod) {}) // the installer never finishes
	f.s.Runners["cluster"] = ClusterLabRunner{Agent: agent, Hosted: hostedRunner(cs, &fakeExec{}), MaxHosted: 2}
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
