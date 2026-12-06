package httpapi

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/go-chi/chi/v5"

	"crucible/internal/agenthub"
	"crucible/internal/labs"
	"crucible/internal/learn"
)

func TestHealthzAndSPAFallback(t *testing.T) {
	web := t.TempDir()
	_ = os.WriteFile(filepath.Join(web, "index.html"), []byte("<html>forge</html>"), 0o644)
	r := NewRouter(Deps{Learn: &learn.Service{}, Labs: &labs.Service{}, Hub: agenthub.New(), WebDir: web})

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/healthz", nil))
	if w.Code != 200 || w.Body.String() != "ok" {
		t.Fatalf("healthz: %d %q", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/p/forge/forge-101", nil))
	if w.Code != 200 || w.Body.String() != "<html>forge</html>" {
		t.Fatalf("spa fallback: %d %q", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/api/nope", nil))
	if w.Code != 404 {
		t.Fatalf("unknown api route must 404, got %d", w.Code)
	}
}

// Traefik calls the lab web auth check with no Crucible session: it is mounted outside session auth (the handler's own
// 404 here, as lab web is off; behind auth it would be a 401).
func TestLabWebAuthNeedsNoSession(t *testing.T) {
	r := NewRouter(Deps{Learn: &learn.Service{}, Labs: &labs.Service{}, Hub: agenthub.New(), WebDir: t.TempDir()})
	mounted := false
	_ = chi.Walk(r, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		mounted = mounted || method == "GET" && route == "/api/lab-web/auth"
		return nil
	})
	if !mounted {
		t.Fatal("GET /api/lab-web/auth is not mounted")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/api/lab-web/auth", nil))
	if w.Code != 404 {
		t.Fatalf("lab web auth without a session: %d %s", w.Code, w.Body.String())
	}
}
