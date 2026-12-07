package clusterlab

import (
	"strings"
	"testing"

	ap "crucible/internal/agentproto"
)

var spec = ap.ClusterSpec{Context: "kind", Toolbox: "tb:1", Charts: []ap.Chart{
	{Name: "web", Path: "charts/web", Values: "values/web.yaml", TimeoutS: 120},
	{Name: "db", Path: "charts/db", TimeoutS: 60},
}}

func eq(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestScripts(t *testing.T) {
	ns := Namespace("abc123abc123")
	eq(t, ns, "lab-abc123abc123")
	eq(t, NamespaceScript("abc123abc123"), "kubectl create namespace lab-abc123abc123 && kubectl label namespace lab-abc123abc123 app.kubernetes.io/managed-by=crucible crucible.lab=abc123abc123")
	eq(t, RenderScript(spec.Charts[0], ns), "rm -rf /tmp/charts/web && mkdir -p /tmp/charts && cp -r /lab/charts/web /tmp/charts/web && helm dependency build /tmp/charts/web >/dev/null && helm template --include-crds web /tmp/charts/web -n lab-abc123abc123 -f /lab/values/web.yaml")
	eq(t, RenderScript(spec.Charts[1], ns), "rm -rf /tmp/charts/db && mkdir -p /tmp/charts && cp -r /lab/charts/db /tmp/charts/db && helm dependency build /tmp/charts/db >/dev/null && helm template --include-crds db /tmp/charts/db -n lab-abc123abc123")
	eq(t, InstallScript(spec.Charts[0], ns), "helm upgrade --install web /tmp/charts/web -n lab-abc123abc123 -f /lab/values/web.yaml --wait --timeout 120s")
	eq(t, InstallScript(spec.Charts[1], ns), "helm upgrade --install db /tmp/charts/db -n lab-abc123abc123 --wait --timeout 60s")
	eq(t, UninstallScript(spec, ns), "helm uninstall db -n lab-abc123abc123 --wait --ignore-not-found; helm uninstall web -n lab-abc123abc123 --wait --ignore-not-found; kubectl delete namespace lab-abc123abc123 --ignore-not-found --wait=true --timeout=5m")
}

func TestCheckRendered(t *testing.T) {
	err := CheckRendered("web", []byte("kind: ClusterRole\n"), false)
	if err == nil || err.Error() != "chart web creates a ClusterRole, which is cluster-wide, but this lab doesn't declare cluster_wide; tell the training's editors" {
		t.Fatalf("got %v", err)
	}
	if err := CheckRendered("web", []byte("kind: ClusterRole\n"), true); err != nil {
		t.Fatal(err)
	}
	if err := CheckRendered("web", []byte("kind: Deployment\n"), false); err != nil {
		t.Fatal(err)
	}
}

func TestCheckSpec(t *testing.T) {
	if err := CheckSpec(spec); err != nil {
		t.Fatal(err)
	}
	bad := func(mut func(s *ap.ClusterSpec)) error {
		s := spec
		s.Charts = append([]ap.Chart(nil), spec.Charts...)
		mut(&s)
		return CheckSpec(s)
	}
	for name, mut := range map[string]func(*ap.ClusterSpec){
		"no context":     func(s *ap.ClusterSpec) { s.Context = "" },
		"flag toolbox":   func(s *ap.ClusterSpec) { s.Toolbox = "-v" },
		"no charts":      func(s *ap.ClusterSpec) { s.Charts = nil },
		"bad name":       func(s *ap.ClusterSpec) { s.Charts[0].Name = "Web;" },
		"escaping path":  func(s *ap.ClusterSpec) { s.Charts[0].Path = "../x" },
		"shell path":     func(s *ap.ClusterSpec) { s.Charts[0].Path = "a b" },
		"kubeconfig":     func(s *ap.ClusterSpec) { s.Charts[0].Values = "kubeconfig" },
		"escaping value": func(s *ap.ClusterSpec) { s.Charts[0].Values = "../v.yaml" },
		"no timeout":     func(s *ap.ClusterSpec) { s.Charts[0].TimeoutS = 0 },
	} {
		if err := bad(mut); err == nil {
			t.Errorf("%s: accepted", name)
		} else if name == "bad name" && !strings.Contains(err.Error(), `invalid chart "Web;"`) {
			t.Errorf("message: %v", err)
		}
	}
}

func TestReleases(t *testing.T) { eq(t, Releases(spec), "web db") }
