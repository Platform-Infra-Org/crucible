package labs

import (
	"context"
	"errors"
	"log/slog"
	"sync"

	ap "crucible/internal/agentproto"
	"crucible/internal/apperr"
	"crucible/internal/content"
)

// ClusterLabRunner runs runtime: cluster labs where the trainee picked: Crucible's cluster (the reserved context
// crucible-hosted, in a vCluster) or a cluster of their own through the laptop agent (spec 2026-12-01 §2).
type ClusterLabRunner struct {
	Agent  AgentClusterRunner
	Hosted *HostedClusterRunner // nil: Crucible's cluster isn't offered
	Kube   *ClusterRunner       // the lab cluster, when there is one: ends hosted labs even after hosted is switched off
	// MaxHosted is how many hosted labs may run at once (CRUCIBLE_HOSTED_CLUSTER_MAX_LABS); 0 means DefaultMaxHosted.
	MaxHosted int
	// MaxNamespaceHosted is the same for namespace labs (CRUCIBLE_HOSTED_CLUSTER_MAX_NAMESPACE_LABS); 0 means DefaultMaxNamespaceHosted.
	MaxNamespaceHosted int
	// Ceiling is the most one hosted lab may ask for (CRUCIBLE_HOSTED_CLUSTER_MAX_LAB); zero means DefaultCeiling.
	Ceiling Resources
	// System is what k3s's own pods hold, kept out of the room for labs (CRUCIBLE_HOSTED_CLUSTER_SYSTEM_RESERVE).
	System ResourcePair
	// CrucibleNamespace is where Crucible's own pods run; their requests are kept out of the room for labs.
	CrucibleNamespace string
}

// DefaultMaxHosted: three default labs (750m each) fit beside k3s and Crucible on the default 4 vCPU node.
const DefaultMaxHosted = 3

// DefaultMaxNamespaceHosted: a namespace lab runs no API server of its own, so more of them fit.
const DefaultMaxNamespaceHosted = 8

// maxFor is the cap of one kind of hosted lab (isolation vclusterIsolation or namespaceIsolation).
func (c ClusterLabRunner) maxFor(isolation string) int {
	if isolation == namespaceIsolation {
		if c.MaxNamespaceHosted > 0 {
			return c.MaxNamespaceHosted
		}
		return DefaultMaxNamespaceHosted
	}
	return c.maxHosted()
}

func (c ClusterLabRunner) maxHosted() int {
	if c.MaxHosted > 0 {
		return c.MaxHosted
	}
	return DefaultMaxHosted
}

func (c ClusterLabRunner) ceiling() Resources {
	if c.Ceiling.Pods == 0 {
		return DefaultCeiling()
	}
	return c.Ceiling
}

// capacity reads Crucible's cluster now; HostedRunning and HostedMax are left to the caller, which has the database.
func (c ClusterLabRunner) capacity(ctx context.Context) (Capacity, error) {
	ns := c.CrucibleNamespace
	if ns == "" {
		ns = "crucible" // never "": that would list the pods of every namespace
	}
	return c.Hosted.Kube.Capacity(ctx, ns, c.System)
}

// roomUnreadMsg is what a trainee is told when Crucible's cluster can't be read; the cause is logged, never shown.
const roomUnreadMsg = "Crucible's cluster can't be checked right now. Try again later, or pick a cluster of your own."

// room says in plain words why a hosted lab can't start now: it asks for more than one lab may have, or its
// reservation is more than the cluster has free. "" when it can. err: the cluster couldn't be read (Unavailable, plain).
func (c ClusterLabRunner) room(ctx context.Context, lab *content.Lab) (string, error) {
	r := ResourcesOf(lab)
	if err := CheckCeiling(r, c.ceiling()); err != nil {
		return err.Error(), nil
	}
	capa, err := c.capacity(ctx)
	if err != nil {
		slog.Warn("reading Crucible's cluster failed", "err", err)
		return "", apperr.Wrap(apperr.Unavailable, roomUnreadMsg)
	}
	if err := CheckFit(r, capa); err != nil {
		return err.Error(), nil
	}
	return "", nil
}

var _ Runner = ClusterLabRunner{}
var _ labProvisioner = ClusterLabRunner{}
var _ contextRunner = ClusterLabRunner{}

func isHosted(inst *Instance) bool { return inst.ClusterContext == HostedContext }

// runner is where inst runs. A hosted lab on a server that no longer offers it is unavailable.
func (c ClusterLabRunner) runner(inst *Instance) (Runner, error) {
	if !isHosted(inst) {
		return c.Agent, nil
	}
	if c.Hosted == nil {
		return nil, errHostedGone
	}
	return c.Hosted, nil
}

// errNoHosted: a pick of Crucible's cluster on a server that doesn't offer it. errHostedGone: a hosted lab approved or
// running when the server stopped offering it.
var (
	errNoHosted   = apperr.Wrap(apperr.Invalid, "Crucible's cluster isn't offered on this server; pick a cluster from your kubeconfig")
	errHostedGone = apperr.Wrap(apperr.Unavailable, "Crucible's cluster isn't available on this server any more. End this lab and start it on a cluster of your own.")
)

// Contexts lists Crucible's cluster first when it is offered, then the agent's contexts. An agent context named like
// the reserved one is hidden, and none is ever marked hosted, so a pick of crucible-hosted always means Crucible's
// cluster.
func (c ClusterLabRunner) Contexts(userID int64) []ap.KubeContext {
	var out []ap.KubeContext
	if c.Hosted != nil {
		out = append(out, ap.KubeContext{Name: HostedContext, Hosted: true})
	}
	for _, k := range c.Agent.Contexts(userID) {
		if k.Name != HostedContext {
			k.Hosted = false // only the server offers Crucible's cluster
			out = append(out, k)
		}
	}
	return out
}

func (c ClusterLabRunner) CheckContext(userID int64, name string) error {
	if name != HostedContext {
		return c.Agent.CheckContext(userID, name)
	}
	if c.Hosted == nil {
		return errNoHosted
	}
	return nil
}

// Available: before a pick (no context yet) a lab can start when Crucible's cluster is offered, agent or not.
func (c ClusterLabRunner) Available(inst *Instance) error {
	if inst.ClusterContext == "" && c.Hosted != nil {
		return nil
	}
	r, err := c.runner(inst)
	if err != nil {
		return err
	}
	return r.Available(inst)
}

func (c ClusterLabRunner) ProvisionLab(ctx context.Context, inst *Instance, lab *content.Lab) error {
	if !isHosted(inst) {
		return c.Agent.ProvisionLab(ctx, inst, lab)
	}
	if c.Hosted == nil {
		return errHostedGone
	}
	// checked at start too; again here, as an approved lab's room may have gone while it waited. The room is read and
	// the reservation taken one lab at a time (spec 2026-12-06 §1.3).
	reserveMu.Lock()
	reserved := sync.OnceFunc(reserveMu.Unlock)
	defer reserved()
	why, err := c.room(ctx, lab)
	if err != nil {
		why = roomUnreadMsg // the lab's error is shown as is: no kind suffix
	}
	if why != "" {
		return errors.New(why)
	}
	return c.Hosted.provisionLab(ctx, inst, lab, reserved)
}

// reserveMu is held from reading the room until the lab's lab-quota exists, so two labs starting together never both
// count the same free room. ponytail: one process-wide lock (one replica); hold it in the database if that changes.
var reserveMu sync.Mutex

func (c ClusterLabRunner) Provision(ctx context.Context, inst *Instance, bundle []byte, compose string) error {
	return c.Agent.Provision(ctx, inst, bundle, compose) // refuses: cluster labs provision through ProvisionLab
}

// Destroy ends a hosted lab by deleting its namespace, through the lab cluster when hosted labs are switched off.
func (c ClusterLabRunner) Destroy(ctx context.Context, inst *Instance) error {
	switch {
	case !isHosted(inst):
		return c.Agent.Destroy(ctx, inst)
	case c.Hosted != nil:
		return c.Hosted.Destroy(ctx, inst)
	case c.Kube != nil:
		return c.Kube.Destroy(ctx, inst)
	}
	return apperr.Wrap(apperr.Unavailable, "this lab ran on Crucible's cluster, which this server no longer reaches")
}

func (c ClusterLabRunner) RunScript(ctx context.Context, inst *Instance, s ScriptSpec) (ScriptResult, error) {
	r, err := c.runner(inst)
	if err != nil {
		return ScriptResult{}, err
	}
	return r.RunScript(ctx, inst, s)
}

func (c ClusterLabRunner) OpenPTY(ctx context.Context, inst *Instance, service string, cols, rows int) (PTY, error) {
	r, err := c.runner(inst)
	if err != nil {
		return nil, err
	}
	return r.OpenPTY(ctx, inst, service, cols, rows)
}
