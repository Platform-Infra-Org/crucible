//go:build cluster

package labs

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	authenticationv1 "k8s.io/api/authentication/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/utils/ptr"

	"crucible/internal/content"
)

// TestNamespaceLabOnKind runs Forge 401's namespace lab (no vCluster, one web entry) on kind (scripts/cluster-check.sh),
// as the crucible service account with the chart's RBAC and admission policies, and checks spec 2026-12-06 §3 Kind: the
// trainee's fence (as the lab's own service account), every new admission policy, usage, and the lab's web UI through
// Traefik's Gateway provider. Crucible's auth handler is the real one, served on this machine behind the Service
// crucible.crucible (a selectorless Service whose EndpointSlice this test points here), so Traefik asks the same
// address it asks in production.
func TestNamespaceLabOnKind(t *testing.T) {
	kc, traefik, hostIP := os.Getenv("CRUCIBLE_TEST_KUBECONFIG"), os.Getenv("CRUCIBLE_TEST_TRAEFIK"), os.Getenv("CRUCIBLE_TEST_HOST_IP")
	if kc == "" || traefik == "" || hostIP == "" {
		t.Skip("run through make cluster-check")
	}
	cfg, err := clientcmd.BuildConfigFromFlags("", kc)
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewClusterRunner(cfg, os.Getenv("CRUCIBLE_CLUSTER_PRIVILEGED") == "1")
	if err != nil {
		t.Fatal(err)
	}
	adminCfg, err := clientcmd.BuildConfigFromFlags("", os.Getenv("CRUCIBLE_TEST_ADMIN_KUBECONFIG"))
	if err != nil {
		t.Fatal(err)
	}
	admin := kubernetes.NewForConfigOrDie(adminCfg)
	adminDyn := dynamic.NewForConfigOrDie(adminCfg)
	_, port, _ := net.SplitHostPort(traefik)
	web, err := ParseLabWeb("http://localhost:8080", "lab.localhost:"+port,
		"http://crucible.crucible.svc.cluster.local/api/lab-web/auth", "crucible/crucible-labs", "")
	if err != nil {
		t.Fatal(err)
	}
	tr, probs := content.Load("../../examples/forge-401")
	if len(probs) > 0 {
		t.Fatal(probs)
	}
	lab := tr.Module("02-web-heat").Lab
	h := &HostedClusterRunner{Kube: r, Toolbox: os.Getenv("CRUCIBLE_TEST_TOOLBOX"), Web: web, Dynamic: dynamic.NewForConfigOrDie(cfg)}

	// Crucible's side: a service whose trainee owns a ready hosted lab offering the same web entry (its row is the lab
	// provisioned below), and the auth handler served where the Service crucible.crucible points.
	f := hostedFx(t)
	f.s.Runners["cluster"].(ClusterLabRunner).Hosted.Web = web
	f.s.Learn.State().Trainings["forge-101@abc"].Module("03-cluster-heat").Lab.Cluster.Web = lab.Cluster.Web
	inst := f.hostedRow(t, f.u, "03-cluster-heat", Ready)
	theirs := f.hostedRow(t, f.other, "03-cluster-heat", Ready)
	ns := labNamespace(inst.ID)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/lab-web/auth", f.s.LabWebAuth)
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "Crucible itself") })
	ln, err := net.Listen("tcp", "127.0.0.1:0") // Docker Desktop forwards host.docker.internal to this machine's loopback
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	slices := admin.DiscoveryV1().EndpointSlices("crucible")
	_ = slices.Delete(ctx, "crucible-api", metav1.DeleteOptions{})
	if _, err := slices.Create(ctx, &discoveryv1.EndpointSlice{
		ObjectMeta:  metav1.ObjectMeta{Name: "crucible-api", Labels: map[string]string{discoveryv1.LabelServiceName: "crucible"}},
		AddressType: discoveryv1.AddressTypeIPv4,
		Ports:       []discoveryv1.EndpointPort{{Port: ptr.To(int32(ln.Addr().(*net.TCPAddr).Port))}},
		Endpoints:   []discoveryv1.Endpoint{{Addresses: []string{hostIP}, Conditions: discoveryv1.EndpointConditions{Ready: ptr.To(true)}}},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = h.Destroy(context.Background(), &Instance{ID: inst.ID}) })
	if err := h.ProvisionLab(ctx, &Instance{ID: inst.ID, Runtime: "cluster"}, lab); err != nil {
		t.Fatalf("provision: %v", err)
	}

	refused := func(t *testing.T, err error, why string) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), why) {
			t.Fatalf("want refused with %q, got %v", why, err)
		}
	}
	forbidden := func(t *testing.T, err error) {
		t.Helper()
		if !apierrors.IsForbidden(err) {
			t.Fatalf("want forbidden, got %v", err)
		}
	}
	dry := metav1.CreateOptions{DryRun: []string{metav1.DryRunAll}} // admission runs; nothing is stored
	run := func(t *testing.T, want0 bool, script string) string {
		t.Helper()
		res, err := h.RunScript(ctx, &Instance{ID: inst.ID}, ScriptSpec{Service: content.ToolboxService, Script: []byte("set -eu\n" + script), Timeout: 3 * time.Minute})
		if err != nil {
			t.Fatal(err)
		}
		if (res.ExitCode == 0) != want0 {
			t.Fatalf("want exit 0 = %v, got %+v\nscript: %s", want0, res, script)
		}
		return res.Output
	}

	// The trainee: the lab's own service account, as the toolbox's kubeconfig authenticates.
	tok, err := admin.CoreV1().ServiceAccounts(ns).CreateToken(ctx, namespaceLabAccount,
		&authenticationv1.TokenRequest{Spec: authenticationv1.TokenRequestSpec{ExpirationSeconds: ptr.To(int64(3600))}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	traineeCfg := rest.AnonymousClientConfig(adminCfg)
	traineeCfg.BearerToken = tok.Status.Token
	trainee := kubernetes.NewForConfigOrDie(traineeCfg)
	traineeDyn := dynamic.NewForConfigOrDie(traineeCfg)
	if who := run(t, true, "kubectl auth whoami -o jsonpath='{.status.userInfo.username}'"); who != "system:serviceaccount:"+ns+":lab" {
		t.Fatalf("the toolbox's kubectl is %q, not the lab's account", who)
	}

	t.Run("the trainee deploys and execs in the lab's namespace", func(t *testing.T) {
		run(t, true, `kubectl create deployment spark --image=busybox:1.37 -- sleep 3600
kubectl rollout status deploy/spark --timeout=120s
kubectl exec deploy/hearth -- cat /usr/share/nginx/html/index.html | grep -q 'The hearth is lit.'
kubectl delete deployment spark --wait=false`)
	})

	t.Run("the trainee's fence", func(t *testing.T) {
		np := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: "open"}, Spec: networkingv1.NetworkPolicySpec{
			Ingress: []networkingv1.NetworkPolicyIngressRule{{}}}}
		_, err := trainee.NetworkingV1().NetworkPolicies(ns).Create(ctx, np, dry)
		forbidden(t, err)
		_, err = trainee.NetworkingV1().Ingresses(ns).Create(ctx, ingress(), dry)
		forbidden(t, err)
		_, err = traineeDyn.Resource(httpRouteGVR).Namespace(ns).Create(ctx, route(ns, "x-"+inst.ID+".lab.localhost"), dry)
		forbidden(t, err)
		_, err = traineeDyn.Resource(middlewareGVR).Namespace(ns).Create(ctx, middleware(), dry)
		forbidden(t, err)
		_, err = trainee.DiscoveryV1().EndpointSlices(ns).Create(ctx, endpointSlice("hearth"), dry)
		forbidden(t, err)
		for _, role := range []string{"cluster-admin", "admin", "crucible-labs"} {
			_, err = trainee.RbacV1().RoleBindings(ns).Create(ctx, &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: "up"},
				RoleRef:  rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "ClusterRole", Name: role},
				Subjects: []rbacv1.Subject{{Kind: "ServiceAccount", Name: "lab", Namespace: ns}}}, dry)
			refused(t, err, "is attempting to grant RBAC permissions not currently held")
		}
		q, err := trainee.CoreV1().ResourceQuotas(ns).Get(ctx, "lab-quota", metav1.GetOptions{})
		if err != nil {
			t.Fatalf("the trainee may read the quota: %v", err)
		}
		q.Spec.Hard[corev1.ResourceRequestsCPU] = resource.MustParse("64")
		_, err = trainee.CoreV1().ResourceQuotas(ns).Update(ctx, q, metav1.UpdateOptions{DryRun: []string{metav1.DryRunAll}})
		forbidden(t, err)
		_, err = trainee.CoreV1().LimitRanges(ns).Patch(ctx, "lab-limits", types.MergePatchType, []byte(`{"metadata":{"labels":{"x":"y"}}}`),
			metav1.PatchOptions{DryRun: []string{metav1.DryRunAll}})
		forbidden(t, err)
		_, err = trainee.CoreV1().Pods("crucible-probe").List(ctx, metav1.ListOptions{})
		forbidden(t, err)
		_, err = trainee.CoreV1().Secrets("crucible").List(ctx, metav1.ListOptions{})
		forbidden(t, err)
		_, err = trainee.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "scratch"}}, dry)
		forbidden(t, err)
		_, err = trainee.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
		forbidden(t, err)
	})

	t.Run("Pod Security baseline, the quota and the reserved priorities hold", func(t *testing.T) {
		pod := func(name string, mut func(*corev1.Pod)) *corev1.Pod {
			p := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: name},
				Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "c", Image: "busybox:1.37"}}}}
			mut(p)
			return p
		}
		_, err := trainee.CoreV1().Pods(ns).Create(ctx, pod("hostnet", func(p *corev1.Pod) { p.Spec.HostNetwork = true }), dry)
		refused(t, err, `violates PodSecurity "baseline`)
		_, err = trainee.CoreV1().Pods(ns).Create(ctx, pod("hostpath", func(p *corev1.Pod) {
			p.Spec.Volumes = []corev1.Volume{{Name: "root", VolumeSource: corev1.VolumeSource{HostPath: &corev1.HostPathVolumeSource{Path: "/"}}}}
		}), dry)
		refused(t, err, `violates PodSecurity "baseline`)
		_, err = trainee.CoreV1().Pods(ns).Create(ctx, pod("big", func(p *corev1.Pod) {
			cpu := corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1")} // within lab-limits' 2, over the quota's 250m
			p.Spec.Containers[0].Resources = corev1.ResourceRequirements{Requests: cpu, Limits: cpu}
		}), dry)
		refused(t, err, "exceeded quota: lab-quota")
		_, err = trainee.CoreV1().Pods(ns).Create(ctx, pod("prio", func(p *corev1.Pod) { p.Spec.PriorityClassName = "crucible-platform" }), dry)
		refused(t, err, "exceeded quota: "+reservedQuotaName)
		for _, typ := range []corev1.ServiceType{corev1.ServiceTypeLoadBalancer, corev1.ServiceTypeNodePort} {
			_, err := trainee.CoreV1().Services(ns).Create(ctx, &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "lb"},
				Spec: corev1.ServiceSpec{Type: typ, Ports: []corev1.ServicePort{{Port: 80}}}}, dry)
			refused(t, err, "exceeded quota")
		}
	})

	t.Run("only Crucible makes or changes the pod lab (crucible-lab-toolbox)", func(t *testing.T) {
		const why = "only Crucible may create or change a lab's pod lab"
		// kubectl run lab, as the trainee does it: refused before the name clash with the toolbox would be.
		if out := run(t, false, "kubectl run lab --image=busybox:1.37 --dry-run=server -- sleep 3600"); !strings.Contains(out, why) {
			t.Fatalf("kubectl run lab: %s", out)
		}
		img := []byte(`{"spec":{"containers":[{"name":"` + toolboxContainer + `","image":"busybox:1.37"}]}}`)
		_, err := trainee.CoreV1().Pods(ns).Patch(ctx, labPod, types.StrategicMergePatchType, img, metav1.PatchOptions{DryRun: []string{metav1.DryRunAll}})
		refused(t, err, why)
		_, err = admin.CoreV1().Pods(ns).Patch(ctx, labPod, types.StrategicMergePatchType, img, metav1.PatchOptions{DryRun: []string{metav1.DryRunAll}})
		refused(t, err, why) // cluster-admin too
		eph := []byte(`{"spec":{"ephemeralContainers":[{"name":"debug","image":"busybox:1.37"}]}}`)
		_, err = trainee.CoreV1().Pods(ns).Patch(ctx, labPod, types.StrategicMergePatchType, eph, metav1.PatchOptions{DryRun: []string{metav1.DryRunAll}}, "ephemeralcontainers")
		if err == nil {
			t.Fatal("the trainee added an ephemeral container to the pod lab")
		}
		_, err = admin.CoreV1().Pods(ns).Patch(ctx, labPod, types.StrategicMergePatchType, eph, metav1.PatchOptions{DryRun: []string{metav1.DryRunAll}}, "ephemeralcontainers")
		refused(t, err, why)
	})

	t.Run("no externalIPs and no ExternalName Services (crucible-lab-external-ips)", func(t *testing.T) {
		_, err := trainee.CoreV1().Services(ns).Create(ctx, &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "capture"},
			Spec: corev1.ServiceSpec{ExternalIPs: []string{"10.96.0.1"}, Ports: []corev1.ServicePort{{Port: 443}}}}, dry)
		refused(t, err, "a lab's Service may not set externalIPs")
		_, err = trainee.CoreV1().Services(ns).Create(ctx, &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "away"},
			Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeExternalName, ExternalName: "crucible.crucible.svc.cluster.local"}}, dry)
		refused(t, err, "a lab's Service may not be of type ExternalName")
	})

	t.Run("Crucible binds only the two shapes (crucible-lab-installer-binding)", func(t *testing.T) {
		binding := func(name, role, subject, subjectNS string) *rbacv1.RoleBinding {
			return &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: name},
				RoleRef:  rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "ClusterRole", Name: role},
				Subjects: []rbacv1.Subject{{Kind: "ServiceAccount", Name: subject, Namespace: subjectNS}}}
		}
		const why = "may only bind crucible-vcluster to a lab-<id> namespace's own vcluster-installer, or crucible-lab-namespace to its own lab"
		for _, b := range []*rbacv1.RoleBinding{
			binding("lab", "crucible-lab-namespace", "default", ns),             // another subject
			binding("other", "crucible-lab-namespace", "lab", ns),               // another name
			binding("lab", "crucible-lab-namespace", "lab", "lab-0123456789ab"), // another namespace's account
			binding("lab", "crucible-vcluster", "lab", ns),                      // the other role
			binding("vcluster-installer", "crucible-lab-namespace", "vcluster-installer", ns),
		} {
			_, err := r.Client.RbacV1().RoleBindings(ns).Create(ctx, b, dry)
			refused(t, err, why)
		}
		_, err := r.Client.CoreV1().ServiceAccounts(ns).Create(ctx, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "other"}}, dry)
		refused(t, err, "may only create the service accounts vcluster-installer and lab, in a lab-<id> namespace")
	})

	t.Run("only Crucible routes into a lab (crucible-lab-web, crucible-lab-web-route)", func(t *testing.T) {
		const onlyCrucible = "only Crucible may route traffic into a lab"
		own := route(ns, "x-"+inst.ID+".lab.localhost")
		_, err := adminDyn.Resource(httpRouteGVR).Namespace(ns).Create(ctx, own, dry)
		refused(t, err, onlyCrucible) // cluster-admin, its own lab's hostname
		_, err = adminDyn.Resource(middlewareGVR).Namespace(ns).Create(ctx, middleware(), dry)
		refused(t, err, onlyCrucible)
		_, err = admin.NetworkingV1().Ingresses(ns).Create(ctx, ingress(), dry)
		refused(t, err, onlyCrucible)
		// Every other routing object Traefik reads, cluster-admin included: a Gateway of its own (past allowedRoutes),
		// Traefik's IngressRoute (any hostname, no sign-in), IngressRouteTCP (HostSNI(`*`) takes all of :80 before any
		// HTTP router) and TLSStore (a "default" one replaces the certificate).
		const noOther = "a lab namespace takes no other routing objects"
		for _, o := range []struct {
			gvr  schema.GroupVersionResource
			kind string
			spec map[string]any
		}{
			{schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "gateways"}, "Gateway",
				map[string]any{"gatewayClassName": "traefik", "listeners": []any{map[string]any{"name": "web", "port": int64(8000), "protocol": "HTTP"}}}},
			{schema.GroupVersionResource{Group: "traefik.io", Version: "v1alpha1", Resource: "ingressroutes"}, "IngressRoute",
				map[string]any{"routes": []any{map[string]any{"match": "Host(`localhost`)", "kind": "Rule", "services": []any{map[string]any{"name": "hearth", "port": int64(80)}}}}}},
			{schema.GroupVersionResource{Group: "traefik.io", Version: "v1alpha1", Resource: "ingressroutetcps"}, "IngressRouteTCP",
				map[string]any{"entryPoints": []any{"web"}, "routes": []any{map[string]any{"match": "HostSNI(`*`)", "services": []any{map[string]any{"name": "hearth", "port": int64(80)}}}}}},
			{schema.GroupVersionResource{Group: "traefik.io", Version: "v1alpha1", Resource: "tlsstores"}, "TLSStore",
				map[string]any{"defaultCertificate": map[string]any{"secretName": "mine"}}},
		} {
			u := &unstructured.Unstructured{Object: map[string]any{"apiVersion": o.gvr.GroupVersion().String(), "kind": o.kind,
				"metadata": map[string]any{"name": "default"}, "spec": o.spec}}
			_, err = adminDyn.Resource(o.gvr).Namespace(ns).Create(ctx, u, dry)
			refused(t, err, noOther)
		}
		// Crucible itself: another lab's hostname, a name a level deeper, no hostname, another parent are refused.
		const hostnames = "a lab's route may claim only its own hostnames"
		for _, host := range []string{"hearth-" + theirs.ID + ".lab.localhost", "a.x-" + inst.ID + ".lab.localhost", "x-" + inst.ID + ".evil.localhost"} {
			_, err = h.Dynamic.Resource(httpRouteGVR).Namespace(ns).Create(ctx, route(ns, host), dry)
			refused(t, err, hostnames)
		}
		bare := route(ns, "x")
		unstructured.RemoveNestedField(bare.Object, "spec", "hostnames")
		_, err = h.Dynamic.Resource(httpRouteGVR).Namespace(ns).Create(ctx, bare, dry)
		refused(t, err, hostnames)
		wrong := route(ns, "x-"+inst.ID+".lab.localhost")
		_ = unstructured.SetNestedSlice(wrong.Object, []any{map[string]any{"name": "other", "namespace": "crucible"}}, "spec", "parentRefs")
		_, err = h.Dynamic.Resource(httpRouteGVR).Namespace(ns).Create(ctx, wrong, dry)
		refused(t, err, "a lab's route may attach only to the Gateway crucible/crucible-labs")
		// another lab's hostname as cluster-admin: refused too
		_, err = adminDyn.Resource(httpRouteGVR).Namespace(ns).Create(ctx, route(ns, "hearth-"+theirs.ID+".lab.localhost"), dry)
		if err == nil {
			t.Fatal("cluster-admin claimed another lab's hostname")
		}
		if _, err := h.Dynamic.Resource(httpRouteGVR).Namespace(ns).Create(ctx, own, dry); err != nil {
			t.Fatalf("Crucible may route its own lab's hostname: %v", err)
		}
	})

	t.Run("only the controllers write endpoints in a lab with web UIs (crucible-lab-web-endpoints)", func(t *testing.T) {
		_, err := admin.DiscoveryV1().EndpointSlices(ns).Create(ctx, endpointSlice("hearth"), dry)
		refused(t, err, "only Kubernetes' endpoint controllers may write Endpoints and EndpointSlices")
		_, err = admin.CoreV1().Endpoints(ns).Create(ctx, &corev1.Endpoints{ObjectMeta: metav1.ObjectMeta{Name: "hearth-x"}}, dry)
		refused(t, err, "only Kubernetes' endpoint controllers may write Endpoints and EndpointSlices")
		// the controllers still work: the chart's Service has its endpoints (the web flow below goes through them)
		eps, err := admin.DiscoveryV1().EndpointSlices(ns).List(ctx, metav1.ListOptions{LabelSelector: discoveryv1.LabelServiceName + "=hearth"})
		if err != nil || len(eps.Items) == 0 || len(eps.Items[0].Endpoints) == 0 {
			t.Fatalf("the hearth Service has no endpoints: %v %+v", err, eps)
		}
	})

	t.Run("usage reads reserved, requested and live", func(t *testing.T) {
		deadline := time.Now().Add(3 * time.Minute) // metrics-server's first scrape of new pods takes about a minute
		for {
			u, err := r.Usage(ctx, ns, ResourcePair{CPUMilli: 4000, MemoryBytes: 8 << 30})
			if err != nil {
				t.Fatal(err)
			}
			if u.Reserved.CPU != "250m" || u.Reserved.Memory != "512Mi" || u.Reserved.Pods != "10" || u.Share.CPUPercent != 6.3 {
				t.Fatalf("reserved: %+v", u)
			}
			if u.Requested.Pods == "0" || u.Requested.CPU == "0" || u.Requested.Memory == "0" {
				t.Fatalf("nothing requested: %+v", u.Requested)
			}
			if u.Live != nil && u.Live.Memory != "0" {
				t.Logf("usage: %+v, live %+v", u, *u.Live)
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("no live usage from metrics-server after 3 min: %+v", u)
			}
			time.Sleep(10 * time.Second)
		}
	})

	t.Run("the route is accepted and finds its middleware; Traefik writes only its status", func(t *testing.T) {
		deadline := time.Now().Add(time.Minute)
		for {
			rt, err := adminDyn.Resource(httpRouteGVR).Namespace(ns).Get(ctx, "web-hearth", metav1.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			parents, _, _ := unstructured.NestedSlice(rt.Object, "status", "parents")
			if len(parents) == 1 && condition(parents[0], "Accepted") && condition(parents[0], "ResolvedRefs") {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("route status: %v", rt.Object["status"])
			}
			time.Sleep(2 * time.Second)
		}
		for verb, want := range map[string]bool{"update": false, "patch": false, "list": true} {
			sar, err := admin.AuthorizationV1().SubjectAccessReviews().Create(ctx, &authorizationv1.SubjectAccessReview{Spec: authorizationv1.SubjectAccessReviewSpec{
				User:               "system:serviceaccount:kube-system:traefik",
				ResourceAttributes: &authorizationv1.ResourceAttributes{Namespace: ns, Verb: verb, Group: "gateway.networking.k8s.io", Resource: "httproutes"}}}, metav1.CreateOptions{})
			if err != nil || sar.Status.Allowed != want {
				t.Fatalf("Traefik may %s httproutes: %v (want %v) %v", verb, sar.Status.Allowed, want, err)
			}
		}
	})

	// Through Traefik, as a browser on this machine reaches it: the lab's hostname on the port-forward.
	host := "hearth-" + inst.ID + ".lab.localhost:" + port
	client := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(t *testing.T, host, uri, cookie string) (int, http.Header, string) {
		t.Helper()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+traefik+uri, nil)
		req.Host = host
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: labWebCookie, Value: cookie})
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, res.Header, string(b)
	}

	var cookie string
	t.Run("lab web through Traefik: 401, enter, 200", func(t *testing.T) {
		deadline := time.Now().Add(time.Minute) // Traefik picks the route up within seconds
		for {
			code, _, body := get(t, host, "/", "")
			if code == http.StatusUnauthorized && strings.Contains(body, "Open this from your lab's page in Crucible.") {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("no cookie: %d %q", code, body)
			}
			time.Sleep(2 * time.Second)
		}
		link, err := f.s.OpenWeb(ctx, f.u, inst.ID, "hearth")
		if err != nil {
			t.Fatal(err)
		}
		u, _ := url.Parse(link.URL)
		if u.Host != host {
			t.Fatalf("the link's host: %s", link.URL)
		}
		code, hdr, _ := get(t, host, u.RequestURI(), "")
		if code != http.StatusFound || hdr.Get("Location") != "http://"+host+"/" {
			t.Fatalf("enter: %d %v", code, hdr)
		}
		for _, c := range (&http.Response{Header: hdr}).Cookies() {
			if c.Name == labWebCookie && c.HttpOnly && c.Domain == "" {
				cookie = c.Value
			}
		}
		if cookie == "" {
			t.Fatalf("no lab web cookie: %v", hdr)
		}
		if code, _, body := get(t, host, "/", cookie); code != http.StatusOK || !strings.Contains(body, "The hearth is lit.") {
			t.Fatalf("with the cookie: %d %q", code, body)
		}
		// another lab's cookie, valid for its own lab and user: not for this one
		if code, _, _ := get(t, host, "/", f.s.labWebKeys().cookie(theirs.ID, "hearth", f.other.ID, f.clk.Now())); code != http.StatusUnauthorized {
			t.Fatalf("another lab's cookie: %d", code)
		}
	})

	t.Run("lab routes win over Crucible's host-less Ingress", func(t *testing.T) {
		// The chart's Ingress (cluster-check.sh made it) answers any other host; the lab's hostname stays the lab's.
		if code, _, body := get(t, "crucible.localhost:"+port, "/", ""); code != http.StatusOK || body != "Crucible itself" {
			t.Fatalf("Crucible's Ingress: %d %q", code, body)
		}
		if code, _, body := get(t, host, "/", cookie); code != http.StatusOK || !strings.Contains(body, "The hearth is lit.") {
			t.Fatalf("the lab's host: %d %q", code, body)
		}
	})

	t.Run("after the lab ends: 404", func(t *testing.T) {
		if _, err := f.s.DB.Exec(ctx, `UPDATE lab_instances SET state = 'destroyed' WHERE id = $1`, inst.ID); err != nil {
			t.Fatal(err)
		}
		// The lab has ended in Crucible while its route still stands: Crucible's answer closes it at once.
		if code, _, _ := get(t, host, "/", cookie); code != http.StatusNotFound {
			t.Fatalf("after the lab ends: %d", code)
		}
		if err := h.Destroy(ctx, &Instance{ID: inst.ID}); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(3 * time.Minute)
		for {
			_, err := admin.CoreV1().Namespaces().Get(ctx, ns, metav1.GetOptions{})
			if apierrors.IsNotFound(err) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s still there 3 min after Destroy: %v", ns, err)
			}
			time.Sleep(5 * time.Second)
		}
		// Its route went with the namespace: the name is now unknown to the Gateway and falls through to Crucible's
		// host-less Ingress, as any other name does. Never the lab's page.
		if code, _, body := get(t, host, "/", cookie); code != http.StatusOK || body != "Crucible itself" {
			t.Fatalf("after the namespace is gone: %d %q", code, body)
		}
	})
}

func condition(parent any, typ string) bool {
	conds, _, _ := unstructured.NestedSlice(parent.(map[string]any), "conditions")
	for _, c := range conds {
		m := c.(map[string]any)
		if m["type"] == typ {
			return m["status"] == "True"
		}
	}
	return false
}

func route(ns, host string) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "gateway.networking.k8s.io/v1", "kind": "HTTPRoute",
		"metadata": map[string]any{"name": "claim", "namespace": ns},
		"spec": map[string]any{
			"parentRefs": []any{map[string]any{"name": "crucible-labs", "namespace": "crucible"}},
			"hostnames":  []any{host},
			"rules":      []any{map[string]any{"backendRefs": []any{map[string]any{"name": "hearth", "port": int64(80)}}}},
		},
	}}
}

func middleware() *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "traefik.io/v1alpha1", "kind": "Middleware", "metadata": map[string]any{"name": "open"},
		"spec": map[string]any{"headers": map[string]any{"customRequestHeaders": map[string]any{"X-Open": "1"}}},
	}}
}

func ingress() *networkingv1.Ingress {
	pt := networkingv1.PathTypePrefix
	return &networkingv1.Ingress{ObjectMeta: metav1.ObjectMeta{Name: "claim"}, Spec: networkingv1.IngressSpec{Rules: []networkingv1.IngressRule{{
		Host: "claim.lab.localhost", IngressRuleValue: networkingv1.IngressRuleValue{HTTP: &networkingv1.HTTPIngressRuleValue{Paths: []networkingv1.HTTPIngressPath{{
			Path: "/", PathType: &pt, Backend: networkingv1.IngressBackend{Service: &networkingv1.IngressServiceBackend{Name: "hearth", Port: networkingv1.ServiceBackendPort{Number: 80}}},
		}}}}}}}}
}

func endpointSlice(service string) *discoveryv1.EndpointSlice {
	return &discoveryv1.EndpointSlice{
		ObjectMeta:  metav1.ObjectMeta{Name: service + "-steer", Labels: map[string]string{discoveryv1.LabelServiceName: service}},
		AddressType: discoveryv1.AddressTypeIPv4,
		Ports:       []discoveryv1.EndpointPort{{Port: ptr.To(int32(8080))}},
		Endpoints:   []discoveryv1.Endpoint{{Addresses: []string{"10.96.0.10"}}},
	}
}
