package labs

import (
	"context"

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
}

// DefaultMaxHosted: about 3 GiB of requests per lab fits three beside Crucible on the default 16 GiB node.
const DefaultMaxHosted = 3

func (c ClusterLabRunner) maxHosted() int {
	if c.MaxHosted > 0 {
		return c.MaxHosted
	}
	return DefaultMaxHosted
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
		return nil, errNoHosted
	}
	return c.Hosted, nil
}

var errNoHosted = apperr.Wrap(apperr.Invalid, "Crucible's cluster isn't offered on this server; pick a cluster from your kubeconfig")

// Contexts lists Crucible's cluster first when it is offered, then the agent's contexts. An agent context named like
// the reserved one is hidden, so a pick of crucible-hosted always means Crucible's cluster.
func (c ClusterLabRunner) Contexts(userID int64) []ap.KubeContext {
	var out []ap.KubeContext
	if c.Hosted != nil {
		out = append(out, ap.KubeContext{Name: HostedContext, Hosted: true})
	}
	for _, k := range c.Agent.Contexts(userID) {
		if k.Name != HostedContext {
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
		return errNoHosted
	}
	return c.Hosted.ProvisionLab(ctx, inst, lab)
}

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
