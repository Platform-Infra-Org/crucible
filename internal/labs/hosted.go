package labs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/netip"
	"slices"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/remotecommand"

	ap "crucible/internal/agentproto"
	"crucible/internal/clusterlab"
	"crucible/internal/content"
)

// HostedClusterRunner runs runtime: cluster labs on Crucible's own cluster, each in a vCluster inside lab-<id>
// (spec 2026-12-01 §1–2). The toolbox pod there runs the same chart script the laptop agent runs, against the
// vCluster; terminals and scripts exec into its toolbox container.
type HostedClusterRunner struct {
	Kube    *ClusterRunner
	Toolbox string // CRUCIBLE_TOOLBOX_IMAGE
}

var _ Runner = (*HostedClusterRunner)(nil)
var _ labProvisioner = (*HostedClusterRunner)(nil)

// Available: the cluster is always there; capacity is checked when the pods are scheduled.
func (h *HostedClusterRunner) Available(*Instance) error { return nil }

func (h *HostedClusterRunner) Provision(context.Context, *Instance, []byte, string) error {
	return errors.New("cluster labs provision through ProvisionLab")
}

// ProvisionLab creates lab-<id> and its policies, installs the vCluster, starts the toolbox, then unpacks the
// bundle there and installs the lab's charts into the vCluster. Run once per lab: a failure ends the lab.
func (h *HostedClusterRunner) ProvisionLab(ctx context.Context, inst *Instance, lab *content.Lab) error {
	if !validLabID(inst.ID) || lab.Cluster == nil {
		return errors.New("invalid lab id or not a cluster lab")
	}
	spec := clusterSpec(lab, HostedContext, h.Toolbox)
	if err := clusterlab.CheckSpec(spec); err != nil {
		return err
	}
	bundle, err := Bundle(lab.Dir, "cluster")
	if err != nil {
		return err
	}
	api, err := h.apiAddress(ctx)
	if err != nil {
		return err
	}
	o, err := newHostedObjects(inst.ID, h.Toolbox, api, clusterlab.Releases(spec), ResourcesOf(lab))
	if err != nil {
		return err
	}
	cs, ns := h.Kube.Client, o.Namespace.Name
	core := cs.CoreV1()
	// step creates one object, named in its error; one that already exists is left as it is.
	type step struct {
		what   string
		create func() error
	}
	create := func(steps ...step) error {
		for _, s := range steps {
			if err := s.create(); err != nil && !apierrors.IsAlreadyExists(err) {
				return fmt.Errorf("creating %s: %w", s.what, err)
			}
		}
		return nil
	}
	mo := metav1.CreateOptions{}
	if err := create(
		step{"namespace " + ns, func() error { _, err := core.Namespaces().Create(ctx, o.Namespace, mo); return err }},
		step{"resource quota " + o.Quota.Name, func() error { _, err := core.ResourceQuotas(ns).Create(ctx, o.Quota, mo); return err }},
		step{"resource quota " + o.Reserved.Name, func() error { _, err := core.ResourceQuotas(ns).Create(ctx, o.Reserved, mo); return err }},
		step{"limit range " + o.Limits.Name, func() error { _, err := core.LimitRanges(ns).Create(ctx, o.Limits, mo); return err }},
		step{"network policy " + o.Network.Name, func() error {
			_, err := cs.NetworkingV1().NetworkPolicies(ns).Create(ctx, o.Network, mo)
			return err
		}},
		step{"network policy " + o.ControlAPI.Name, func() error {
			_, err := cs.NetworkingV1().NetworkPolicies(ns).Create(ctx, o.ControlAPI, mo)
			return err
		}},
		step{"service account " + o.InstallerSA.Name, func() error { _, err := core.ServiceAccounts(ns).Create(ctx, o.InstallerSA, mo); return err }},
		step{"role binding " + o.InstallerBinding.Name, func() error {
			_, err := cs.RbacV1().RoleBindings(ns).Create(ctx, o.InstallerBinding, mo)
			return err
		}},
		step{"pod " + o.Installer.Name, func() error { _, err := core.Pods(ns).Create(ctx, o.Installer, mo); return err }},
	); err != nil {
		return err
	}
	ok, msg, err := h.Kube.waitDone(ctx, ns, installerName)
	if err != nil {
		return fmt.Errorf("installing the virtual cluster: %w", err)
	}
	if !ok {
		return fmt.Errorf("installing the virtual cluster: %s", tailOf([]byte(msg)))
	}
	if err := create(step{"pod " + o.Toolbox.Name, func() error { _, err := core.Pods(ns).Create(ctx, o.Toolbox, mo); return err }}); err != nil {
		return err
	}
	if err := h.Kube.waitReady(ctx, ns); err != nil {
		return err
	}

	if out, err := h.exec(ctx, ns, bytes.NewReader(bundle), nil, "tar", "xzf", "-", "-C", "/lab"); err != nil {
		return fmt.Errorf("unpacking the lab: %w: %s", err, tailOf(out))
	}
	labNS := clusterlab.Namespace(inst.ID)
	if out, err := h.exec(ctx, ns, nil, nil, "sh", "-c", clusterlab.NamespaceScript(inst.ID)); err != nil {
		return fmt.Errorf("creating namespace %s: %w: %s", labNS, err, tailOf(out))
	}
	for _, ch := range spec.Charts {
		rendered := &manifests{}
		out, err := h.exec(ctx, ns, nil, rendered, "sh", "-c", clusterlab.RenderScript(ch, labNS))
		if rendered.over {
			return fmt.Errorf("chart %s renders more than %d MiB of manifests", ch.Name, maxManifests>>20)
		}
		if err != nil {
			return fmt.Errorf("rendering chart %s: %w: %s", ch.Name, err, tailOf(out))
		}
		if err := clusterlab.CheckRendered(ch.Name, rendered.Bytes(), spec.ClusterWide); err != nil {
			return err
		}
		if out, err := h.exec(ctx, ns, nil, nil, "sh", "-c", clusterlab.InstallScript(ch, labNS)); err != nil {
			return fmt.Errorf("installing chart %s: %w: %s", ch.Name, err, tailOf(out))
		}
	}
	return nil
}

var errNoAPIAddress = errors.New("hosted cluster labs: cannot read the Kubernetes API address")

// apiAddress is the host API endpoint the lab's control pods may reach: the first IPv4 address of default/kubernetes,
// with its https port (the lab's policy is IPv4 only).
func (h *HostedClusterRunner) apiAddress(ctx context.Context) (netip.AddrPort, error) {
	ep, err := h.Kube.Client.CoreV1().Endpoints("default").Get(ctx, "kubernetes", metav1.GetOptions{})
	if err != nil {
		return netip.AddrPort{}, fmt.Errorf("%w: %v", errNoAPIAddress, err)
	}
	for _, s := range ep.Subsets {
		for _, p := range s.Ports {
			if p.Name != "https" {
				continue
			}
			for _, addr := range s.Addresses {
				if a, err := netip.ParseAddr(addr.IP); err == nil && a.Unmap().Is4() {
					return netip.AddrPortFrom(a.Unmap(), uint16(p.Port)), nil
				}
			}
		}
	}
	return netip.AddrPort{}, errNoAPIAddress
}

// exec runs cmd in the toolbox container. stdout goes to out, or with stderr into the returned tail when out is nil.
func (h *HostedClusterRunner) exec(ctx context.Context, ns string, stdin io.Reader, out io.Writer, cmd ...string) ([]byte, error) {
	tail := &ap.Capped{}
	if out == nil {
		out = tail
	}
	err := h.Kube.execFn()(ctx, ns, labPod, toolboxContainer, cmd, remotecommand.StreamOptions{Stdin: stdin, Stdout: out, Stderr: tail})
	return tail.Bytes(), err
}

// maxManifests bounds a chart's rendered manifests in memory. A chart past it is refused, never checked in part.
const maxManifests = 16 << 20

type manifests struct {
	bytes.Buffer
	over bool
}

func (m *manifests) Write(p []byte) (int, error) {
	if m.Len()+len(p) > maxManifests {
		m.over = true
		return 0, errors.New("too many manifests")
	}
	return m.Buffer.Write(p)
}

func (h *HostedClusterRunner) Destroy(ctx context.Context, inst *Instance) error {
	return h.Kube.Destroy(ctx, inst)
}

// RunScript runs a check or setup in the toolbox, as ClusterRunner.RunScript does in a compose service.
func (h *HostedClusterRunner) RunScript(ctx context.Context, inst *Instance, s ScriptSpec) (ScriptResult, error) {
	if !validLabID(inst.ID) || s.Service != content.ToolboxService {
		return ScriptResult{}, errors.New("invalid lab id or service")
	}
	cmd := []string{"env"}
	for _, k := range slices.Sorted(maps.Keys(s.Env)) {
		cmd = append(cmd, k+"="+s.Env[k])
	}
	return h.Kube.runScript(ctx, labNamespace(inst.ID), toolboxContainer, append(cmd, "bash", "-s"), s)
}

func (h *HostedClusterRunner) OpenPTY(ctx context.Context, inst *Instance, service string, cols, rows int) (PTY, error) {
	if !validLabID(inst.ID) || service != content.ToolboxService {
		return nil, errors.New("invalid lab id or service")
	}
	return h.Kube.openPTY(ctx, labNamespace(inst.ID), toolboxContainer, []string{"bash", "-l"}, cols, rows), nil
}
