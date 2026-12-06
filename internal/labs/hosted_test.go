package labs

import (
	"bytes"
	"context"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
	"k8s.io/client-go/tools/remotecommand"
	utilexec "k8s.io/client-go/util/exec"

	ap "crucible/internal/agentproto"
	"crucible/internal/clusterlab"
	"crucible/internal/content"
	"crucible/internal/yamlx"
)

func hostedLab() *content.Lab {
	return &content.Lab{Dir: "../../examples/forge-101/modules/03-cluster-heat/lab", Cluster: &content.ClusterLab{Charts: []content.ClusterChart{
		{Name: "forge", Path: "charts/forge", Timeout: yamlx.Duration(3 * time.Minute)},
		{Name: "extra", Path: "charts/forge", Values: "values.yaml", Timeout: yamlx.Duration(time.Minute)},
	}}}
}

// hostedCluster is a fake host cluster: the kubernetes endpoints and one Ready node (8 CPU, 32Gi) exist, the installer
// pod finishes as installer says, and the lab pod is ready at once.
func hostedCluster(installer func(*corev1.Pod)) *fake.Clientset {
	cs := fake.NewClientset(&corev1.Endpoints{
		ObjectMeta: metav1.ObjectMeta{Name: "kubernetes", Namespace: "default"},
		Subsets: []corev1.EndpointSubset{{
			Addresses: []corev1.EndpointAddress{{IP: "10.0.0.5"}},
			Ports:     []corev1.EndpointPort{{Name: "https", Port: 6443, Protocol: "TCP"}},
		}},
	}, node("node", true, false, "8", "32Gi"))
	onPodCreate(cs, func(p *corev1.Pod) {
		switch p.Name {
		case installerName:
			installer(p)
		case labPod:
			podReady(p)
		}
	})
	return cs
}

func installerSucceeded(p *corev1.Pod) { p.Status.Phase = corev1.PodSucceeded }

func hostedRunner(cs *fake.Clientset, fe *fakeExec) *HostedClusterRunner {
	return &HostedClusterRunner{Kube: testRunner(cs, fe), Toolbox: "toolbox:1"}
}

func TestHostedProvisionOrderAndScripts(t *testing.T) {
	cs := hostedCluster(installerSucceeded)
	fe := &fakeExec{}
	lab := hostedLab()
	if err := hostedRunner(cs, fe).ProvisionLab(context.Background(), &Instance{ID: testID}, lab); err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, a := range cs.Actions() {
		if a.GetVerb() == "create" {
			o := a.(k8stesting.CreateAction).GetObject().(metav1.Object)
			order = append(order, a.GetResource().Resource+"/"+o.GetName())
		}
	}
	want := []string{"namespaces/lab-" + testID, "resourcequotas/lab-quota", "resourcequotas/" + reservedQuotaName,
		"limitranges/lab-limits", "networkpolicies/lab-default-deny", "networkpolicies/lab-control-api", "serviceaccounts/vcluster-installer",
		"rolebindings/vcluster-installer", "pods/vcluster-installer", "pods/lab"}
	if !slices.Equal(order, want) {
		t.Fatalf("create order:\n got %v\nwant %v", order, want)
	}
	np, err := cs.NetworkingV1().NetworkPolicies("lab-"+testID).Get(context.Background(), "lab-control-api", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if r := np.Spec.Egress[0]; r.To[0].IPBlock.CIDR != "10.0.0.5/32" || r.Ports[0].Port.IntValue() != 6443 {
		t.Fatalf("control api egress = %+v", r)
	}
	tb, _ := cs.CoreV1().Pods("lab-"+testID).Get(context.Background(), labPod, metav1.GetOptions{})
	if i := slices.IndexFunc(tb.Spec.Containers[0].Env, func(e corev1.EnvVar) bool { return e.Name == "LAB_RELEASES" }); i < 0 ||
		tb.Spec.Containers[0].Env[i].Value != "forge extra" {
		t.Fatalf("LAB_RELEASES: %+v", tb.Spec.Containers[0].Env)
	}

	ns := "lab-" + testID
	spec := clusterSpec(lab, HostedContext, "toolbox:1")
	wantCmds := [][]string{{"tar", "xzf", "-", "-C", "/lab"}, {"sh", "-c", clusterlab.NamespaceScript(testID)}}
	for _, ch := range spec.Charts {
		wantCmds = append(wantCmds, []string{"sh", "-c", clusterlab.RenderScript(ch, ns)}, []string{"sh", "-c", clusterlab.InstallScript(ch, ns)})
	}
	if len(fe.calls) != len(wantCmds) {
		t.Fatalf("exec calls: %+v", fe.calls)
	}
	for i, c := range fe.calls {
		if c.ns != ns || c.pod != labPod || c.container != toolboxContainer || !slices.Equal(c.cmd, wantCmds[i]) {
			t.Fatalf("exec %d:\n got %+v\nwant %q", i, c, wantCmds[i])
		}
	}
	if names := tarNames(t, fe.calls[0].stdin); !strings.Contains(names, "charts/") || strings.Contains(names, "checks/") {
		t.Fatalf("bundle: %s", names)
	}
}

// A namespace lab: no installer and no vCluster. The lab's own account and its binding, then the toolbox, then the
// charts straight into lab-<id> (which exists already, so no namespace script).
func TestNamespaceLabProvisionOrderAndScripts(t *testing.T) {
	cs := hostedCluster(func(*corev1.Pod) { t.Fatal("a namespace lab has no installer") })
	fe := &fakeExec{}
	lab := hostedLab()
	lab.Cluster.Isolation = "namespace"
	if err := hostedRunner(cs, fe).ProvisionLab(context.Background(), &Instance{ID: testID}, lab); err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, a := range cs.Actions() {
		if a.GetVerb() == "create" {
			o := a.(k8stesting.CreateAction).GetObject().(metav1.Object)
			order = append(order, a.GetResource().Resource+"/"+o.GetName())
		}
	}
	want := []string{"namespaces/lab-" + testID, "resourcequotas/lab-quota", "resourcequotas/" + reservedQuotaName,
		"limitranges/lab-limits", "networkpolicies/lab-default-deny", "networkpolicies/lab-control-api", "serviceaccounts/lab",
		"rolebindings/lab", "pods/lab"}
	if !slices.Equal(order, want) {
		t.Fatalf("create order:\n got %v\nwant %v", order, want)
	}
	ns := "lab-" + testID
	q, _ := cs.CoreV1().ResourceQuotas(ns).Get(context.Background(), "lab-quota", metav1.GetOptions{})
	if cpu := q.Spec.Hard[corev1.ResourceRequestsCPU]; cpu.String() != "250m" {
		t.Fatalf("a namespace lab is sized from its own kind's defaults: %s", cpu.String())
	}
	tb, _ := cs.CoreV1().Pods(ns).Get(context.Background(), labPod, metav1.GetOptions{})
	if tb.Spec.ServiceAccountName != "lab" {
		t.Fatalf("toolbox runs as %q", tb.Spec.ServiceAccountName)
	}

	spec := clusterSpec(lab, HostedContext, "toolbox:1")
	wantCmds := [][]string{{"tar", "xzf", "-", "-C", "/lab"}}
	for _, ch := range spec.Charts {
		wantCmds = append(wantCmds, []string{"sh", "-c", clusterlab.RenderScript(ch, ns)}, []string{"sh", "-c", clusterlab.InstallScript(ch, ns)})
	}
	if len(fe.calls) != len(wantCmds) {
		t.Fatalf("exec calls: %+v", fe.calls)
	}
	for i, c := range fe.calls {
		if c.ns != ns || c.pod != labPod || c.container != toolboxContainer || !slices.Equal(c.cmd, wantCmds[i]) {
			t.Fatalf("exec %d:\n got %+v\nwant %q", i, c, wantCmds[i])
		}
	}
}

func TestHostedInstallerFailureStops(t *testing.T) {
	cs := hostedCluster(func(p *corev1.Pod) { p.Status.Phase = corev1.PodFailed; p.Status.Message = "boom" })
	fe := &fakeExec{}
	err := hostedRunner(cs, fe).ProvisionLab(context.Background(), &Instance{ID: testID}, hostedLab())
	if err == nil || !strings.Contains(err.Error(), "installing the virtual cluster") || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v", err)
	}
	if _, err := cs.CoreV1().Pods("lab-"+testID).Get(context.Background(), labPod, metav1.GetOptions{}); err == nil {
		t.Fatal("the lab pod must not be created after a failed install")
	}
	if len(fe.calls) != 0 {
		t.Fatalf("nothing may be executed: %+v", fe.calls)
	}
}

func TestHostedRefusesUndeclaredClusterWideKinds(t *testing.T) {
	for _, iso := range []string{"", "namespace"} {
		fe := &fakeExec{fn: func(_ context.Context, cmd []string, o remotecommand.StreamOptions) error {
			if strings.Contains(strings.Join(cmd, " "), "helm template") {
				_, _ = o.Stdout.Write([]byte("apiVersion: apiextensions.k8s.io/v1\nkind: CustomResourceDefinition\n"))
			}
			return nil
		}}
		lab := hostedLab()
		lab.Cluster.Isolation = iso
		err := hostedRunner(hostedCluster(installerSucceeded), fe).ProvisionLab(context.Background(), &Instance{ID: testID}, lab)
		if err == nil || !strings.Contains(err.Error(), "doesn't declare cluster_wide") {
			t.Fatalf("%q: err = %v", iso, err)
		}
		for _, c := range fe.calls {
			if strings.Contains(strings.Join(c.cmd, " "), "helm upgrade") {
				t.Fatalf("%q: a refused chart must not be installed", iso)
			}
		}
	}
}

func TestHostedNeedsTheAPIAddress(t *testing.T) {
	cs := fake.NewClientset()
	err := hostedRunner(cs, &fakeExec{}).ProvisionLab(context.Background(), &Instance{ID: testID}, hostedLab())
	if err == nil || !strings.Contains(err.Error(), "hosted cluster labs: cannot read the Kubernetes API address") {
		t.Fatalf("err = %v", err)
	}
	for _, a := range cs.Actions() {
		if a.GetVerb() == "create" {
			t.Fatalf("nothing may be created: %v", a)
		}
	}
}

func TestHostedProvisionRejectsBadInput(t *testing.T) {
	cs := hostedCluster(installerSucceeded)
	h := hostedRunner(cs, &fakeExec{})
	bad := hostedLab()
	bad.Cluster.Charts[0].Path = "../x"
	for _, tc := range []struct {
		id  string
		lab *content.Lab
	}{{"../x", hostedLab()}, {testID, &content.Lab{}}, {testID, bad}} {
		if err := h.ProvisionLab(context.Background(), &Instance{ID: tc.id}, tc.lab); err == nil {
			t.Fatalf("%+v must be refused", tc)
		}
	}
	if err := h.Provision(context.Background(), &Instance{ID: testID}, nil, "compose.yaml"); err == nil {
		t.Fatal("Provision must point at ProvisionLab")
	}
	for _, a := range cs.Actions() {
		if a.GetVerb() == "create" {
			t.Fatalf("nothing may be created: %v", a)
		}
	}
}

func TestHostedRunScript(t *testing.T) {
	fe := &fakeExec{}
	h := hostedRunner(fake.NewClientset(), fe)
	evil := `$(touch /tmp/pwned); ' " ; rm -rf /`
	if _, err := h.RunScript(context.Background(), &Instance{ID: testID},
		ScriptSpec{Service: "toolbox", Script: []byte("echo hi"), Env: map[string]string{"CRUCIBLE_ANSWER": evil, "A": "1"}, Timeout: 30 * time.Second}); err != nil {
		t.Fatal(err)
	}
	c := fe.last()
	want := []string{"timeout", "-s", "KILL", "35", "env", "A=1", "CRUCIBLE_ANSWER=" + evil, "bash", "-s"}
	if !slices.Equal(c.cmd, want) || c.tty || string(c.stdin) != "echo hi" || c.ns != "lab-"+testID || c.pod != labPod || c.container != toolboxContainer {
		t.Fatalf("exec:\n got %+v\nwant %q", c, want)
	}
	for _, tc := range []struct{ id, svc string }{{"x", "toolbox"}, {testID, "shell"}, {testID, ""}} {
		if _, err := h.RunScript(context.Background(), &Instance{ID: tc.id}, ScriptSpec{Service: tc.svc, Timeout: time.Second}); err == nil {
			t.Fatalf("%+v must be refused", tc)
		}
		if _, err := h.OpenPTY(context.Background(), &Instance{ID: tc.id}, tc.svc, 80, 24); err == nil {
			t.Fatalf("pty %+v must be refused", tc)
		}
	}
	if len(fe.calls) != 1 {
		t.Fatalf("nothing more may be executed: %+v", fe.calls)
	}
}

func TestHostedRunScriptExitCodes(t *testing.T) {
	fe := &fakeExec{fn: func(_ context.Context, _ []string, o remotecommand.StreamOptions) error {
		_, _ = o.Stdout.Write([]byte("nope"))
		return utilexec.CodeExitError{Err: errors.New("command terminated with exit code 3"), Code: 3}
	}}
	res, err := hostedRunner(fake.NewClientset(), fe).RunScript(context.Background(), &Instance{ID: testID},
		ScriptSpec{Service: "toolbox", Script: []byte("exit 3"), Timeout: time.Second})
	if err != nil || res.ExitCode != 3 || res.Output != "nope" || res.TimedOut {
		t.Fatalf("%+v %v", res, err)
	}
	fe.fn = func(context.Context, []string, remotecommand.StreamOptions) error {
		return errors.New("pods \"lab\" not found")
	}
	if _, err := hostedRunner(fake.NewClientset(), fe).RunScript(context.Background(), &Instance{ID: testID},
		ScriptSpec{Service: "toolbox", Timeout: time.Second}); err == nil {
		t.Fatal("an exec that could not run is an error, not a failed check")
	}
}

func TestHostedRunScriptTimeoutCapAndCancel(t *testing.T) {
	hang := &fakeExec{fn: func(ctx context.Context, _ []string, _ remotecommand.StreamOptions) error {
		<-ctx.Done()
		return ctx.Err()
	}}
	start := time.Now()
	res, err := hostedRunner(fake.NewClientset(), hang).RunScript(context.Background(), &Instance{ID: testID},
		ScriptSpec{Service: "toolbox", Script: []byte("sleep 600"), Timeout: 50 * time.Millisecond})
	if err != nil || !res.TimedOut || res.ExitCode != -1 || !strings.HasSuffix(res.Output, "[crucible] script timed out") || time.Since(start) > 2*time.Second {
		t.Fatalf("timeout: %+v %v after %v", res, err, time.Since(start))
	}

	flood := &fakeExec{fn: func(_ context.Context, _ []string, o remotecommand.StreamOptions) error {
		_, _ = o.Stdout.Write(bytes.Repeat([]byte("x"), 100<<10))
		return nil
	}}
	res, err = hostedRunner(fake.NewClientset(), flood).RunScript(context.Background(), &Instance{ID: testID},
		ScriptSpec{Service: "toolbox", Timeout: time.Second})
	if err != nil || len(res.Output) != ap.MaxOutput {
		t.Fatalf("output cap: %d %v", len(res.Output), err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(20*time.Millisecond, cancel)
	res, err = hostedRunner(fake.NewClientset(), hang).RunScript(ctx, &Instance{ID: testID},
		ScriptSpec{Service: "toolbox", Timeout: 10 * time.Second})
	if err == nil || res.TimedOut {
		t.Fatalf("a cancelled request is an error, not a timed-out check: %+v %v", res, err)
	}
}

func TestHostedPTY(t *testing.T) {
	sizes := make(chan remotecommand.TerminalSize, 8)
	fe := &fakeExec{fn: echoUpper(sizes)}
	p, err := hostedRunner(fake.NewClientset(), fe).OpenPTY(context.Background(), &Instance{ID: testID}, "toolbox", 120, 32)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if s := <-sizes; s.Width != 120 || s.Height != 32 {
		t.Fatalf("initial size %+v", s)
	}
	if _, err := p.Write([]byte("hi\n")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 16)
	if n, err := p.Read(buf); err != nil || string(buf[:n]) != "HI\n" {
		t.Fatalf("read %q %v", buf[:n], err)
	}
	c := fe.last()
	if !c.tty || c.pod != labPod || c.container != toolboxContainer || !slices.Equal(c.cmd, []string{"bash", "-l"}) {
		t.Fatalf("pty exec: %+v", c)
	}
}

func TestHostedDestroy(t *testing.T) {
	cs := fake.NewClientset(labNS(testID, false))
	h := hostedRunner(cs, &fakeExec{})
	if err := h.Destroy(context.Background(), &Instance{ID: testID}); err != nil {
		t.Fatal(err)
	}
	if _, err := cs.CoreV1().Namespaces().Get(context.Background(), "lab-"+testID, metav1.GetOptions{}); err == nil {
		t.Fatal("the namespace must be gone")
	}
	if err := h.Destroy(context.Background(), &Instance{ID: testID}); err != nil {
		t.Fatalf("a missing namespace is success: %v", err)
	}
}

// A chart too big to hold is refused: checking only part of it could miss a cluster-wide kind.
func TestHostedRefusesOversizedManifests(t *testing.T) {
	fe := &fakeExec{fn: func(_ context.Context, cmd []string, o remotecommand.StreamOptions) error {
		if strings.Contains(strings.Join(cmd, " "), "helm template") {
			_, _ = o.Stdout.Write(bytes.Repeat([]byte("x"), maxManifests))
			if _, err := o.Stdout.Write([]byte("\nkind: ClusterRole\n")); err != nil {
				return err
			}
		}
		return nil
	}}
	err := hostedRunner(hostedCluster(installerSucceeded), fe).ProvisionLab(context.Background(), &Instance{ID: testID}, hostedLab())
	if err == nil || !strings.Contains(err.Error(), "renders more than 16 MiB") {
		t.Fatalf("err = %v", err)
	}
}

// The control pods' policy is IPv4: an IPv6 endpoint address is skipped, and an endpoint without an https port is no
// address at all.
func TestHostedAPIAddress(t *testing.T) {
	ep := func(ports []corev1.EndpointPort, ips ...string) *HostedClusterRunner {
		var addrs []corev1.EndpointAddress
		for _, ip := range ips {
			addrs = append(addrs, corev1.EndpointAddress{IP: ip})
		}
		cs := fake.NewClientset(&corev1.Endpoints{ObjectMeta: metav1.ObjectMeta{Name: "kubernetes", Namespace: "default"},
			Subsets: []corev1.EndpointSubset{{Addresses: addrs, Ports: ports}}})
		return hostedRunner(cs, &fakeExec{})
	}
	https := []corev1.EndpointPort{{Name: "https", Port: 6443}}
	got, err := ep(https, "fd00::1", "10.0.0.5").apiAddress(context.Background())
	if err != nil || got != netip.MustParseAddrPort("10.0.0.5:6443") {
		t.Fatalf("IPv6 first: %v %v", got, err)
	}
	if _, err := ep(https, "fd00::1").apiAddress(context.Background()); !errors.Is(err, errNoAPIAddress) {
		t.Fatalf("IPv6 only: %v", err)
	}
	if _, err := ep([]corev1.EndpointPort{{Name: "metrics", Port: 9100}}, "10.0.0.5").apiAddress(context.Background()); !errors.Is(err, errNoAPIAddress) {
		t.Fatalf("no https port: %v", err)
	}
}

// A create that fails names the object.
func TestHostedCreateErrorNamesTheObject(t *testing.T) {
	cs := hostedCluster(installerSucceeded)
	cs.PrependReactor("create", "limitranges", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("admission webhook denied")
	})
	err := hostedRunner(cs, &fakeExec{}).ProvisionLab(context.Background(), &Instance{ID: testID}, hostedLab())
	if err == nil || !strings.HasPrefix(err.Error(), "creating limit range lab-limits: admission webhook denied") {
		t.Fatalf("err = %v", err)
	}
}
