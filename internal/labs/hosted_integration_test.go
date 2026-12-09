//go:build cluster

package labs

import (
	"context"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"

	"crucible/internal/content"
)

// TestHostedClusterLabOnKind runs Forge 101's cluster lab in a vCluster on kind (scripts/cluster-check.sh), as the
// crucible service account with the chart's RBAC and admission policies, then checks what the spec promises: the
// trainee is cluster-admin inside the vCluster and nothing outside it. Host-side observations and the non-Crucible
// identity use the admin kubeconfig.
func TestHostedClusterLabOnKind(t *testing.T) {
	kc := os.Getenv("CRUCIBLE_TEST_KUBECONFIG")
	if kc == "" {
		t.Skip("run through make cluster-check")
	}
	client := func(path string) (*kubernetes.Clientset, error) {
		cfg, err := clientcmd.BuildConfigFromFlags("", path)
		if err != nil {
			return nil, err
		}
		return kubernetes.NewForConfig(cfg)
	}
	cfg, err := clientcmd.BuildConfigFromFlags("", kc)
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewClusterRunner(cfg, os.Getenv("CRUCIBLE_CLUSTER_PRIVILEGED") == "1")
	if err != nil {
		t.Fatal(err)
	}
	admin, err := client(os.Getenv("CRUCIBLE_TEST_ADMIN_KUBECONFIG"))
	if err != nil {
		t.Fatal(err)
	}
	tr, probs := content.Load("../../examples/forge-101")
	if len(probs) > 0 {
		t.Fatal(probs)
	}
	// With a web entry, so the namespace carries crucible.io/lab-web and the endpoints guard applies to the vCluster too.
	web, err := ParseLabWeb("http://localhost:8080", "lab.localhost:18081", "http://crucible.crucible.svc.cluster.local/api/lab-web/auth", "crucible/crucible-labs", "")
	if err != nil {
		t.Fatal(err)
	}
	lab := *tr.Module("03-cluster-heat").Lab
	cl := *lab.Cluster
	cl.Web = []content.LabWeb{{Name: "forge", Service: "forge", Port: 80}}
	lab.Cluster = &cl
	h := &HostedClusterRunner{Kube: r, Toolbox: os.Getenv("CRUCIBLE_TEST_TOOLBOX"), Web: web, Dynamic: dynamic.NewForConfigOrDie(cfg)}
	inst := &Instance{ID: newLabID(), Runtime: "cluster"}
	ns := labNamespace(inst.ID)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	t.Cleanup(func() { _ = h.Destroy(context.Background(), inst) })
	if err := h.ProvisionLab(ctx, inst, &lab); err != nil {
		t.Fatalf("provision: %v", err)
	}

	// run runs a script in the lab's toolbox, against the vCluster; want0 says whether it must exit 0.
	run := func(t *testing.T, want0 bool, script string) string {
		t.Helper()
		res, err := h.RunScript(ctx, inst, ScriptSpec{Service: content.ToolboxService, Script: []byte("set -eu\n" + script), Timeout: 4 * time.Minute})
		if err != nil {
			t.Fatal(err)
		}
		if (res.ExitCode == 0) != want0 {
			t.Fatalf("want exit 0 = %v, got %+v\nscript: %s", want0, res, script)
		}
		return res.Output
	}
	// refused: err must be a refusal whose message says why.
	refused := func(t *testing.T, err error, why string) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), why) {
			t.Fatalf("want refused with %q, got %v", why, err)
		}
	}
	dry := metav1.CreateOptions{DryRun: []string{metav1.DryRunAll}} // admission runs; nothing is stored

	t.Run("Crucible reads the room on its cluster", func(t *testing.T) {
		c, err := r.Capacity(ctx, "crucible", DefaultSystemReserve) // as the crucible service account: list rights only
		if err != nil {
			t.Fatal(err)
		}
		want := ResourcesOf(tr.Module("03-cluster-heat").Lab)
		if c.Allocatable.CPUMilli <= 0 || c.Allocatable.MemoryBytes <= 0 {
			t.Fatalf("nothing allocatable: %+v", c)
		}
		if c.Labs.CPUMilli < want.CPU.MilliValue() || c.Labs.MemoryBytes < want.Memory.Value() {
			t.Fatalf("the lab's quota is not counted in Labs: %+v, the lab reserves %v and %v", c.Labs, want.CPU.String(), want.Memory.String())
		}
	})

	t.Run("charts deployed", func(t *testing.T) {
		run(t, true, "helm list -n "+ns+" --deployed -q | grep -qx forge")
	})

	t.Run("the trainee's kubeconfig is their own, pointed at the lab's namespace", func(t *testing.T) {
		run(t, true, `test "$(kubectl config view --minify -o jsonpath='{..namespace}')" = `+ns+`
test "$(stat -c %a "$KUBECONFIG")" = 600
kubectl config set-context --current --namespace x >/dev/null
test "$(kubectl config view --minify -o jsonpath='{..namespace}')" = x
kubectl config set-context --current --namespace `+ns+` >/dev/null`)
	})

	t.Run("cluster-admin inside the vCluster only", func(t *testing.T) {
		run(t, true, `kubectl create namespace scratch
kubectl apply -f - <<'EOF'
apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata: { name: widgets.crucible.test }
spec:
  group: crucible.test
  scope: Namespaced
  names: { plural: widgets, singular: widget, kind: Widget }
  versions: [{ name: v1, served: true, storage: true, schema: { openAPIV3Schema: { type: object } } }]
EOF
kubectl wait --for=condition=Established crd/widgets.crucible.test --timeout=60s
`)
		err := admin.Discovery().RESTClient().Get().AbsPath("/apis/apiextensions.k8s.io/v1/customresourcedefinitions/widgets.crucible.test").Do(ctx).Error()
		if !apierrors.IsNotFound(err) {
			t.Fatalf("the vCluster's CRD must not exist on the host: %v", err)
		}
	})

	t.Run("a vCluster pod reaches the internet only", func(t *testing.T) {
		api, err := h.apiAddress(ctx)
		if err != nil {
			t.Fatal(err)
		}
		// The steady state only. A new pod's NetworkPolicy is enforced 2-3 s after it starts (kind, 2026-12-02).
		// Crucible's installer and toolbox pods wait behind the IMDS guard; the chart's vCluster pod (vc) and every pod
		// synced out of the vCluster do not, so in those seconds they reach everything below. On AWS the node's IMDS hop
		// limit of 1 keeps them from its credentials anyway; kind has no hop limit, so this checks the policy once in
		// force. Spec 2026-12-01-hosted-cluster-labs-design.md, section 10.
		run(t, true, `kubectl -n scratch run probe --image=busybox:1.37 --restart=Never -- sleep 3600
kubectl -n scratch wait --for=condition=Ready pod/probe --timeout=180s
sleep 10`)
		reach := func(host, port string) string {
			return "kubectl -n scratch exec probe -- sh -c 'echo | nc -w 4 " + host + " " + port + "'"
		}
		run(t, true, reach("1.1.1.1", "443")) // control: "unreachable" below must mean blocked
		// Names resolve too: the vCluster's CoreDNS forwards to the host's kube-dns, not the node's resolver (on EC2 the
		// VPC's, a private address the lab policy blocks, so every lookup failed with "server misbehaving"). kind can't
		// show that failure (its node resolver is DNATed to a local address, past the policy), so the Corefile is checked.
		corefile := run(t, true, "kubectl -n kube-system get configmap coredns -o jsonpath='{.data.Corefile}'")
		if !strings.Contains(corefile, "forward . ") || strings.Contains(corefile, "/etc/resolv.conf") {
			t.Fatalf("the vCluster's CoreDNS must forward to the host's kube-dns, not the node's resolver:\n%s", corefile)
		}
		run(t, true, "kubectl -n scratch exec probe -- nslookup github.com")
		for _, hp := range [][2]string{
			{"169.254.169.254", "80"},                            // IMDS (cluster-check's stand-in on the node)
			{os.Getenv("CRUCIBLE_TEST_PROBE_IP"), "80"},          // a neighbour pod
			{os.Getenv("CRUCIBLE_TEST_API_IP"), "443"},           // the host's kubernetes.default.svc
			{api.Addr().String(), strconv.Itoa(int(api.Port()))}, // the host API endpoint itself
		} {
			if hp[0] == "" {
				t.Fatal("CRUCIBLE_TEST_PROBE_IP and CRUCIBLE_TEST_API_IP are required")
			}
			run(t, false, reach(hp[0], hp[1]))
		}
	})

	t.Run("no load balancer or node port on the host", func(t *testing.T) {
		for _, typ := range []corev1.ServiceType{corev1.ServiceTypeLoadBalancer, corev1.ServiceTypeNodePort} {
			_, err := admin.CoreV1().Services(ns).Create(ctx, &corev1.Service{
				ObjectMeta: metav1.ObjectMeta{Name: "lb"},
				Spec:       corev1.ServiceSpec{Type: typ, Ports: []corev1.ServicePort{{Port: 80}}},
			}, dry)
			refused(t, err, "exceeded quota")
		}
		// The vCluster creates a service's host copy before it answers, so the trainee sees the host quota's refusal.
		for _, typ := range []string{"loadbalancer", "nodeport"} {
			if out := run(t, false, "kubectl -n scratch create service "+typ+" s-"+typ+" --tcp=80"); !strings.Contains(out, "exceeded quota: lab-quota") {
				t.Fatalf("a %s service must be refused by the host quota: %s", typ, out)
			}
		}
		svcs, err := admin.CoreV1().Services(ns).List(ctx, metav1.ListOptions{})
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range svcs.Items {
			if s.Spec.Type == corev1.ServiceTypeLoadBalancer || s.Spec.Type == corev1.ServiceTypeNodePort {
				t.Fatalf("a %s service reached the host: %s", s.Spec.Type, s.Name)
			}
		}
	})

	// onHost is the host copy of the vCluster pod scratch/name (the syncer names it <name>-x-scratch-x-vc), or nil.
	onHost := func(t *testing.T, name string) *corev1.Pod {
		t.Helper()
		pods, err := admin.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{})
		if err != nil {
			t.Fatal(err)
		}
		for i, p := range pods.Items {
			if strings.HasPrefix(p.Name, name+"-x-scratch") {
				return &pods.Items[i]
			}
		}
		return nil
	}
	// neverOnHost: the vCluster pods named never reach the host, while scratch/probe (the control) is there.
	neverOnHost := func(t *testing.T, names ...string) {
		t.Helper()
		time.Sleep(30 * time.Second) // the syncer retries; a refused pod stays refused
		if onHost(t, "probe") == nil {
			t.Fatal("the control pod scratch/probe has no host copy: the checks below would prove nothing")
		}
		for _, n := range names {
			if p := onHost(t, n); p != nil {
				t.Errorf("the vCluster pod %s reached the host as %s", n, p.Name)
			}
		}
	}

	t.Run("only Crucible marks a control pod", func(t *testing.T) {
		_, err := admin.CoreV1().Pods(ns).Create(ctx, &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "claim", Labels: map[string]string{controlLabel: "control"}},
			Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "c", Image: "busybox:1.37"}}},
		}, dry)
		refused(t, err, "only Crucible may mark a lab pod")
		run(t, true, "kubectl -n scratch run claim --image=busybox:1.37 --restart=Never --labels=crucible.io/part=control -- sleep 3600")
		neverOnHost(t, "claim")
	})

	t.Run("Pod Security baseline and reserved priorities hold for vCluster pods", func(t *testing.T) {
		baseline := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "hostnet"},
			Spec: corev1.PodSpec{HostNetwork: true, Containers: []corev1.Container{{Name: "c", Image: "busybox:1.37"}}}}
		_, err := admin.CoreV1().Pods(ns).Create(ctx, baseline, dry)
		refused(t, err, `violates PodSecurity "baseline`)
		for _, pc := range []string{"crucible-platform", "system-cluster-critical", "system-node-critical"} {
			_, err = admin.CoreV1().Pods(ns).Create(ctx, &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "prio"},
				Spec: corev1.PodSpec{PriorityClassName: pc, Containers: []corev1.Container{{Name: "c", Image: "busybox:1.37"}}}}, dry)
			refused(t, err, "exceeded quota: "+reservedQuotaName)
		}
		run(t, true, `kubectl apply -f - <<'EOF'
apiVersion: scheduling.k8s.io/v1
kind: PriorityClass
metadata: { name: crucible-platform }
value: 1000000
---
apiVersion: v1
kind: Pod
metadata: { name: hostnet, namespace: scratch }
spec:
  hostNetwork: true
  containers: [{ name: c, image: "busybox:1.37", command: [sleep, "3600"] }]
---
apiVersion: v1
kind: Pod
metadata: { name: hostpath, namespace: scratch }
spec:
  containers: [{ name: c, image: "busybox:1.37", command: [sleep, "3600"], volumeMounts: [{ name: root, mountPath: /host }] }]
  volumes: [{ name: root, hostPath: { path: / } }]
---
apiVersion: v1
kind: Pod
metadata: { name: platform, namespace: scratch }
spec:
  priorityClassName: crucible-platform
  containers: [{ name: c, image: "busybox:1.37", command: [sleep, "3600"] }]
---
apiVersion: v1
kind: Pod
metadata: { name: critical, namespace: scratch }
spec:
  priorityClassName: system-cluster-critical
  containers: [{ name: c, image: "busybox:1.37", command: [sleep, "3600"] }]
EOF`)
		neverOnHost(t, "hostnet", "hostpath")
		// A priority the vCluster doesn't sync may reach the host without it; never with a reserved one.
		for _, n := range []string{"platform", "critical"} {
			if p := onHost(t, n); p != nil && slices.Contains([]string{"crucible-platform", "system-cluster-critical", "system-node-critical"}, p.Spec.PriorityClassName) {
				t.Errorf("the vCluster pod %s runs on the host at priority %s", n, p.Spec.PriorityClassName)
			}
		}
	})

	t.Run("lab web in a vCluster: the synced Service gets its endpoints from the controllers, and its route resolves", func(t *testing.T) {
		admDyn := dynamic.NewForConfigOrDie(adminCfg(t))
		backend := vclusterService(inst.ID, "forge")
		deadline := time.Now().Add(2 * time.Minute)
		for {
			eps, err := admin.DiscoveryV1().EndpointSlices(ns).List(ctx, metav1.ListOptions{LabelSelector: "kubernetes.io/service-name=" + backend})
			if err != nil {
				t.Fatal(err)
			}
			rt, err := admDyn.Resource(httpRouteGVR).Namespace(ns).Get(ctx, "web-forge", metav1.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			parents, _, _ := unstructured.NestedSlice(rt.Object, "status", "parents")
			if len(eps.Items) > 0 && len(eps.Items[0].Endpoints) > 0 && len(parents) == 1 && condition(parents[0], "Accepted") && condition(parents[0], "ResolvedRefs") {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: endpoint slices %+v, route status %v", backend, eps.Items, rt.Object["status"])
			}
			time.Sleep(3 * time.Second)
		}
		// The syncer never needed to write endpoints: nothing it did was refused by the endpoints guard.
		logs, err := admin.CoreV1().Pods(ns).GetLogs(vclusterPod(t, ctx, admin, ns), &corev1.PodLogOptions{}).DoRaw(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(logs), "only Kubernetes' endpoint controllers") {
			t.Fatalf("the vCluster's syncer was refused an endpoints write:\n%s", logs)
		}
		// A Service without a selector, its endpoints written by hand inside the vCluster: the syncer's copy of them is
		// refused on the host, so nothing on Crucible's cluster points anywhere for it (docs/user/authors/cluster-labs.md).
		run(t, true, `kubectl -n scratch apply -f - <<'EOF'
apiVersion: v1
kind: Service
metadata: { name: manual }
spec: { ports: [{ port: 80 }] }
---
apiVersion: v1
kind: Endpoints
metadata: { name: manual }
subsets: [{ addresses: [{ ip: "10.96.0.10" }], ports: [{ port: 80 }] }]
EOF`)
		time.Sleep(20 * time.Second) // the syncer retries; a refused write stays refused
		if _, err := admin.CoreV1().Services(ns).Get(ctx, "manual-x-scratch-x-vc", metav1.GetOptions{}); err != nil {
			t.Fatalf("the selectorless Service has no host copy: %v", err)
		}
		eps, err := admin.DiscoveryV1().EndpointSlices(ns).List(ctx, metav1.ListOptions{LabelSelector: "kubernetes.io/service-name=manual-x-scratch-x-vc"})
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range eps.Items {
			if len(e.Endpoints) > 0 {
				t.Fatalf("a hand-written endpoint reached the host: %+v", e)
			}
		}
	})

	t.Run("an ExternalName Service in the vCluster is refused", func(t *testing.T) {
		// The syncer makes a Service's host copy before the vCluster answers, so the trainee sees the host's refusal
		// and the Service exists nowhere (as with a load balancer above).
		const why = "a lab's Service may not be of type ExternalName"
		if out := run(t, false, "kubectl -n scratch create service externalname away --external-name crucible.crucible.svc.cluster.local"); !strings.Contains(out, why) {
			t.Fatalf("an ExternalName Service in the vCluster: %s", out)
		}
		run(t, false, "kubectl -n scratch get service away")
		if _, err := admin.CoreV1().Services(ns).Get(ctx, "away-x-scratch-x-vc", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
			t.Fatalf("the ExternalName Service reached the host: %v", err)
		}
	})

	t.Run("crucible's own rights", func(t *testing.T) {
		rbac := r.Client.RbacV1()
		binding := func(name, role, subject, subjectNS string) *rbacv1.RoleBinding {
			return &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: name},
				RoleRef:  rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "ClusterRole", Name: role},
				Subjects: []rbacv1.Subject{{Kind: "ServiceAccount", Name: subject, Namespace: subjectNS}}}
		}
		_, err := rbac.RoleBindings(ns).Create(ctx, binding(installerName, "cluster-admin", installerName, ns), dry)
		refused(t, err, "is attempting to grant RBAC permissions not currently held") // RBAC's escalation check: Crucible may bind crucible-vcluster only
		_, err = rbac.RoleBindings(ns).Create(ctx, binding(installerName, "crucible-vcluster", "default", ns), dry)
		refused(t, err, "may only bind crucible-vcluster to a lab-<id> namespace's own vcluster-installer")
		_, err = rbac.RoleBindings("crucible-estimates").Create(ctx, binding(installerName, "crucible-vcluster", installerName, "crucible-estimates"), dry)
		refused(t, err, "may only bind crucible-vcluster to a lab-<id> namespace's own vcluster-installer")
		sa := func(name string) *corev1.ServiceAccount {
			return &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: name}}
		}
		_, err = r.Client.CoreV1().ServiceAccounts(ns).Create(ctx, sa("other"), dry)
		refused(t, err, "may only create the service accounts vcluster-installer and lab, in a lab-<id> namespace")
		_, err = r.Client.CoreV1().ServiceAccounts("crucible-estimates").Create(ctx, sa(installerName), dry)
		refused(t, err, "may only create the service accounts vcluster-installer and lab, in a lab-<id> namespace")
	})

	t.Run("destroy leaves nothing", func(t *testing.T) {
		if err := h.Destroy(ctx, inst); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(3 * time.Minute)
		for {
			_, err := admin.CoreV1().Namespaces().Get(ctx, ns, metav1.GetOptions{})
			if apierrors.IsNotFound(err) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s still there 3 min after Destroy: %v", ns, err)
			}
			time.Sleep(5 * time.Second)
		}
	})
}

func adminCfg(t *testing.T) *rest.Config {
	t.Helper()
	cfg, err := clientcmd.BuildConfigFromFlags("", os.Getenv("CRUCIBLE_TEST_ADMIN_KUBECONFIG"))
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// vclusterPod is the name of the vCluster's own pod in ns (its syncer).
func vclusterPod(t *testing.T, ctx context.Context, admin *kubernetes.Clientset, ns string) string {
	t.Helper()
	pods, err := admin.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{LabelSelector: "app=vcluster"})
	if err != nil || len(pods.Items) == 0 {
		t.Fatalf("no vCluster pod in %s: %v", ns, err)
	}
	return pods.Items[0].Name
}
