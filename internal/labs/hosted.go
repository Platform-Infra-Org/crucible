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
	"strings"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/remotecommand"

	ap "crucible/internal/agentproto"
	"crucible/internal/clusterlab"
	"crucible/internal/content"
)

// HostedClusterRunner runs runtime: cluster labs on Crucible's own cluster, each in lab-<id>: in a vCluster there
// (spec 2026-12-01 §1–2), or straight in the namespace for isolation: namespace (spec 2026-12-06 §1). The toolbox pod
// there runs the same chart scripts the laptop agent runs; terminals and scripts exec into its toolbox container.
type HostedClusterRunner struct {
	Kube    *ClusterRunner
	Toolbox string // CRUCIBLE_TOOLBOX_IMAGE
	// Web is lab web's configuration (off when zero); Dynamic creates its routes and middleware, set when Web is on.
	Web     LabWebConfig
	Dynamic dynamic.Interface
}

var _ Runner = (*HostedClusterRunner)(nil)
var _ labProvisioner = (*HostedClusterRunner)(nil)

// Available: the cluster is always there; capacity is checked when the pods are scheduled.
func (h *HostedClusterRunner) Available(*Instance) error { return nil }

func (h *HostedClusterRunner) Provision(context.Context, *Instance, []byte, string) error {
	return errors.New("cluster labs provision through ProvisionLab")
}

// ProvisionLab creates lab-<id> and its policies, installs the vCluster (or, for a namespace lab, the lab's own
// account), starts the toolbox, then unpacks the bundle there and installs the lab's charts. Run once per lab: a
// failure ends the lab.
func (h *HostedClusterRunner) ProvisionLab(ctx context.Context, inst *Instance, lab *content.Lab) error {
	return h.provisionLab(ctx, inst, lab, func() {})
}

// provisionLab calls reserved once the lab's lab-quota exists: from then on the room counts its reservation.
func (h *HostedClusterRunner) provisionLab(ctx context.Context, inst *Instance, lab *content.Lab, reserved func()) error {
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
	cs, ns, res, releases := h.Kube.Client, labNamespace(inst.ID), ResourcesOf(lab), clusterlab.Releases(spec)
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
	web := h.Web.On() && len(lab.Cluster.Web) > 0
	fence := func(f labFence) []step {
		if web {
			f.Namespace.Labels[labWebLabel] = "true" // the Gateway admits this namespace's routes
		}
		return []step{
			{"namespace " + ns, func() error { _, err := core.Namespaces().Create(ctx, f.Namespace, mo); return err }},
			{"resource quota " + f.Quota.Name, func() error { _, err := core.ResourceQuotas(ns).Create(ctx, f.Quota, mo); return err }},
			{"reservation", func() error { reserved(); return nil }},
			{"resource quota " + f.Reserved.Name, func() error { _, err := core.ResourceQuotas(ns).Create(ctx, f.Reserved, mo); return err }},
			{"limit range " + f.Limits.Name, func() error { _, err := core.LimitRanges(ns).Create(ctx, f.Limits, mo); return err }},
			{"network policy " + f.Network.Name, func() error {
				_, err := cs.NetworkingV1().NetworkPolicies(ns).Create(ctx, f.Network, mo)
				return err
			}},
			{"network policy " + f.ControlAPI.Name, func() error {
				_, err := cs.NetworkingV1().NetworkPolicies(ns).Create(ctx, f.ControlAPI, mo)
				return err
			}},
		}
	}
	account := func(sa *corev1.ServiceAccount, b *rbacv1.RoleBinding) []step {
		return []step{
			{"service account " + sa.Name, func() error { _, err := core.ServiceAccounts(ns).Create(ctx, sa, mo); return err }},
			{"role binding " + b.Name, func() error { _, err := cs.RbacV1().RoleBindings(ns).Create(ctx, b, mo); return err }},
		}
	}
	pod := func(p *corev1.Pod) step {
		return step{"pod " + p.Name, func() error { _, err := core.Pods(ns).Create(ctx, p, mo); return err }}
	}

	namespaceOnly := lab.Cluster.NamespaceOnly()
	if namespaceOnly {
		o, err := newNamespaceObjects(inst.ID, h.Toolbox, api, releases, res)
		if err != nil {
			return err
		}
		if err := create(slices.Concat(fence(o.labFence), account(o.SA, o.Binding), []step{pod(o.Toolbox)})...); err != nil {
			return err
		}
	} else {
		o, err := newHostedObjects(inst.ID, h.Toolbox, api, releases, res)
		if err != nil {
			return err
		}
		if err := create(slices.Concat(fence(o.labFence), account(o.InstallerSA, o.InstallerBinding), []step{pod(o.Installer)})...); err != nil {
			return err
		}
		ok, msg, err := h.Kube.waitDone(ctx, ns, installerName)
		if err != nil {
			return fmt.Errorf("installing the virtual cluster: %w", err)
		}
		if !ok {
			return fmt.Errorf("installing the virtual cluster: %s", tailOf([]byte(msg)))
		}
		if err := create(pod(o.Toolbox)); err != nil {
			return err
		}
	}
	if err := h.Kube.waitReady(ctx, ns); err != nil {
		return err
	}

	if out, err := h.exec(ctx, ns, bytes.NewReader(bundle), nil, "tar", "xzf", "-", "-C", "/lab"); err != nil {
		return fmt.Errorf("unpacking the lab: %w: %s", err, tailOf(out))
	}
	// The charts go to lab-<id>: inside the vCluster (made here), or on Crucible's cluster (made above).
	labNS := clusterlab.Namespace(inst.ID)
	if !namespaceOnly {
		if out, err := h.exec(ctx, ns, nil, nil, "sh", "-c", clusterlab.NamespaceScript(inst.ID)); err != nil {
			return fmt.Errorf("creating namespace %s: %w: %s", labNS, err, tailOf(out))
		}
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
	if !web {
		return nil
	}
	// The lab's web UIs, once their Services exist: the policy and the auth middleware before any route uses them.
	routes, mw, np := labWebObjects(h.Web, inst.ID, lab.Cluster.Web, !namespaceOnly)
	dyn := func(gvr schema.GroupVersionResource, o *unstructured.Unstructured) step {
		return step{strings.ToLower(o.GetKind()) + " " + o.GetName(), func() error {
			_, err := h.Dynamic.Resource(gvr).Namespace(ns).Create(ctx, o, mo)
			return err
		}}
	}
	steps := []step{{"network policy " + np.Name, func() error {
		_, err := cs.NetworkingV1().NetworkPolicies(ns).Create(ctx, np, mo)
		return err
	}}, dyn(middlewareGVR, mw)}
	for _, r := range routes {
		steps = append(steps, dyn(httpRouteGVR, r))
	}
	return create(steps...)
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
