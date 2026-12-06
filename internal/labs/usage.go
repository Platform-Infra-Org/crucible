package labs

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"crucible/internal/apperr"
	"crucible/internal/auth"
	"crucible/internal/rbac"
)

// UsedView is what a lab's pods have claimed of its quota (the quota's status.used), as Kubernetes quantities.
type UsedView struct {
	CPU     string `json:"cpu"`
	Memory  string `json:"memory"`
	Pods    string `json:"pods"`
	Storage string `json:"storage"`
}

// LivePair is what the lab's pods use right now, from the metrics API.
type LivePair struct {
	CPU    string `json:"cpu"`
	Memory string `json:"memory"`
}

// SharePair is the reservation as a percentage of the cluster's allocatable CPU and memory.
type SharePair struct {
	CPUPercent    float64 `json:"cpu_percent"`
	MemoryPercent float64 `json:"memory_percent"`
}

// UsageView is what a hosted lab reserves, has claimed and uses (spec 2026-12-06 §1.4).
type UsageView struct {
	Isolation string        `json:"isolation"`
	Reserved  ResourcesView `json:"reserved"`
	Requested UsedView      `json:"requested"`
	Live      *LivePair     `json:"live"`
	Share     SharePair     `json:"share"`
}

// PodMetricsReader sums the lab namespace's pod metrics. Any error (no metrics API included) means "not known".
type PodMetricsReader interface {
	PodMetrics(ctx context.Context, ns string) (cpu, memory resource.Quantity, err error)
}

// restMetrics reads metrics.k8s.io/v1beta1 through the client's own REST path, so no new module is needed.
type restMetrics struct{ cs kubernetes.Interface }

func (m restMetrics) PodMetrics(ctx context.Context, ns string) (cpu, memory resource.Quantity, err error) {
	raw, err := m.cs.Discovery().RESTClient().Get().AbsPath("/apis/metrics.k8s.io/v1beta1/namespaces/" + ns + "/pods").DoRaw(ctx)
	if err != nil {
		return
	}
	var list struct {
		Items []struct {
			Containers []struct {
				Usage map[string]string `json:"usage"`
			} `json:"containers"`
		} `json:"items"`
	}
	if err = json.Unmarshal(raw, &list); err != nil {
		return
	}
	for _, p := range list.Items {
		for _, c := range p.Containers {
			for name, dst := range map[string]*resource.Quantity{"cpu": &cpu, "memory": &memory} {
				q, perr := resource.ParseQuantity(c.Usage[name])
				if perr != nil {
					return cpu, memory, perr
				}
				dst.Add(q)
			}
		}
	}
	return
}

func (c *ClusterRunner) metrics() PodMetricsReader {
	if c.Metrics != nil {
		return c.Metrics
	}
	if c.Config == nil { // a test cluster: no real API server to ask
		return nil
	}
	return restMetrics{c.Client}
}

func qty(l corev1.ResourceList, n corev1.ResourceName) string {
	q := l[n]
	return q.String()
}

// Usage reads the lab's quota (hard = reserved, used = claimed) and, when the metrics API answers, what its pods use
// now. Only the quota read can fail; no metrics means Live nil. allocatable zero leaves Share zero.
func (c *ClusterRunner) Usage(ctx context.Context, ns string, allocatable ResourcePair) (UsageView, error) {
	q, err := c.Client.CoreV1().ResourceQuotas(ns).Get(ctx, "lab-quota", metav1.GetOptions{})
	if err != nil {
		return UsageView{}, err
	}
	h, u := q.Spec.Hard, q.Status.Used
	v := UsageView{
		Reserved: ResourcesView{CPU: qty(h, corev1.ResourceRequestsCPU), Memory: qty(h, corev1.ResourceRequestsMemory),
			CPULimit: qty(h, corev1.ResourceLimitsCPU), MemoryLimit: qty(h, corev1.ResourceLimitsMemory),
			Pods: qty(h, corev1.ResourcePods), Storage: qty(h, corev1.ResourceRequestsStorage)},
		Requested: UsedView{CPU: qty(u, corev1.ResourceRequestsCPU), Memory: qty(u, corev1.ResourceRequestsMemory),
			Pods: qty(u, corev1.ResourcePods), Storage: qty(u, corev1.ResourceRequestsStorage)},
	}
	if r := c.metrics(); r != nil {
		if cpu, mem, err := r.PodMetrics(ctx, ns); err == nil {
			v.Live = &LivePair{CPU: cpu.String(), Memory: mem.String()}
		}
	}
	if res := pairOf(h, corev1.ResourceRequestsCPU, corev1.ResourceRequestsMemory); allocatable.CPUMilli > 0 && allocatable.MemoryBytes > 0 {
		pct := func(a, b int64) float64 { return math.Round(float64(a)*1000/float64(b)) / 10 } // one decimal
		v.Share = SharePair{pct(res.CPUMilli, allocatable.CPUMilli), pct(res.MemoryBytes, allocatable.MemoryBytes)}
	}
	return v, nil
}

type usageEntry struct {
	at time.Time
	v  *UsageView
}

const usageTTL = 10 * time.Second

// usage is a ready hosted lab's usage, cached per lab for usageTTL. nil when the lab isn't one or the quota can't be
// read (logged, never an error for the page).
func (s *Service) usage(ctx context.Context, inst *Instance) *UsageView {
	if !isHosted(inst) || inst.State != Ready {
		return nil
	}
	cl, ok := s.Runners["cluster"].(ClusterLabRunner)
	if !ok || cl.Hosted == nil {
		return nil
	}
	if e, ok := s.usageCache.Load(inst.ID); ok && s.Now().Sub(e.(usageEntry).at) < usageTTL {
		return e.(usageEntry).v
	}
	capa, err := cl.capacity(ctx) // allocatable only; a failed read leaves the share at zero
	if err != nil {
		s.Log.Warn("reading Crucible's cluster for a lab's share failed", "lab", inst.ID, "err", err)
	}
	v, err := cl.Hosted.Kube.Usage(ctx, labNamespace(inst.ID), capa.Allocatable)
	if err != nil {
		s.Log.Warn("reading a lab's quota failed", "lab", inst.ID, "err", err)
		return nil
	}
	v.Isolation = inst.ClusterIsolation
	s.usageCache.Store(inst.ID, usageEntry{s.Now(), &v})
	return &v
}

// HostedLab is one row of the approver's list of labs on Crucible's cluster.
type HostedLab struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	User      string    `json:"user"`
	Isolation string    `json:"isolation"`
	Reserved  cpuMemory `json:"reserved"`
	Requested cpuMemory `json:"requested"`
	Live      *LivePair `json:"live"`
}

type cpuMemory struct {
	CPU    string `json:"cpu"`
	Memory string `json:"memory"`
}

// HostedLabs lists the ready labs on Crucible's cluster that the user may approve (admins: all). Forbidden when they
// may approve none at all, as a trainee.
func (s *Service) HostedLabs(ctx context.Context, u *auth.User) ([]HostedLab, error) {
	st, err := s.platform()
	if err != nil {
		return nil, err
	}
	c := rbac.Checker{P: st.Platform}
	email := strings.ToLower(u.Email)
	may := c.IsAdmin(email)
	for _, t := range st.Platform.Teams {
		may = may || slices.Contains(t.Leaders, email)
		for _, p := range t.Programs {
			may = may || slices.Contains(p.Roles.Approvers, email)
		}
	}
	if !may {
		return nil, apperr.Wrap(apperr.Forbidden, "only approvers see the labs on Crucible's cluster")
	}
	rows, err := s.DB.Query(ctx, `SELECT `+instCols+` FROM lab_instances WHERE cluster_context = $1 AND state = 'ready' ORDER BY created_at`, HostedContext)
	if err != nil {
		return nil, err
	}
	labs, err := collectInst(rows)
	if err != nil {
		return nil, err
	}
	out := []HostedLab{}
	for _, inst := range labs {
		if !c.MayApprove(u.Email, "", inst.Team, inst.Training, 0, false) {
			continue
		}
		uv := s.usage(ctx, inst)
		if uv == nil {
			continue
		}
		email, name, err := s.requester(ctx, inst.UserID)
		if err != nil {
			return nil, err
		}
		if name == "" {
			name = email
		}
		out = append(out, HostedLab{ID: inst.ID, Title: s.labTitle(ctx, inst), User: name, Isolation: uv.Isolation,
			Reserved: cpuMemory{uv.Reserved.CPU, uv.Reserved.Memory}, Requested: cpuMemory{uv.Requested.CPU, uv.Requested.Memory}, Live: uv.Live})
	}
	return out, nil
}
