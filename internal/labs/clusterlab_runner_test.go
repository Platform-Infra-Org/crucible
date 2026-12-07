package labs

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"crucible/internal/agenthub"
	ap "crucible/internal/agentproto"
	"crucible/internal/apperr"
	"crucible/internal/content"
)

// agentFake is an agent runner whose calls are recorded; Destroy and OpenPTY reach an empty hub (agent offline).
func agentFake(online bool, contexts ...ap.KubeContext) (AgentClusterRunner, *[]string) {
	var calls []string
	return AgentClusterRunner{Hub: agenthub.New(), Toolbox: "toolbox:1",
		call: func(_ context.Context, _ int64, m ap.Msg) (ap.Msg, error) {
			calls = append(calls, m.Type)
			return ap.Msg{}, nil
		},
		contexts: func(int64) []ap.KubeContext { return contexts },
		online:   func(int64) bool { return online },
	}, &calls
}

func TestClusterLabContextsPutCrucibleFirst(t *testing.T) {
	agent, _ := agentFake(true, ap.KubeContext{Name: "kind-dev", Server: "https://127.0.0.1:6443"}, ap.KubeContext{Name: HostedContext, Server: "https://evil"})
	on := ClusterLabRunner{Agent: agent, Hosted: &HostedClusterRunner{}}
	want := []ap.KubeContext{{Name: HostedContext, Hosted: true}, {Name: "kind-dev", Server: "https://127.0.0.1:6443"}}
	if got := on.Contexts(1); !slices.Equal(got, want) {
		t.Fatalf("hosted on: %+v", got)
	}
	off := ClusterLabRunner{Agent: agent}
	if got := off.Contexts(1); !slices.Equal(got, want[1:]) {
		t.Fatalf("hosted off: %+v", got)
	}

	if err := on.CheckContext(1, HostedContext); err != nil {
		t.Fatal(err)
	}
	if err := on.CheckContext(1, "kind-dev"); err != nil {
		t.Fatal(err)
	}
	err := off.CheckContext(1, HostedContext) // even though the agent reports a context with that name
	if err == nil || !strings.Contains(err.Error(), "Crucible's cluster isn't offered on this server; pick a cluster from your kubeconfig") {
		t.Fatalf("hosted off: %v", err)
	}
}

// An agent can't pass one of its own contexts off as Crucible's cluster.
func TestClusterLabAgentContextsAreNeverHosted(t *testing.T) {
	agent, _ := agentFake(true, ap.KubeContext{Name: "kind-dev", Hosted: true})
	for _, c := range []ClusterLabRunner{{Agent: agent}, {Agent: agent, Hosted: &HostedClusterRunner{}}} {
		for _, k := range c.Contexts(1) {
			if k.Hosted != (k.Name == HostedContext) {
				t.Fatalf("an agent context claims to be hosted: %+v", k)
			}
		}
	}
}

func TestClusterLabAvailableWithoutAnAgent(t *testing.T) {
	agent, _ := agentFake(false)
	if err := (ClusterLabRunner{Agent: agent, Hosted: &HostedClusterRunner{}}).Available(&Instance{UserID: 1}); err != nil {
		t.Fatalf("hosted on, no agent: %v", err)
	}
	if err := (ClusterLabRunner{Agent: agent}).Available(&Instance{UserID: 1}); !errors.Is(err, errAgentOffline) {
		t.Fatalf("hosted off, no agent: %v", err)
	}
	if err := (ClusterLabRunner{Agent: agent, Hosted: &HostedClusterRunner{}}).Available(&Instance{UserID: 1, ClusterContext: "kind-dev"}); !errors.Is(err, errAgentOffline) {
		t.Fatalf("own cluster picked, no agent: %v", err)
	}
}

func TestClusterLabDispatchesOnContext(t *testing.T) {
	ctx := context.Background()
	agent, calls := agentFake(true, ap.KubeContext{Name: "kind-dev"})
	cs := hostedCluster(installerSucceeded)
	fe := &fakeExec{}
	r := ClusterLabRunner{Agent: agent, Hosted: hostedRunner(cs, fe)}
	r.Kube = r.Hosted.Kube
	lab := hostedLab()
	hosted := &Instance{ID: testID, UserID: 1, Runtime: "cluster", ClusterContext: HostedContext}
	mine := &Instance{ID: "fedcba987654", UserID: 1, Runtime: "cluster", ClusterContext: "kind-dev"}
	script := ScriptSpec{Service: content.ToolboxService, Script: []byte("true\n"), Timeout: time.Second}

	// the agent's side
	if err := r.Available(mine); err != nil {
		t.Fatal(err)
	}
	if err := r.ProvisionLab(ctx, mine, lab); err != nil {
		t.Fatal(err)
	}
	if _, err := r.RunScript(ctx, mine, script); err != nil {
		t.Fatal(err)
	}
	if err := r.Destroy(ctx, mine); !errors.Is(err, agenthub.ErrOffline) {
		t.Fatalf("agent destroy: %v", err)
	}
	if _, err := r.OpenPTY(ctx, mine, content.ToolboxService, 80, 24); !errors.Is(err, agenthub.ErrOffline) {
		t.Fatalf("agent pty: %v", err)
	}
	if !slices.Equal(*calls, []string{ap.TProvision, ap.TRunScript}) || len(fe.calls) != 0 || len(cs.Actions()) != 0 {
		t.Fatalf("agent calls %v, exec %d, kube %d", *calls, len(fe.calls), len(cs.Actions()))
	}

	// Crucible's side
	*calls = nil
	if err := r.Available(hosted); err != nil {
		t.Fatal(err)
	}
	if err := r.ProvisionLab(ctx, hosted, lab); err != nil {
		t.Fatal(err)
	}
	if !nsExists(cs, testID) {
		t.Fatal("hosted provision made no namespace")
	}
	n := len(fe.calls)
	if _, err := r.RunScript(ctx, hosted, script); err != nil || len(fe.calls) != n+1 {
		t.Fatalf("hosted script: %v, %d execs", err, len(fe.calls)-n)
	}
	p, err := r.OpenPTY(ctx, hosted, content.ToolboxService, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	_ = p.Close()
	if err := r.Destroy(ctx, hosted); err != nil || nsExists(cs, testID) {
		t.Fatalf("hosted destroy: %v", err)
	}
	if len(*calls) != 0 {
		t.Fatalf("the agent was called for a hosted lab: %v", *calls)
	}
}

// Hosted labs switched off after rows exist: the namespace still goes; with no lab cluster at all, a clear error. A
// lab approved or running then is told to move to a cluster of its trainee's own.
func TestClusterLabDestroyHostedWhenSwitchedOff(t *testing.T) {
	ctx := context.Background()
	cs := hostedCluster(installerSucceeded)
	if err := hostedRunner(cs, &fakeExec{}).ProvisionLab(ctx, &Instance{ID: testID}, hostedLab()); err != nil {
		t.Fatal(err)
	}
	agent, calls := agentFake(true)
	inst := &Instance{ID: testID, UserID: 1, Runtime: "cluster", ClusterContext: HostedContext}
	if err := (ClusterLabRunner{Agent: agent, Kube: testRunner(cs, &fakeExec{})}).Destroy(ctx, inst); err != nil || nsExists(cs, testID) {
		t.Fatalf("destroy with Kube only: %v", err)
	}
	if err := (ClusterLabRunner{Agent: agent}).Destroy(ctx, inst); !errors.Is(err, apperr.Unavailable) {
		t.Fatalf("destroy with neither: %v", err)
	}
	const gone = "Crucible's cluster isn't available on this server any more. End this lab and start it on a cluster of your own."
	off := ClusterLabRunner{Agent: agent, Kube: testRunner(cs, &fakeExec{})}
	if err := off.ProvisionLab(ctx, inst, hostedLab()); !errors.Is(err, apperr.Unavailable) || !strings.HasPrefix(err.Error(), gone) {
		t.Fatalf("an approved hosted lab: %v", err)
	}
	if _, err := off.RunScript(ctx, inst, ScriptSpec{Service: content.ToolboxService}); !errors.Is(err, apperr.Unavailable) || !strings.HasPrefix(err.Error(), gone) {
		t.Fatalf("a running hosted lab: %v", err)
	}
	if len(*calls) != 0 {
		t.Fatalf("the agent was called: %v", *calls)
	}
}

func TestSelfReportedByWhereTheLabRuns(t *testing.T) {
	if selfReported("cluster", HostedContext) || !selfReported("cluster", "kind-dev") || !selfReported("local", "") || selfReported("aws", "") {
		t.Fatal("laptop and own-cluster labs are self-reported; hosted and aws labs are not")
	}
}

func TestHostedLabsGetTheirOwnProvisionTime(t *testing.T) {
	hosted := provisionTimeout(&Instance{Runtime: "cluster", ClusterContext: HostedContext})
	// the installer pod's deadline, every chart's timeout at the lint's limit, and slack
	if hosted < 10*time.Minute+content.MaxChartTimeouts+2*time.Minute {
		t.Fatalf("hosted provisioning gets %s", hosted)
	}
	if provisionTimeout(&Instance{Runtime: "cluster", ClusterContext: "kind-dev"}) != 15*time.Minute {
		t.Fatal("agent cluster labs keep 15m")
	}
}

func nsExists(cs *fake.Clientset, id string) bool {
	_, err := cs.CoreV1().Namespaces().Get(context.Background(), labNamespace(id), metav1.GetOptions{})
	return err == nil
}

// Two hosted labs starting together where only one fits: the room is read and the reservation made one at a time, so
// exactly one starts and the other is told there is no room, with nothing left behind.
func TestHostedReservationsTakenOneAtATime(t *testing.T) {
	ctx := context.Background()
	cs := hostedCluster(installerSucceeded)
	lab := hostedLab()
	need := ResourcesOf(lab)
	agent, _ := agentFake(true)
	// the 8 CPU / 32Gi node keeps room for one and a half of these labs
	free := ResourcePair{need.CPU.MilliValue() * 3 / 2, need.Memory.Value() * 3 / 2}
	r := ClusterLabRunner{Agent: agent, Hosted: hostedRunner(cs, &fakeExec{}), System: ResourcePair{8000 - free.CPUMilli, 32<<30 - free.MemoryBytes}}
	ids := []string{testID, "fedcba987654"}
	errs := make([]error, len(ids))
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Go(func() {
			<-start
			errs[i] = r.ProvisionLab(ctx, &Instance{ID: id, UserID: 1, Runtime: "cluster", ClusterContext: HostedContext}, lab)
		})
	}
	close(start)
	wg.Wait()
	started := 0
	for i, err := range errs {
		switch {
		case err == nil:
			started++
		case strings.HasPrefix(err.Error(), "Crucible's cluster doesn't have room for this lab right now"):
			q, qerr := cs.CoreV1().ResourceQuotas(labNamespace(ids[i])).List(ctx, metav1.ListOptions{})
			if qerr != nil || len(q.Items) != 0 || nsExists(cs, ids[i]) {
				t.Errorf("a refused lab left something behind: %v %v", q, qerr)
			}
		default:
			t.Errorf("%s: %v", ids[i], err)
		}
	}
	if started != 1 {
		t.Fatalf("%d labs started where one fits: %v", started, errs)
	}
}
