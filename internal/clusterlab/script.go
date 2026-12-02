// Package clusterlab builds the shell scripts that install a cluster lab's Helm charts. The laptop agent runs them in
// the lab's toolbox, the server runs the same text against a hosted cluster.
package clusterlab

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	ap "crucible/internal/agentproto"
)

var safePath = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)
var chartName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,51}[a-z0-9])?$`)
var kindLine = regexp.MustCompile(`(?m)^kind:\s*["']?([A-Za-z]+)`)

// Namespace is the lab's namespace.
func Namespace(id string) string { return "lab-" + id }

// CheckSpec refuses a spec whose names or paths could escape the lab's folder or the shell script.
func CheckSpec(s ap.ClusterSpec) error {
	if s.Context == "" || s.Toolbox == "" || strings.HasPrefix(s.Toolbox, "-") || len(s.Charts) == 0 {
		return errors.New("invalid cluster lab: context, toolbox and charts are required")
	}
	for _, ch := range s.Charts {
		if !chartName.MatchString(ch.Name) || !safePath.MatchString(ch.Path) || !filepath.IsLocal(filepath.FromSlash(ch.Path)) ||
			(ch.Values != "" && (!safePath.MatchString(ch.Values) || !filepath.IsLocal(filepath.FromSlash(ch.Values)) ||
				slices.Contains([]string{"kubeconfig", ".crucible-cluster"}, filepath.Clean(ch.Values)))) || ch.TimeoutS <= 0 {
			return fmt.Errorf("invalid chart %q", ch.Name)
		}
	}
	return nil
}

// Releases is the space-joined chart names: the toolbox's LAB_RELEASES.
func Releases(s ap.ClusterSpec) string {
	names := make([]string, len(s.Charts))
	for i, ch := range s.Charts {
		names[i] = ch.Name
	}
	return strings.Join(names, " ")
}

// NamespaceScript creates and labels the lab's namespace.
func NamespaceScript(id string) string {
	ns := Namespace(id)
	return "kubectl create namespace " + ns + " && kubectl label namespace " + ns +
		" app.kubernetes.io/managed-by=crucible crucible.lab=" + id
}

func workDir(ch ap.Chart) string { return "/tmp/charts/" + ch.Name } // /lab is read-only; helm dependency build writes into the chart

func valuesFlag(ch ap.Chart) string {
	if ch.Values == "" {
		return ""
	}
	return " -f /lab/" + ch.Values
}

// RenderScript copies the chart out of /lab, builds its dependencies and prints its manifests.
func RenderScript(ch ap.Chart, ns string) string {
	work := workDir(ch)
	return "rm -rf " + work + " && mkdir -p /tmp/charts && cp -r /lab/" + ch.Path + " " + work +
		" && helm dependency build " + work + " >/dev/null && helm template --include-crds " + ch.Name + " " + work + " -n " + ns + valuesFlag(ch)
}

// CheckRendered refuses a chart whose manifests hold a cluster-scoped kind the lab didn't declare.
func CheckRendered(chart string, rendered []byte, clusterWide bool) error {
	if clusterWide {
		return nil
	}
	for _, m := range kindLine.FindAllStringSubmatch(string(rendered), -1) {
		if ap.ClusterScopedKinds[m[1]] {
			return fmt.Errorf("chart %s creates a %s, which is cluster-wide, but this lab doesn't declare cluster_wide; tell the training's editors", chart, m[1])
		}
	}
	return nil
}

// InstallScript installs the chart RenderScript prepared.
func InstallScript(ch ap.Chart, ns string) string {
	return fmt.Sprintf("helm upgrade --install %s %s -n %s%s --wait --timeout %ds", ch.Name, workDir(ch), ns, valuesFlag(ch), ch.TimeoutS)
}

// UninstallScript removes the charts in reverse order, then the namespace.
func UninstallScript(s ap.ClusterSpec, ns string) string {
	var b strings.Builder
	for _, ch := range slices.Backward(s.Charts) {
		fmt.Fprintf(&b, "helm uninstall %s -n %s --wait --ignore-not-found; ", ch.Name, ns)
	}
	fmt.Fprintf(&b, "kubectl delete namespace %s --ignore-not-found --wait=true --timeout=5m", ns)
	return b.String()
}
