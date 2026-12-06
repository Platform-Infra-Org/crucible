package labs

import (
	"net/netip"
	"reflect"
	"testing"

	"crucible/internal/content"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

func hostedFixture(t *testing.T) hostedObjects {
	t.Helper()
	o, err := newHostedObjects("0123456789ab", "toolbox:1", netip.MustParseAddrPort("10.1.2.3:6443"), "web db", DefaultResources())
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func TestHostedQuotaAndLimits(t *testing.T) {
	o := hostedFixture(t)
	want := map[corev1.ResourceName]string{"pods": "40", "services": "30", "services.loadbalancers": "0", "services.nodeports": "0",
		"persistentvolumeclaims": "5", "requests.storage": "10Gi", "requests.cpu": "750m", "requests.memory": "2Gi",
		"limits.cpu": "8", "limits.memory": "8Gi", "limits.ephemeral-storage": "20Gi"}
	hard := o.Quota.Spec.Hard
	if len(hard) != len(want) {
		t.Fatalf("quota has %d entries, want %d", len(hard), len(want))
	}
	for k, v := range want {
		got := hard[k]
		if got.Cmp(resource.MustParse(v)) != 0 {
			t.Errorf("%s = %s, want %s", k, got.String(), v)
		}
	}
	l := o.Limits.Spec.Limits[0]
	for _, c := range []struct {
		got  corev1.ResourceList
		cpu  string
		mem  string
		name string
	}{{l.Default, "500m", "512Mi", "default"}, {l.DefaultRequest, "50m", "64Mi", "defaultRequest"}, {l.Max, "2", "2Gi", "max"}} {
		cpu, mem := c.got[corev1.ResourceCPU], c.got[corev1.ResourceMemory]
		if cpu.Cmp(resource.MustParse(c.cpu)) != 0 || mem.Cmp(resource.MustParse(c.mem)) != 0 {
			t.Errorf("%s = %v", c.name, c.got)
		}
	}
}

func TestHostedNetworkPolicies(t *testing.T) {
	o := hostedFixture(t)
	n := o.Network
	if len(n.Spec.PodSelector.MatchLabels) != 0 || len(n.Spec.Ingress) != 1 || len(n.Spec.Ingress[0].From) != 1 ||
		n.Spec.Ingress[0].From[0].PodSelector == nil || len(n.Spec.Ingress[0].From[0].PodSelector.MatchLabels) != 0 {
		t.Errorf("ingress must be only from same-namespace pods: %+v", n.Spec)
	}
	if len(n.Spec.Egress) != 3 {
		t.Fatalf("egress rules = %d, want same-namespace, dns, internet", len(n.Spec.Egress))
	}
	if ns := n.Spec.Egress[0].To[0]; ns.PodSelector == nil || ns.NamespaceSelector != nil {
		t.Errorf("first egress rule is not same-namespace pods: %+v", ns)
	}
	if !reflect.DeepEqual(n.Spec.Egress[1], dnsEgress()) {
		t.Error("second egress rule is not kube-dns")
	}
	ib := n.Spec.Egress[2].To[0].IPBlock
	if ib == nil || ib.CIDR != "0.0.0.0/0" || !reflect.DeepEqual(ib.Except, blockedEgress) {
		t.Errorf("internet rule = %+v", ib)
	}

	c := o.ControlAPI
	if c.Spec.PodSelector.MatchLabels[controlLabel] != "control" || len(c.Spec.PolicyTypes) != 1 || c.Spec.PolicyTypes[0] != "Egress" ||
		len(c.Spec.Ingress) != 0 || len(c.Spec.Egress) != 1 {
		t.Fatalf("control policy = %+v", c.Spec)
	}
	r := c.Spec.Egress[0]
	if len(r.To) != 1 || r.To[0].IPBlock == nil || r.To[0].IPBlock.CIDR != "10.1.2.3/32" || len(r.Ports) != 1 ||
		*r.Ports[0].Protocol != corev1.ProtocolTCP || r.Ports[0].Port.IntValue() != 6443 {
		t.Errorf("control egress = %+v", r)
	}
}

func TestHostedNamespaceAndInstaller(t *testing.T) {
	o := hostedFixture(t)
	if o.Namespace.Name != "lab-0123456789ab" || o.Namespace.Labels[labLabel] != "0123456789ab" ||
		o.Namespace.Labels["pod-security.kubernetes.io/enforce"] != "baseline" {
		t.Errorf("namespace = %+v", o.Namespace.ObjectMeta)
	}
	b := o.InstallerBinding
	if b.Name != "vcluster-installer" || b.RoleRef.Kind != "ClusterRole" || b.RoleRef.Name != "crucible-vcluster" ||
		len(b.Subjects) != 1 || b.Subjects[0].Kind != "ServiceAccount" || b.Subjects[0].Name != "vcluster-installer" || b.Subjects[0].Namespace != "lab-0123456789ab" {
		t.Errorf("binding = %+v", b)
	}
	p := o.Installer
	if p.Name != installerName || p.Labels[controlLabel] != "control" || p.Spec.ServiceAccountName != "vcluster-installer" ||
		p.Spec.RestartPolicy != corev1.RestartPolicyNever || *p.Spec.ActiveDeadlineSeconds != 600 ||
		!reflect.DeepEqual(p.Spec.InitContainers, []corev1.Container{imdsGuardContainer()}) {
		t.Errorf("installer pod = %+v", p.Spec)
	}
	c := p.Spec.Containers[0]
	cmd := `helm upgrade --install vc "$VCLUSTER_CHART" -n lab-0123456789ab -f /opt/crucible/vcluster/values.yaml --set exportKubeConfig.server=https://vc.lab-0123456789ab:443 --wait --timeout 5m`
	if c.Image != "toolbox:1" || !reflect.DeepEqual(c.Command, []string{"sh", "-c", cmd}) ||
		c.TerminationMessagePolicy != corev1.TerminationMessageFallbackToLogsOnError {
		t.Errorf("installer container = %+v", c)
	}
	if !reflect.DeepEqual(c.SecurityContext, o.Toolbox.Spec.Containers[0].SecurityContext) || *p.Spec.SecurityContext.FSGroup != 65532 ||
		!reflect.DeepEqual(c.Env, []corev1.EnvVar{{Name: "HOME", Value: "/tmp"}}) {
		t.Errorf("installer must run as the toolbox does, with a writable HOME: %+v %+v", c.SecurityContext, c.Env)
	}
}

func TestHostedToolbox(t *testing.T) {
	p := hostedFixture(t).Toolbox
	if p.Name != "lab" || p.Namespace != "lab-0123456789ab" || p.Labels[controlLabel] != "" || *p.Spec.AutomountServiceAccountToken ||
		*p.Spec.EnableServiceLinks || !reflect.DeepEqual(p.Spec.InitContainers, []corev1.Container{imdsGuardContainer()}) {
		t.Errorf("toolbox pod = %+v", p.ObjectMeta)
	}
	c := p.Spec.Containers[0]
	env := map[string]string{}
	for _, e := range c.Env {
		env[e.Name] = e.Value
	}
	for k, v := range map[string]string{"KUBECONFIG": "/tmp/kubeconfig", "LAB_NAMESPACE": "lab-0123456789ab", "LAB_ID": "0123456789ab",
		"LAB_RELEASES": "web db", "CRUCIBLE_CONTEXT": "crucible", "HOME": "/tmp"} {
		if env[k] != v {
			t.Errorf("env %s = %q, want %q", k, env[k], v)
		}
	}
	mounts := map[string]corev1.VolumeMount{}
	for _, m := range c.VolumeMounts {
		mounts[m.MountPath] = m
	}
	var secret, empty bool
	for _, v := range p.Spec.Volumes {
		secret = secret || (v.Secret != nil && v.Secret.SecretName == "vc-vc" && v.Name == mounts["/vcluster"].Name)
		empty = empty || (v.EmptyDir != nil && v.Name == mounts["/lab"].Name)
	}
	// The trainee's own kubeconfig: a 0600 copy pointed at the lab's namespace, in place before the pod is ready.
	cmd := "umask 077 && cp /vcluster/config /tmp/kubeconfig.new && KUBECONFIG=/tmp/kubeconfig.new kubectl config set-context --current --namespace lab-0123456789ab >/dev/null && mv /tmp/kubeconfig.new /tmp/kubeconfig && exec sleep infinity"
	if c.Name != toolboxContainer || c.Image != "toolbox:1" || !secret || !empty || !mounts["/vcluster"].ReadOnly ||
		!reflect.DeepEqual(c.Command, []string{"sh", "-c", cmd}) || c.ReadinessProbe == nil ||
		!reflect.DeepEqual(c.ReadinessProbe.Exec.Command, []string{"test", "-s", "/tmp/kubeconfig"}) {
		t.Errorf("toolbox container = %+v volumes %+v", c, p.Spec.Volumes)
	}
	sc := c.SecurityContext
	if sc == nil || !*sc.RunAsNonRoot || *sc.RunAsUser != 65532 || *sc.RunAsGroup != 65532 || *sc.AllowPrivilegeEscalation ||
		!reflect.DeepEqual(sc.Capabilities.Drop, []corev1.Capability{"ALL"}) || *p.Spec.SecurityContext.FSGroup != 65532 {
		t.Errorf("security context = %+v", sc)
	}
}

func TestHostedObjectsRejectBadInput(t *testing.T) {
	api := netip.MustParseAddrPort("10.1.2.3:6443")
	if _, err := newHostedObjects("../x", "t", api, "", DefaultResources()); err == nil {
		t.Error("bad id accepted")
	}
	if _, err := newHostedObjects("0123456789ab", "t", netip.AddrPort{}, "", DefaultResources()); err == nil {
		t.Error("zero api accepted")
	}
	if _, err := newHostedObjects("0123456789ab", "t", netip.MustParseAddrPort("0.0.0.0:6443"), "", DefaultResources()); err == nil {
		t.Error("unspecified api accepted")
	}
	if _, err := newHostedObjects("0123456789ab", "t", netip.MustParseAddrPort("10.1.2.3:0"), "", DefaultResources()); err == nil {
		t.Error("port 0 accepted")
	}
}

func TestHostedQuotaFollowsLabSize(t *testing.T) {
	pods := 60
	lab := &content.Lab{Cluster: &content.ClusterLab{Resources: &content.LabResources{Memory: "6Gi", MemoryLimit: "12Gi", Pods: &pods}}}
	res := ResourcesOf(lab)
	if def := DefaultResources(); res.CPU.Cmp(def.CPU) != 0 || res.Storage.Cmp(def.Storage) != 0 || res.CPULimit.Cmp(def.CPULimit) != 0 {
		t.Fatalf("unset fields keep defaults: %+v", res)
	}
	o, err := newHostedObjects("0123456789ab", "toolbox:1", netip.MustParseAddrPort("10.1.2.3:6443"), "web", res)
	if err != nil {
		t.Fatal(err)
	}
	h := o.Quota.Spec.Hard
	for name, want := range map[corev1.ResourceName]string{corev1.ResourceRequestsMemory: "6Gi", corev1.ResourceLimitsMemory: "12Gi", corev1.ResourcePods: "60", corev1.ResourceRequestsCPU: "750m", corev1.ResourceRequestsStorage: "10Gi"} {
		if got := h[name]; got.Cmp(resource.MustParse(want)) != 0 {
			t.Errorf("%s = %s, want %s", name, got.String(), want)
		}
	}
	if d := ResourcesOf(&content.Lab{}); d.Pods != 40 {
		t.Fatalf("no block gives defaults: %+v", d)
	}
}

func TestResourcesOfNoBlockIsDefault(t *testing.T) {
	got, want := ResourcesOf(&content.Lab{Cluster: &content.ClusterLab{}}), DefaultResources()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

// No lab pod may take Crucible's own priority or a system one: a quota of zero pods at those priorities in every lab
// namespace, hosted or not.
func TestLabNamespacesReservePlatformPriorities(t *testing.T) {
	for name, q := range map[string]*corev1.ResourceQuota{
		"hosted":    hostedFixture(t).Reserved,
		"workspace": clusterObjects(testID, "compose.yaml", false).Reserved,
	} {
		if q == nil || q.Namespace == "" || len(q.Spec.Hard) != 1 || q.Spec.Hard.Pods().String() != "0" || q.Spec.ScopeSelector == nil ||
			len(q.Spec.ScopeSelector.MatchExpressions) != 1 {
			t.Fatalf("%s: %+v", name, q)
		}
		e := q.Spec.ScopeSelector.MatchExpressions[0]
		if e.ScopeName != corev1.ResourceQuotaScopePriorityClass || e.Operator != corev1.ScopeSelectorOpIn ||
			!reflect.DeepEqual(e.Values, []string{"crucible-platform", "system-cluster-critical", "system-node-critical"}) {
			t.Errorf("%s: %+v", name, e)
		}
	}
}

func namespaceFixture(t *testing.T) namespaceObjects {
	t.Helper()
	res := ResourcesOf(&content.Lab{Cluster: &content.ClusterLab{Isolation: "namespace"}})
	o, err := newNamespaceObjects("0123456789ab", "toolbox:1", netip.MustParseAddrPort("10.1.2.3:6443"), "web db", res)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

// A namespace lab sits behind the same fence as a vCluster lab, sized from the namespace defaults.
func TestNamespaceLabFence(t *testing.T) {
	o, vc := namespaceFixture(t), hostedFixture(t)
	if !reflect.DeepEqual(o.Namespace, vc.Namespace) || !reflect.DeepEqual(o.Reserved, vc.Reserved) || !reflect.DeepEqual(o.Limits, vc.Limits) ||
		!reflect.DeepEqual(o.Network, vc.Network) || !reflect.DeepEqual(o.ControlAPI, vc.ControlAPI) {
		t.Fatal("a namespace lab's namespace, limits and policies must be a vCluster lab's")
	}
	want := map[corev1.ResourceName]string{"pods": "10", "requests.cpu": "250m", "requests.memory": "512Mi", "limits.cpu": "2",
		"limits.memory": "2Gi", "requests.storage": "5Gi", "services.loadbalancers": "0", "services.nodeports": "0"}
	for k, v := range want {
		if got := o.Quota.Spec.Hard[k]; got.Cmp(resource.MustParse(v)) != 0 {
			t.Errorf("%s = %s, want %s", k, got.String(), v)
		}
	}
}

func TestNamespaceLabAccount(t *testing.T) {
	o := namespaceFixture(t)
	if o.SA.Name != "lab" || o.SA.Namespace != "lab-0123456789ab" || o.SA.Labels[labLabel] != "0123456789ab" {
		t.Errorf("service account = %+v", o.SA.ObjectMeta)
	}
	b := o.Binding
	if b.Name != "lab" || b.Namespace != "lab-0123456789ab" || b.RoleRef.APIGroup != "rbac.authorization.k8s.io" || b.RoleRef.Kind != "ClusterRole" ||
		b.RoleRef.Name != "crucible-lab-namespace" || len(b.Subjects) != 1 || b.Subjects[0].Kind != "ServiceAccount" ||
		b.Subjects[0].Name != "lab" || b.Subjects[0].Namespace != "lab-0123456789ab" {
		t.Errorf("binding = %+v", b)
	}
}

func TestNamespaceLabToolbox(t *testing.T) {
	p, vc := namespaceFixture(t).Toolbox, hostedFixture(t).Toolbox
	if p.Name != "lab" || p.Namespace != "lab-0123456789ab" || p.Labels[controlLabel] != "control" || p.Labels[labLabel] != "0123456789ab" ||
		p.Spec.ServiceAccountName != "lab" || !*p.Spec.AutomountServiceAccountToken || *p.Spec.EnableServiceLinks ||
		p.Spec.RestartPolicy != corev1.RestartPolicyNever || !reflect.DeepEqual(p.Spec.InitContainers, []corev1.Container{imdsGuardContainer()}) ||
		!reflect.DeepEqual(p.Spec.SecurityContext, vc.Spec.SecurityContext) {
		t.Errorf("toolbox pod = %+v %+v", p.ObjectMeta, p.Spec)
	}
	c := p.Spec.Containers[0]
	// The trainee's kubeconfig: the pod's own token (read on every call, so it rotates) and CA, pointed at the lab's
	// namespace, mode 600, in place before the pod is ready.
	cmd := "umask 077 && export KUBECONFIG=/tmp/kubeconfig.new && " +
		"kubectl config set-cluster crucible --server=https://kubernetes.default.svc --certificate-authority=/var/run/secrets/kubernetes.io/serviceaccount/ca.crt --embed-certs=true >/dev/null && " +
		"kubectl config set users.lab.tokenFile /var/run/secrets/kubernetes.io/serviceaccount/token >/dev/null && " +
		"kubectl config set-context crucible --cluster=crucible --user=lab --namespace=lab-0123456789ab >/dev/null && " +
		"kubectl config use-context crucible >/dev/null && mv /tmp/kubeconfig.new /tmp/kubeconfig && exec sleep infinity"
	if c.Name != toolboxContainer || c.Image != "toolbox:1" || !reflect.DeepEqual(c.Command, []string{"sh", "-c", cmd}) ||
		!reflect.DeepEqual(c.ReadinessProbe, vc.Spec.Containers[0].ReadinessProbe) || !reflect.DeepEqual(c.Env, vc.Spec.Containers[0].Env) ||
		!reflect.DeepEqual(c.SecurityContext, vc.Spec.Containers[0].SecurityContext) {
		t.Errorf("toolbox container = %+v", c)
	}
	if len(p.Spec.Volumes) != 1 || p.Spec.Volumes[0].EmptyDir == nil || len(c.VolumeMounts) != 1 || c.VolumeMounts[0].MountPath != "/lab" {
		t.Errorf("only /lab is mounted (no vCluster secret): %+v %+v", p.Spec.Volumes, c.VolumeMounts)
	}
}

func TestNamespaceObjectsRejectBadInput(t *testing.T) {
	if _, err := newNamespaceObjects("../x", "t", netip.MustParseAddrPort("10.1.2.3:6443"), "", DefaultResources()); err == nil {
		t.Error("bad id accepted")
	}
	if _, err := newNamespaceObjects("0123456789ab", "t", netip.MustParseAddrPort("0.0.0.0:6443"), "", DefaultResources()); err == nil {
		t.Error("unspecified api accepted")
	}
}
