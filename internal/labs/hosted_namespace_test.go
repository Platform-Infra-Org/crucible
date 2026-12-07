package labs

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"crucible/internal/apperr"
	"crucible/internal/auth"
	"crucible/internal/content"
)

const nsFullMsg = "Crucible's cluster is running as many namespace labs as it allows (2). Try again when one ends."

// isolate makes the fixture's cluster lab a namespace lab ("namespace") or a vCluster one ("").
func (f *fx) isolate(iso string) {
	f.s.Learn.State().Trainings["forge-101@abc"].Module("03-cluster-heat").Lab.Cluster.Isolation = iso
}

var fillers int

// kindRow is a hosted lab holding a slot of the given kind.
func (f *fx) kindRow(t *testing.T, iso string, st State) {
	t.Helper()
	fillers++ // one active lab per module and user: each filler row is its own module
	in := f.hostedRow(t, f.admin, fmt.Sprintf("filler-%d", fillers), st)
	if _, err := f.s.DB.Exec(context.Background(), `UPDATE lab_instances SET cluster_isolation = $2 WHERE id = $1`, in.ID, iso); err != nil {
		t.Fatal(err)
	}
}

func TestNamespaceLabsAndVClusterLabsAreCappedApart(t *testing.T) {
	f := hostedFx(t)
	ctx := context.Background()
	start := func() error {
		_, err := f.s.Start(ctx, f.u, "forge", "forge-101", "03-cluster-heat", StartOptions{Context: HostedContext})
		return err
	}
	// Two namespace labs fill the namespace cap; the vCluster slots are all free.
	f.kindRow(t, namespaceIsolation, Ready)
	f.kindRow(t, namespaceIsolation, Ready)
	f.isolate("namespace")
	if err := start(); !errors.Is(err, apperr.Conflict) || !strings.HasPrefix(err.Error(), nsFullMsg) {
		t.Fatalf("a third namespace lab: %v", err)
	}
	f.isolate("")
	if err := start(); err != nil {
		t.Fatalf("a vCluster lab beside full namespace slots: %v", err)
	}
}

func TestVClusterCapDoesNotBlockNamespaceLabs(t *testing.T) {
	f := hostedFx(t)
	ctx := context.Background()
	f.kindRow(t, vclusterIsolation, Ready)
	f.kindRow(t, "", Ready) // a row from before the column is a vCluster lab
	if _, err := f.s.Start(ctx, f.u, "forge", "forge-101", "03-cluster-heat", StartOptions{Context: HostedContext}); !errors.Is(err, apperr.Conflict) || !strings.HasPrefix(err.Error(), fullMsg) {
		t.Fatalf("a third vCluster lab: %v", err)
	}
	f.isolate("namespace")
	v, err := f.s.Start(ctx, f.u, "forge", "forge-101", "03-cluster-heat", StartOptions{Context: HostedContext})
	if err != nil || v.State != Provisioning {
		t.Fatalf("a namespace lab beside full vCluster slots: %+v %v", v, err)
	}
	var iso string
	if err := f.s.DB.QueryRow(ctx, `SELECT cluster_isolation FROM lab_instances WHERE id = $1`, v.ID).Scan(&iso); err != nil || iso != "namespace" {
		t.Fatalf("a started namespace lab records its kind: %q %v", iso, err)
	}
}

func TestNamespaceApprovalChecksItsOwnCap(t *testing.T) {
	f := hostedFx(t)
	ctx := context.Background()
	f.isolate("namespace")
	f.sizeLab(t, content.LabResources{Memory: "1Gi"}) // above the namespace default (512Mi): waits for an approver
	pending, err := f.s.Start(ctx, f.u, "forge", "forge-101", "03-cluster-heat", StartOptions{Context: HostedContext})
	if err != nil || pending.State != PendingApproval {
		t.Fatalf("%+v %v", pending, err)
	}
	f.kindRow(t, vclusterIsolation, Ready) // full vCluster slots do not matter
	f.kindRow(t, vclusterIsolation, Ready)
	f.kindRow(t, namespaceIsolation, Ready)
	f.kindRow(t, namespaceIsolation, Ready)
	_, err = f.s.Decide(ctx, f.leader, pending.ID, true, "")
	if want := strings.Replace(nsFullMsg, "Try again", "Approve it again", 1); !errors.Is(err, apperr.Conflict) || !strings.HasPrefix(err.Error(), want) {
		t.Fatalf("approving into a full namespace cap: %v", err)
	}
	if _, err := f.s.DB.Exec(ctx, `UPDATE lab_instances SET state = 'failed' WHERE cluster_isolation = 'namespace' AND state = 'ready'`); err != nil {
		t.Fatal(err)
	}
	if st, err := f.s.Decide(ctx, f.leader, pending.ID, true, ""); err != nil || st != Provisioning {
		t.Fatalf("approving beside full vCluster slots: %s %v", st, err)
	}
}

func TestNamespaceLastSlotGoesToExactlyOne(t *testing.T) {
	f := hostedFx(t)
	ctx := context.Background()
	f.isolate("namespace")
	f.kindRow(t, namespaceIsolation, Ready) // one of two left
	errs := make([]error, 2)
	var wg sync.WaitGroup
	gate := make(chan struct{})
	for i, user := range []*auth.User{f.u, f.other} {
		wg.Go(func() {
			<-gate
			_, errs[i] = f.s.Start(ctx, user, "forge", "forge-101", "03-cluster-heat", StartOptions{Context: HostedContext})
		})
	}
	close(gate)
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) {
		t.Fatalf("exactly one may take the last namespace slot: %v, %v", errs[0], errs[1])
	}
	var n int
	if err := f.s.DB.QueryRow(ctx, hostedKindCountSQL, HostedContext, namespaceIsolation).Scan(&n); err != nil || n != 2 {
		t.Fatalf("namespace slots held: %d %v", n, err)
	}
}

// Bedtime and the sweep end every hosted lab whatever its kind, so their count spans both.
func TestHostedCountSpansBothKinds(t *testing.T) {
	f := hostedFx(t)
	f.kindRow(t, vclusterIsolation, Ready)
	f.kindRow(t, namespaceIsolation, Ready)
	var n int
	if err := f.s.DB.QueryRow(context.Background(), hostedCountSQL, HostedContext).Scan(&n); err != nil || n != 2 {
		t.Fatalf("all hosted labs: %d %v", n, err)
	}
}
