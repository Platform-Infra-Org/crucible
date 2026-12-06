package labs

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"

	"crucible/internal/apperr"
	"crucible/internal/auth"
	"crucible/internal/content"
	"crucible/internal/httpx"
)

// Lab web UIs (spec 2026-12-06 §2): a hosted lab's declared Services, each on its own origin <name>-<id>.<domain>,
// routed by Traefik through a per-lab Gateway API HTTPRoute whose forwardAuth asks LabWebAuth on every request.

const (
	labWebLabel  = "crucible.io/lab-web" // "true" on a lab namespace whose routes the Gateway admits
	labWebCookie = "crucible_lab_web"
	labWebAuthMW = "lab-web-auth"
	labWebEnter  = "/_crucible/enter"
	webTokenTTL  = 60 * time.Second
	// webCookieTTL: a fixed 8 h, not cut at the lab's end; ending the lab closes the UI anyway, as every request
	// re-checks the lab.
	webCookieTTL = 8 * time.Hour
)

var (
	httpRouteGVR  = schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"}
	middlewareGVR = schema.GroupVersionResource{Group: "traefik.io", Version: "v1alpha1", Resource: "middlewares"}
)

// LabWebConfig is lab web's configuration (spec §2.4); the zero value is off.
type LabWebConfig struct {
	Domain         string // the parent domain, lower case, no port; "" is off
	Port           string // the port in a lab UI's address, "" for the scheme's default
	Scheme         string // http or https, from CRUCIBLE_PUBLIC_URL
	AuthURL        string // where Traefik sends the auth check
	Gateway        string // namespace/name of the Gateway the routes attach to
	ProxyNamespace string // where Traefik's pods run
}

func (c LabWebConfig) On() bool { return c.Domain != "" }

// ParseLabWeb reads CRUCIBLE_PUBLIC_URL and the CRUCIBLE_LAB_WEB_* variables. An empty domain turns lab web off. The
// port is the domain's own when it carries one, else the public URL's.
func ParseLabWeb(publicURL, domain, authURL, gateway, proxyNS string) (LabWebConfig, error) {
	if domain == "" {
		return LabWebConfig{}, nil
	}
	pub, err := url.Parse(publicURL)
	if err != nil || (pub.Scheme != "http" && pub.Scheme != "https") || pub.Host == "" {
		return LabWebConfig{}, errors.New("lab web needs CRUCIBLE_PUBLIC_URL to be an http or https URL")
	}
	c := LabWebConfig{Scheme: pub.Scheme, Port: pub.Port(), AuthURL: authURL, Gateway: gateway, ProxyNamespace: proxyNS}
	if c.ProxyNamespace == "" {
		c.ProxyNamespace = "kube-system"
	}
	host := domain
	if h, p, err := net.SplitHostPort(domain); err == nil {
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			return LabWebConfig{}, fmt.Errorf("CRUCIBLE_LAB_WEB_DOMAIN: bad port %q", p)
		}
		host, c.Port = h, p
	}
	c.Domain = strings.TrimSuffix(strings.ToLower(host), ".")
	if errs := validation.IsDNS1123Subdomain(c.Domain); len(errs) > 0 {
		return LabWebConfig{}, fmt.Errorf("CRUCIBLE_LAB_WEB_DOMAIN %q: %s", domain, errs[0])
	}
	if a, err := url.Parse(authURL); err != nil || (a.Scheme != "http" && a.Scheme != "https") || a.Host == "" {
		return LabWebConfig{}, errors.New("lab web needs CRUCIBLE_LAB_WEB_AUTH_URL, an http(s) URL Traefik can reach")
	}
	ns, name, _ := strings.Cut(gateway, "/")
	if len(validation.IsDNS1123Label(ns)) > 0 || len(validation.IsDNS1123Label(name)) > 0 {
		return LabWebConfig{}, fmt.Errorf("CRUCIBLE_LAB_WEB_GATEWAY %q must be namespace/name", gateway)
	}
	if len(validation.IsDNS1123Label(c.ProxyNamespace)) > 0 {
		return LabWebConfig{}, fmt.Errorf("CRUCIBLE_LAB_WEB_PROXY_NAMESPACE %q is not a namespace name", proxyNS)
	}
	return c, nil
}

func (c LabWebConfig) host(id, name string) string { return name + "-" + id + "." + c.Domain }

// Address is a lab UI's address (spec §2.2), ending in "/".
func (c LabWebConfig) Address(id, name string) string {
	a := c.Scheme + "://" + c.host(id, name)
	if c.Port != "" {
		a += ":" + c.Port
	}
	return a + "/"
}

// parseHost reads <name>-<id>.<domain>, in any case, with or without a port.
func (c LabWebConfig) parseHost(host string) (id, name string, ok bool) {
	host = strings.ToLower(host)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	label, ok := strings.CutSuffix(strings.TrimSuffix(host, "."), "."+c.Domain)
	i := strings.LastIndexByte(label, '-')
	if !ok || c.Domain == "" || i < 0 || strings.Contains(label, ".") {
		return "", "", false
	}
	name, id = label[:i], label[i+1:]
	if !validLabID(id) || len(name) > 15 || len(validation.IsDNS1123Label(name)) > 0 {
		return "", "", false
	}
	return id, name, true
}

// vclusterService is the name vCluster gives a Service it syncs from namespace lab-<id> of the vCluster "vc" to the
// host: <name>-x-<namespace>-x-<vcluster>. Lint keeps a vCluster lab's service names short enough
// (content.MaxVClusterWebService) that vCluster never shortens it with a hash.
func vclusterService(id, service string) string { return service + "-x-" + labNamespace(id) + "-x-vc" }

// labWebObjects is a lab's web routing (spec §2.3): an HTTPRoute per entry, the forwardAuth Middleware they all use,
// and the policy that lets the proxy's pods reach the lab's.
func labWebObjects(cfg LabWebConfig, id string, web []content.LabWeb, vcluster bool) ([]*unstructured.Unstructured, *unstructured.Unstructured, *networkingv1.NetworkPolicy) {
	ns := labNamespace(id)
	meta := func(name string) map[string]any {
		return map[string]any{"name": name, "namespace": ns, "labels": map[string]any{labLabel: id}}
	}
	gwNS, gwName, _ := strings.Cut(cfg.Gateway, "/")
	var routes []*unstructured.Unstructured
	for _, w := range web {
		backend := w.Service
		if vcluster {
			backend = vclusterService(id, w.Service)
		}
		routes = append(routes, &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "gateway.networking.k8s.io/v1", "kind": "HTTPRoute", "metadata": meta("web-" + w.Name),
			"spec": map[string]any{
				"parentRefs": []any{map[string]any{"group": "gateway.networking.k8s.io", "kind": "Gateway", "namespace": gwNS, "name": gwName, "sectionName": "labs"}},
				"hostnames":  []any{cfg.host(id, w.Name)},
				"rules": []any{map[string]any{
					"filters": []any{map[string]any{"type": "ExtensionRef",
						"extensionRef": map[string]any{"group": "traefik.io", "kind": "Middleware", "name": labWebAuthMW}}},
					"backendRefs": []any{map[string]any{"name": backend, "port": int64(w.Port)}},
				}},
			},
		}})
	}
	mw := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "traefik.io/v1alpha1", "kind": "Middleware", "metadata": meta(labWebAuthMW),
		"spec": map[string]any{"forwardAuth": map[string]any{"address": cfg.AuthURL}},
	}}
	np := &networkingv1.NetworkPolicy{ObjectMeta: hostedMeta(id, "lab-web"), Spec: networkingv1.NetworkPolicySpec{
		PodSelector: metav1.LabelSelector{},
		PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
		Ingress: []networkingv1.NetworkPolicyIngressRule{{From: []networkingv1.NetworkPolicyPeer{{
			NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": cfg.ProxyNamespace}},
			PodSelector:       &metav1.LabelSelector{MatchLabels: map[string]string{"app.kubernetes.io/name": "traefik"}},
		}}}},
	}}
	return routes, mw, np
}

// webKeys signs lab web tokens and cookies: HMAC-SHA256 under a random key made when the server starts (one replica;
// a restart only means opening the UI again). A value is <user>.<expiry>.<nonce>.<mac>; the MAC also covers what it
// is (token or cookie), the lab and the web entry, which come from the host it is presented to. A token works once:
// used ones are kept until they expire (one replica: in memory).
type webKeys struct {
	key  []byte
	mu   sync.Mutex
	used map[string]int64 // spent token → its expiry
}

func newWebKeys() *webKeys {
	k := make([]byte, 32)
	_, _ = rand.Read(k) // never fails (crypto/rand, Go 1.24+)
	return &webKeys{key: k, used: map[string]int64{}}
}

func (k *webKeys) sign(kind, id, name string, user, exp int64, nonce string) string {
	m := hmac.New(sha256.New, k.key)
	fmt.Fprintf(m, "%s|%s|%s|%d|%d|%s", kind, id, name, user, exp, nonce)
	return strconv.FormatInt(user, 10) + "." + strconv.FormatInt(exp, 10) + "." + nonce + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func (k *webKeys) mint(kind, id, name string, user int64, exp time.Time) string {
	n := make([]byte, 9)
	_, _ = rand.Read(n)
	return k.sign(kind, id, name, user, exp.Unix(), base64.RawURLEncoding.EncodeToString(n))
}

func (k *webKeys) check(kind, v, id, name string, now time.Time) (user, exp int64, ok bool) {
	f := strings.Split(v, ".")
	if len(f) != 4 {
		return 0, 0, false
	}
	user, err1 := strconv.ParseInt(f[0], 10, 64)
	exp, err2 := strconv.ParseInt(f[1], 10, 64)
	if err1 != nil || err2 != nil || now.Unix() >= exp || !hmac.Equal([]byte(v), []byte(k.sign(kind, id, name, user, exp, f[2]))) {
		return 0, 0, false
	}
	return user, exp, true
}

func (k *webKeys) token(id, name string, user int64, now time.Time) string {
	return k.mint("token", id, name, user, now.Add(webTokenTTL))
}

// useToken checks a token and spends it: the same token is refused from then on.
func (k *webKeys) useToken(v, id, name string, now time.Time) (int64, bool) {
	user, exp, ok := k.check("token", v, id, name, now)
	if !ok {
		return 0, false
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	// ponytail: a scan per use; the set holds only the last minute's tokens
	for t, e := range k.used {
		if now.Unix() >= e { // expired: refused by check from now on
			delete(k.used, t)
		}
	}
	if _, spent := k.used[v]; spent {
		return 0, false
	}
	k.used[v] = exp
	return user, true
}

func (k *webKeys) cookie(id, name string, user int64, now time.Time) string {
	return k.mint("cookie", id, name, user, now.Add(webCookieTTL))
}

func (k *webKeys) checkCookie(v, id, name string, now time.Time) (int64, bool) {
	user, _, ok := k.check("cookie", v, id, name, now)
	return user, ok
}

func (s *Service) labWebKeys() *webKeys {
	s.webKeysOnce.Do(func() { s.webKeys = newWebKeys() })
	return s.webKeys
}

// labWeb is the hosted runner when lab web is on, else nil.
func (s *Service) labWeb() *HostedClusterRunner {
	cl, ok := s.Runners["cluster"].(ClusterLabRunner)
	if !ok || cl.Hosted == nil || !cl.Hosted.Web.On() {
		return nil
	}
	return cl.Hosted
}

func hasWeb(lab *content.Lab, name string) bool {
	return lab.Cluster != nil && slices.ContainsFunc(lab.Cluster.Web, func(w content.LabWeb) bool { return w.Name == name })
}

// WebView is a web UI the lab page offers.
type WebView struct {
	Name string `json:"name"`
}

// webViews: a ready hosted lab's web entries, when lab web is on.
func (s *Service) webViews(inst *Instance, lab *content.Lab) []WebView {
	if inst.State != Ready || !isHosted(inst) || s.labWeb() == nil || lab.Cluster == nil {
		return nil
	}
	var out []WebView
	for _, w := range lab.Cluster.Web {
		out = append(out, WebView{Name: w.Name})
	}
	return out
}

type WebLink struct {
	URL string `json:"url"`
}

// OpenWeb is the link that signs the caller in to a lab UI: its address with a 60 s, single-use token (spec §2.5).
func (s *Service) OpenWeb(ctx context.Context, u *auth.User, labID, name string) (*WebLink, error) {
	inst, err := s.owned(ctx, u, labID)
	if err != nil {
		return nil, err
	}
	h := s.labWeb()
	if h == nil || !isHosted(inst) {
		return nil, apperr.Wrap(apperr.NotFound, "web UI not found")
	}
	if inst.State != Ready {
		return nil, apperr.Wrap(apperr.Conflict, "the lab is not ready")
	}
	lab, _, err := s.labContent(ctx, inst)
	if err != nil {
		return nil, err
	}
	if !hasWeb(lab, name) {
		return nil, apperr.Wrap(apperr.NotFound, "web UI not found")
	}
	return &WebLink{URL: h.Web.Address(inst.ID, name) + strings.TrimPrefix(labWebEnter, "/") + "?t=" + s.labWebKeys().token(inst.ID, name, u.ID, s.Now())}, nil
}

const labWebDenied = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>Crucible</title></head>
<body><p>Open this from your lab's page in Crucible.</p></body></html>
`

// LabWebAuth is Traefik's forwardAuth check for every request to a lab UI (spec §2.5). It changes nothing in Crucible
// and runs without a Crucible session: the answer rests on a token or cookie signed for this exact host, and on the
// lab page's own permission check, re-run every time.
func (s *Service) LabWebAuth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	h := s.labWeb()
	var id, name string
	ok := h != nil
	if ok {
		id, name, ok = h.Web.parseHost(r.Header.Get("X-Forwarded-Host"))
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	ctx := r.Context()
	inst, err := s.instByID(ctx, id)
	if err != nil {
		httpx.Error(w, err)
		return
	}
	if !isHosted(inst) || inst.State != Ready {
		http.NotFound(w, r)
		return
	}
	lab, _, err := s.labContent(ctx, inst)
	if err != nil {
		httpx.Error(w, err)
		return
	}
	if !hasWeb(lab, name) {
		http.NotFound(w, r)
		return
	}
	k, now := s.labWebKeys(), s.Now()
	maySee := func(user int64) bool {
		_, err := s.owned(ctx, &auth.User{ID: user}, id)
		return err == nil
	}
	// /_crucible/ is Crucible's on every lab host: the enter link however spelled, and nothing else under it ever
	// reaches the app (it would carry a token there).
	uri, err := url.ParseRequestURI(r.Header.Get("X-Forwarded-Uri"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	p := strings.ToLower(path.Clean(uri.Path))
	enter := p == labWebEnter
	if !enter && (p == "/_crucible" || strings.HasPrefix(p, "/_crucible/")) {
		http.NotFound(w, r)
		return
	}
	// Absolute: Traefik resolves a relative Location against the auth URL, which is Crucible's in-cluster address.
	home := h.Web.Address(id, name)
	if enter {
		if user, ok := k.useToken(uri.Query().Get("t"), id, name, now); ok && maySee(user) {
			http.SetCookie(w, &http.Cookie{Name: labWebCookie, Value: k.cookie(id, name, user, now), Path: "/",
				MaxAge: int(webCookieTTL.Seconds()), HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: h.Web.Scheme == "https"})
			http.Redirect(w, r, home, http.StatusFound)
			return
		}
	}
	// Every cookie of that name: a sibling lab UI may have set one for the parent domain to shadow ours.
	for _, c := range r.CookiesNamed(labWebCookie) {
		if user, ok := k.checkCookie(c.Value, id, name, now); ok && maySee(user) {
			if enter { // an old enter link, already signed in
				http.Redirect(w, r, home, http.StatusFound)
				return
			}
			w.WriteHeader(http.StatusOK)
			return
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = w.Write([]byte(labWebDenied))
}
