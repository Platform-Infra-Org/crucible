package labs

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	dynamicfake "k8s.io/client-go/dynamic/fake"

	"crucible/internal/apperr"
	"crucible/internal/content"
)

func testWeb(t *testing.T) LabWebConfig {
	t.Helper()
	c, err := ParseLabWeb("http://localhost:18080", "lab.localhost:18081", "http://crucible.crucible.svc.cluster.local:8080/api/lab-web/auth", "crucible/crucible-labs", "")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestParseLabWeb(t *testing.T) {
	const auth = "http://crucible.crucible.svc.cluster.local:8080/api/lab-web/auth"
	if c, err := ParseLabWeb("http://localhost:8080", "", "", "", ""); err != nil || c.On() {
		t.Fatalf("an empty domain turns lab web off: %+v %v", c, err)
	}
	c := testWeb(t)
	if c.Domain != "lab.localhost" || c.Port != "18081" || c.Scheme != "http" || c.ProxyNamespace != "kube-system" || c.Gateway != "crucible/crucible-labs" || c.AuthURL != auth {
		t.Fatalf("parsed: %+v", c)
	}
	// no port on the domain: the public URL's; none there either: none
	c, err := ParseLabWeb("https://Crucible.Example.com:8443/", "Lab.Example.com", auth, "crucible/crucible-labs", "traefik")
	if err != nil || c.Domain != "lab.example.com" || c.Port != "8443" || c.Scheme != "https" || c.ProxyNamespace != "traefik" {
		t.Fatalf("port from the public url: %+v %v", c, err)
	}
	if c, err := ParseLabWeb("http://localhost", "lab.localhost", auth, "crucible/crucible-labs", ""); err != nil || c.Port != "" {
		t.Fatalf("no port anywhere: %+v %v", c, err)
	}
	for _, bad := range [][5]string{
		{"ftp://localhost", "lab.localhost", auth, "crucible/crucible-labs"},
		{"http://localhost", "lab_x.localhost", auth, "crucible/crucible-labs"},
		{"http://localhost", "lab.localhost:x", auth, "crucible/crucible-labs"},
		{"http://localhost", "lab.localhost", "", "crucible/crucible-labs"},
		{"http://localhost", "lab.localhost", "/api/lab-web/auth", "crucible/crucible-labs"},
		{"http://localhost", "lab.localhost", auth, "crucible-labs"},
		{"http://localhost", "lab.localhost", auth, "crucible/Crucible_Labs"},
		{"http://localhost", "lab.localhost", auth, "crucible/crucible-labs", "Kube_System"},
	} {
		if _, err := ParseLabWeb(bad[0], bad[1], bad[2], bad[3], bad[4]); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestLabWebAddressAndHost(t *testing.T) {
	c := testWeb(t)
	if a := c.Address(testID, "argocd"); a != "http://argocd-"+testID+".lab.localhost:18081/" {
		t.Fatalf("address: %s", a)
	}
	for host, want := range map[string]bool{
		"argocd-" + testID + ".lab.localhost:18081": true,
		"argocd-" + testID + ".lab.localhost":       true, // the port is ignored
		"ArgoCD-" + testID + ".LAB.localhost:18081": true,
		"argocd-" + testID + ".lab.localhost.":      true,
		"argocd-" + testID + ".evil.localhost":      false, // foreign domain
		"argocd-" + testID + ".xlab.localhost":      false, // not a subdomain of it
		"argocd-" + testID + "lab.localhost":        false,
		"a.argocd-" + testID + ".lab.localhost":     false, // deeper
		"argocd" + testID + ".lab.localhost":        false, // no dash before the id
		"-" + testID + ".lab.localhost":             false, // no name
		"argocd-zz1234567890.lab.localhost":         false, // not a lab id
		"argocd_x-" + testID + ".lab.localhost":     false,
		"lab.localhost":                             false,
		"":                                          false,
	} {
		id, name, ok := c.parseHost(host)
		if ok != want || (ok && (id != testID || name != "argocd")) {
			t.Errorf("%q: %s %s %v", host, id, name, ok)
		}
	}
}

func TestLabWebObjects(t *testing.T) {
	c := testWeb(t)
	web := []content.LabWeb{{Name: "argocd", Service: "argocd-server", Port: 80}, {Name: "grafana", Service: "grafana", Port: 3000}}
	for _, vc := range []bool{false, true} {
		routes, mw, np := labWebObjects(c, testID, web, vc)
		ns := "lab-" + testID
		if len(routes) != 2 {
			t.Fatalf("routes: %d", len(routes))
		}
		r := routes[0]
		if r.GetAPIVersion() != "gateway.networking.k8s.io/v1" || r.GetKind() != "HTTPRoute" || r.GetName() != "web-argocd" || r.GetNamespace() != ns || r.GetLabels()[labLabel] != testID {
			t.Fatalf("route meta: %v", r.Object)
		}
		hosts, _, _ := unstructured.NestedStringSlice(r.Object, "spec", "hostnames")
		if !slices.Equal(hosts, []string{"argocd-" + testID + ".lab.localhost"}) {
			t.Errorf("hostnames: %v", hosts)
		}
		parents, _, _ := unstructured.NestedSlice(r.Object, "spec", "parentRefs")
		if p := parents[0].(map[string]any); len(parents) != 1 || p["namespace"] != "crucible" || p["name"] != "crucible-labs" || p["kind"] != "Gateway" || p["sectionName"] != "labs" {
			t.Errorf("parentRefs: %v", parents)
		}
		rules, _, _ := unstructured.NestedSlice(r.Object, "spec", "rules")
		rule := rules[0].(map[string]any)
		f := rule["filters"].([]any)[0].(map[string]any)
		if ext := f["extensionRef"].(map[string]any); len(rules) != 1 || f["type"] != "ExtensionRef" || ext["group"] != "traefik.io" || ext["kind"] != "Middleware" || ext["name"] != "lab-web-auth" {
			t.Errorf("filter: %v", f)
		}
		backend := rule["backendRefs"].([]any)[0].(map[string]any)
		want := "argocd-server"
		if vc {
			want = "argocd-server-x-lab-" + testID + "-x-vc"
		}
		if backend["name"] != want || backend["port"] != int64(80) {
			t.Errorf("vcluster=%v backend: %v", vc, backend)
		}
		if mw.GetAPIVersion() != "traefik.io/v1alpha1" || mw.GetKind() != "Middleware" || mw.GetName() != "lab-web-auth" || mw.GetNamespace() != ns {
			t.Errorf("middleware meta: %v", mw.Object)
		}
		if a, _, _ := unstructured.NestedString(mw.Object, "spec", "forwardAuth", "address"); a != c.AuthURL {
			t.Errorf("forwardAuth address: %q", a)
		}
		peer := np.Spec.Ingress[0].From[0]
		if np.Name != "lab-web" || np.Namespace != ns || len(np.Spec.PodSelector.MatchLabels) != 0 || !slices.Equal(np.Spec.PolicyTypes, []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}) ||
			peer.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != "kube-system" || peer.PodSelector.MatchLabels["app.kubernetes.io/name"] != "traefik" {
			t.Errorf("policy: %+v", np)
		}
	}
}

func TestLabWebTokensAndCookies(t *testing.T) {
	k, other := newWebKeys(), newWebKeys()
	now := time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)
	tok := k.token(testID, "argocd", 7, now)
	if u, ok := k.useToken(tok, testID, "argocd", now.Add(59*time.Second)); !ok || u != 7 {
		t.Fatalf("a fresh token: %d %v", u, ok)
	}
	ck := k.cookie(testID, "argocd", 7, now)
	if u, ok := k.checkCookie(ck, testID, "argocd", now.Add(8*time.Hour-time.Second)); !ok || u != 7 {
		t.Fatalf("a fresh cookie: %d %v", u, ok)
	}
	tamper := func(v string) string {
		b := []byte(v)
		b[len(b)-2] ^= 1
		return string(b)
	}
	for name, ok := range map[string]bool{
		"expired token":        mustNot(k.useToken(tok, testID, "argocd", now.Add(61*time.Second))),
		"token for other host": mustNot(k.useToken(tok, testID, "grafana", now)),
		"token for other lab":  mustNot(k.useToken(tok, "ba9876543210", "argocd", now)),
		"tampered token":       mustNot(k.useToken(tamper(tok), testID, "argocd", now)),
		"token of another key": mustNot(other.useToken(tok, testID, "argocd", now)),
		"other user in token":  mustNot(k.useToken("8"+tok[1:], testID, "argocd", now)),
		"token as a cookie":    mustNot(k.checkCookie(tok, testID, "argocd", now)),
		"cookie as a token":    mustNot(k.useToken(ck, testID, "argocd", now)),
		"expired cookie":       mustNot(k.checkCookie(ck, testID, "argocd", now.Add(8*time.Hour+time.Second))),
		"cookie for other web": mustNot(k.checkCookie(ck, testID, "grafana", now)),
		"cookie for other lab": mustNot(k.checkCookie(ck, "ba9876543210", "argocd", now)),
		"tampered cookie":      mustNot(k.checkCookie(tamper(ck), testID, "argocd", now)),
		"garbage":              mustNot(k.checkCookie("7.x.y", testID, "argocd", now)),
		"empty":                mustNot(k.checkCookie("", testID, "argocd", now)),
	} {
		if !ok {
			t.Errorf("%s: accepted", name)
		}
	}
}

func mustNot(_ int64, ok bool) bool { return !ok }

// An enter token works once: two links made in the same second differ, a used one is refused, and the used set
// forgets a token once it has expired (expiry refuses it from then on).
func TestLabWebTokensAreSingleUse(t *testing.T) {
	k := newWebKeys()
	now := time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)
	tok, tok2 := k.token(testID, "argocd", 7, now), k.token(testID, "argocd", 7, now)
	if tok == tok2 {
		t.Fatal("two links made in the same second are the same token")
	}
	if u, ok := k.useToken(tok, testID, "argocd", now); !ok || u != 7 {
		t.Fatalf("first use: %d %v", u, ok)
	}
	if _, ok := k.useToken(tok, testID, "argocd", now.Add(time.Second)); ok {
		t.Fatal("a used token is accepted again")
	}
	if _, ok := k.useToken(tok2, testID, "argocd", now.Add(time.Second)); !ok {
		t.Fatal("the other link was spent with the first")
	}
	later := now.Add(webTokenTTL + time.Second)
	if _, ok := k.useToken(k.token(testID, "argocd", 7, later), testID, "argocd", later); !ok {
		t.Fatal("a fresh token later")
	}
	if len(k.used) != 1 {
		t.Fatalf("expired tokens kept in the used set: %d", len(k.used))
	}
	if _, ok := k.useToken(tok, testID, "argocd", later); ok {
		t.Fatal("an expired, forgotten token is accepted")
	}
}

func TestProvisionCreatesLabWebObjects(t *testing.T) {
	ctx := context.Background()
	for _, iso := range []string{"", "namespace"} {
		cs := hostedCluster(installerSucceeded)
		dyn := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())
		h := hostedRunner(cs, &fakeExec{})
		h.Web, h.Dynamic = testWeb(t), dyn
		lab := hostedLab()
		lab.Cluster.Isolation = iso
		lab.Cluster.Web = []content.LabWeb{{Name: "argocd", Service: "argocd-server", Port: 80}}
		if err := h.ProvisionLab(ctx, &Instance{ID: testID}, lab); err != nil {
			t.Fatal(err)
		}
		ns := "lab-" + testID
		n, _ := cs.CoreV1().Namespaces().Get(ctx, ns, metav1.GetOptions{})
		if n.Labels["crucible.io/lab-web"] != "true" {
			t.Errorf("%q: namespace labels %v", iso, n.Labels)
		}
		if _, err := cs.NetworkingV1().NetworkPolicies(ns).Get(ctx, "lab-web", metav1.GetOptions{}); err != nil {
			t.Errorf("%q: policy: %v", iso, err)
		}
		var made []string
		for _, a := range dyn.Actions() {
			if a.GetVerb() == "create" {
				made = append(made, a.GetResource().Resource)
			}
		}
		if !slices.Equal(made, []string{"middlewares", "httproutes"}) {
			t.Errorf("%q: dynamic creates %v", iso, made)
		}
		r, err := dyn.Resource(httpRouteGVR).Namespace(ns).Get(ctx, "web-argocd", metav1.GetOptions{})
		if err != nil {
			t.Fatalf("%q: route: %v", iso, err)
		}
		backend, _, _ := unstructured.NestedSlice(r.Object, "spec", "rules")
		name := backend[0].(map[string]any)["backendRefs"].([]any)[0].(map[string]any)["name"]
		if (iso == "namespace") != (name == "argocd-server") {
			t.Errorf("%q: backend %v", iso, name)
		}
	}
}

func TestProvisionWithoutLabWebMakesNoWebObjects(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		on   bool
		web  []content.LabWeb
	}{
		{"lab web on, no entries", true, nil},
		{"entries, lab web off", false, []content.LabWeb{{Name: "argocd", Service: "argocd-server", Port: 80}}},
	} {
		cs := hostedCluster(installerSucceeded)
		dyn := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())
		h := hostedRunner(cs, &fakeExec{})
		h.Dynamic = dyn
		if tc.on {
			h.Web = testWeb(t)
		}
		lab := hostedLab()
		lab.Cluster.Web = tc.web
		if err := h.ProvisionLab(ctx, &Instance{ID: testID}, lab); err != nil {
			t.Fatal(err)
		}
		n, _ := cs.CoreV1().Namespaces().Get(ctx, "lab-"+testID, metav1.GetOptions{})
		if _, ok := n.Labels["crucible.io/lab-web"]; ok || len(dyn.Actions()) != 0 {
			t.Errorf("%s: label %v, dynamic actions %v", tc.name, n.Labels, dyn.Actions())
		}
		if _, err := cs.NetworkingV1().NetworkPolicies("lab-"+testID).Get(ctx, "lab-web", metav1.GetOptions{}); err == nil {
			t.Errorf("%s: a lab-web policy", tc.name)
		}
	}
}

// webFx is hostedFx with lab web on and the cluster lab offering argocd and grafana.
func webFx(t *testing.T) (*fx, *HostedClusterRunner) {
	t.Helper()
	f := hostedFx(t)
	h := f.s.Runners["cluster"].(ClusterLabRunner).Hosted
	h.Web = testWeb(t)
	f.s.Learn.State().Trainings["forge-101@abc"].Module("03-cluster-heat").Lab.Cluster.Web = []content.LabWeb{
		{Name: "argocd", Service: "argocd-server", Port: 80}, {Name: "grafana", Service: "grafana", Port: 3000}}
	return f, h
}

type authReq struct {
	host, uri string
	cookies   []string
}

func (f *fx) auth(t *testing.T, q authReq) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "/api/lab-web/auth", nil)
	r.Header.Set("X-Forwarded-Host", q.host)
	r.Header.Set("X-Forwarded-Uri", q.uri)
	r.Header.Set("X-Forwarded-Method", "GET")
	for _, c := range q.cookies {
		r.AddCookie(&http.Cookie{Name: labWebCookie, Value: c})
	}
	w := httptest.NewRecorder()
	f.s.LabWebAuth(w, r)
	return w
}

func TestLabWebAuthOutcomes(t *testing.T) {
	f, h := webFx(t)
	ctx := context.Background()
	in := f.hostedRow(t, f.u, "03-cluster-heat", Ready)
	host := "argocd-" + in.ID + ".lab.localhost:18081"
	k, now := f.s.labWebKeys(), f.clk.Now()

	// enter: a valid token for this host → 302 to / with the cookie
	enterURI := "/_crucible/enter?t=" + k.token(in.ID, "argocd", f.u.ID, now)
	w := f.auth(t, authReq{host: host, uri: enterURI})
	// absolute: Traefik resolves a relative Location against the auth URL, not the lab's host
	home := "http://argocd-" + in.ID + ".lab.localhost:18081/"
	if w.Code != http.StatusFound || w.Header().Get("Location") != home {
		t.Fatalf("enter: %d %v", w.Code, w.Header())
	}
	cs := w.Result().Cookies()
	if len(cs) != 1 {
		t.Fatalf("cookies: %v", cs)
	}
	c := cs[0]
	if c.Name != labWebCookie || c.Path != "/" || c.Domain != "" || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Secure || c.MaxAge != 8*3600 {
		t.Fatalf("cookie attributes: %+v", c)
	}
	if u, ok := k.checkCookie(c.Value, in.ID, "argocd", now); !ok || u != f.u.ID {
		t.Fatalf("the cookie's value: %d %v", u, ok)
	}

	// the same link again, without the cookie: refused, and no cookie (single use, spec §2.5)
	again := f.auth(t, authReq{host: host, uri: enterURI})
	if again.Code != http.StatusUnauthorized || len(again.Result().Cookies()) != 0 {
		t.Fatalf("a second enter with the same token: %d %v", again.Code, again.Result().Cookies())
	}

	// with the cookie: 200, on any path; a tossed bad cookie beside it changes nothing
	if w := f.auth(t, authReq{host: host, uri: "/applications", cookies: []string{c.Value}}); w.Code != http.StatusOK {
		t.Errorf("with the cookie: %d", w.Code)
	}
	if w := f.auth(t, authReq{host: host, uri: "/", cookies: []string{"1.2.bad", c.Value}}); w.Code != http.StatusOK {
		t.Errorf("with a tossed cookie first: %d", w.Code)
	}
	// an old enter link with the cookie: back to / without a new cookie
	if w := f.auth(t, authReq{host: host, uri: "/_crucible/enter?t=stale", cookies: []string{c.Value}}); w.Code != http.StatusFound || len(w.Result().Cookies()) != 0 || w.Header().Get("Location") != home {
		t.Errorf("stale enter with a cookie: %d %v %v", w.Code, w.Result().Cookies(), w.Header())
	}
	// the enter path however spelled is the enter path: never passed on to the app with its token
	for _, uri := range []string{"/_crucible/enter/", "//_crucible/enter", "/_crucible/./enter"} {
		w := f.auth(t, authReq{host: host, uri: uri + "?t=" + k.token(in.ID, "argocd", f.u.ID, now)})
		if w.Code != http.StatusFound || w.Header().Get("Location") != home || len(w.Result().Cookies()) != 1 {
			t.Errorf("enter as %q: %d %v", uri, w.Code, w.Header())
		}
	}
	// the rest of /_crucible/ is Crucible's: 404, cookie or not, never the app's
	for _, uri := range []string{"/_crucible/", "/_crucible", "/_crucible/other?t=x", "/_crucible/enter/x", "/_Crucible/enter/x", "/%5Fcrucible/other"} {
		if w := f.auth(t, authReq{host: host, uri: uri, cookies: []string{c.Value}}); w.Code != http.StatusNotFound {
			t.Errorf("%q with the cookie: %d", uri, w.Code)
		}
	}

	unauthorized := func(name string, q authReq) {
		t.Helper()
		w := f.auth(t, q)
		if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "Open this from your lab's page in Crucible.") ||
			!strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") || strings.Contains(w.Body.String(), "<script") || len(w.Result().Cookies()) != 0 {
			t.Errorf("%s: %d %q %v", name, w.Code, w.Body.String(), w.Header())
		}
	}
	unauthorized("no cookie", authReq{host: host, uri: "/"})
	unauthorized("an expired token", authReq{host: host, uri: "/_crucible/enter?t=" + k.token(in.ID, "argocd", f.u.ID, now.Add(-61*time.Second))})
	unauthorized("another web's cookie", authReq{host: host, uri: "/", cookies: []string{k.cookie(in.ID, "grafana", f.u.ID, now)}})
	// valid MACs for someone who may not see the lab: the permission is re-checked, not read from the cookie
	unauthorized("someone else's cookie", authReq{host: host, uri: "/", cookies: []string{k.cookie(in.ID, "argocd", f.other.ID, now)}})
	unauthorized("someone else's token", authReq{host: host, uri: "/_crucible/enter?t=" + k.token(in.ID, "argocd", f.other.ID, now)})
	// another lab's cookie, though both are ready
	theirs := f.hostedRow(t, f.other, "03-cluster-heat", Ready)
	unauthorized("another lab's cookie", authReq{host: host, uri: "/", cookies: []string{k.cookie(theirs.ID, "argocd", f.other.ID, now)}})

	notFound := func(name string, q authReq) {
		t.Helper()
		if w := f.auth(t, q); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d", name, w.Code)
		}
	}
	notFound("foreign host", authReq{host: "argocd-" + in.ID + ".evil.localhost", uri: "/", cookies: []string{c.Value}})
	notFound("no such lab", authReq{host: "argocd-0123456789ab.lab.localhost", uri: "/"})
	notFound("no such web entry", authReq{host: "kibana-" + in.ID + ".lab.localhost", uri: "/", cookies: []string{k.cookie(in.ID, "kibana", f.u.ID, now)}})
	prov := f.hostedRow(t, f.leader, "03-cluster-heat", Failed)
	notFound("not ready", authReq{host: "argocd-" + prov.ID + ".lab.localhost", uri: "/", cookies: []string{k.cookie(prov.ID, "argocd", f.leader.ID, now)}})

	// the lab ends: its UI closes at once, cookie or not
	if _, err := f.s.DB.Exec(ctx, `UPDATE lab_instances SET state = 'destroyed' WHERE id = $1`, in.ID); err != nil {
		t.Fatal(err)
	}
	notFound("after the lab ends", authReq{host: host, uri: "/", cookies: []string{c.Value}})

	// https: the cookie is Secure
	h.Web.Scheme = "https"
	w = f.auth(t, authReq{host: "argocd-" + theirs.ID + ".lab.localhost", uri: "/_crucible/enter?t=" + k.token(theirs.ID, "argocd", f.other.ID, now)})
	if cs := w.Result().Cookies(); w.Code != http.StatusFound || len(cs) != 1 || !cs[0].Secure {
		t.Errorf("https enter: %d %v", w.Code, cs)
	}
	// lab web off: 404
	h.Web = LabWebConfig{}
	notFound("lab web off", authReq{host: "argocd-" + theirs.ID + ".lab.localhost", uri: "/", cookies: []string{k.cookie(theirs.ID, "argocd", f.other.ID, now)}})
}

func TestOpenLabWeb(t *testing.T) {
	f, h := webFx(t)
	ctx := context.Background()
	in := f.hostedRow(t, f.u, "03-cluster-heat", Ready)
	link, err := f.s.OpenWeb(ctx, f.u, in.ID, "grafana")
	if err != nil {
		t.Fatal(err)
	}
	prefix := "http://grafana-" + in.ID + ".lab.localhost:18081/_crucible/enter?t="
	if !strings.HasPrefix(link.URL, prefix) {
		t.Fatalf("url: %s", link.URL)
	}
	if u, ok := f.s.labWebKeys().useToken(strings.TrimPrefix(link.URL, prefix), in.ID, "grafana", f.clk.Now()); !ok || u != f.u.ID {
		t.Fatalf("the link's token: %d %v", u, ok)
	}
	if _, err := f.s.OpenWeb(ctx, f.other, in.ID, "grafana"); !errors.Is(err, apperr.NotFound) {
		t.Errorf("someone who can't see the lab: %v", err)
	}
	if _, err := f.s.OpenWeb(ctx, f.u, in.ID, "kibana"); !errors.Is(err, apperr.NotFound) {
		t.Errorf("an unknown name: %v", err)
	}
	prov := f.hostedRow(t, f.leader, "03-cluster-heat", Failed)
	if _, err := f.s.OpenWeb(ctx, f.leader, prov.ID, "grafana"); !errors.Is(err, apperr.Conflict) {
		t.Errorf("not ready: %v", err)
	}
	h.Web = LabWebConfig{}
	if _, err := f.s.OpenWeb(ctx, f.u, in.ID, "grafana"); !errors.Is(err, apperr.NotFound) {
		t.Errorf("lab web off: %v", err)
	}
}

func TestLabViewWeb(t *testing.T) {
	f, h := webFx(t)
	ctx := context.Background()
	in := f.hostedRow(t, f.u, "03-cluster-heat", Ready)
	v, err := f.s.Get(ctx, f.u, in.ID)
	if err != nil || !slices.Equal(v.Web, []WebView{{Name: "argocd"}, {Name: "grafana"}}) {
		t.Fatalf("a ready hosted lab: %+v %v", v.Web, err)
	}
	prov := f.hostedRow(t, f.other, "03-cluster-heat", Failed)
	if v, err := f.s.Get(ctx, f.other, prov.ID); err != nil || v.Web != nil {
		t.Errorf("not ready: %+v %v", v.Web, err)
	}
	h.Web = LabWebConfig{}
	if v, err := f.s.Get(ctx, f.u, in.ID); err != nil || v.Web != nil {
		t.Errorf("lab web off: %+v %v", v.Web, err)
	}
}
