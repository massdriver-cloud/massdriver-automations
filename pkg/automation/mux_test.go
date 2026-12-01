package automation

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type mountedAutomation struct {
	events chan string
}

func (m mountedAutomation) Handle(_ context.Context, ev Event) error {
	m.events <- ev.ID
	return nil
}

func (mountedAutomation) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
}

func TestMuxServesEachAutomationUnderItsName(t *testing.T) {
	exp := recordSpans(t)
	buf := &logBuffer{}
	logger, err := NewLogger(buf, "json", "info")
	if err != nil {
		t.Fatal(err)
	}
	driftSecret, routerSecret := []byte("drift-secret"), []byte("router-secret")
	drift, router := mountedAutomation{make(chan string, 1)}, mountedAutomation{make(chan string, 1)}
	h := Mux(
		Mount{Name: "drift", Automation: drift, SigningSecret: driftSecret, Log: logger.With("automation", "drift")},
		Mount{Name: "router", Automation: router, SigningSecret: routerSecret, Log: logger.With("automation", "router")},
	)

	post := func(path string, secret []byte) int {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(eventBody))
		SignRequest(req, secret, "evt-1", []byte(eventBody), time.Now())
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	if code := post("/drift"+HookPath, driftSecret); code != http.StatusNoContent {
		t.Fatalf("drift hook = %d", code)
	}
	if got := <-drift.events; got != "evt-1" {
		t.Fatalf("drift got %q", got)
	}
	if code := post("/router"+HookPath, driftSecret); code != http.StatusUnauthorized {
		t.Fatalf("router hook with drift's secret = %d, want 401", code)
	}
	if code := post(HookPath, driftSecret); code != http.StatusNotFound {
		t.Fatalf("root hook = %d, want 404", code)
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/router/status", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "ok" {
		t.Fatalf("router status = %d %q", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("healthz = %d", rec.Code)
	}
	select {
	case id := <-router.events:
		t.Fatalf("router handled %s", id)
	default:
	}

	var paths []string
	for _, l := range buf.lines(t) {
		if l["msg"] == "request" {
			paths = append(paths, l["automation"].(string)+" "+l["path"].(string))
		}
	}
	want := "drift /drift/hooks/massdriver,router /router/hooks/massdriver,router /router/status"
	if got := strings.Join(paths, ","); got != want {
		t.Errorf("access log = %s\nwant         %s", got, want)
	}

	var spans []string
	for _, s := range exp.GetSpans() {
		spans = append(spans, s.Name+" automation="+attrs(s)["automation"].AsString())
	}
	want = "POST /drift/hooks/massdriver automation=drift,POST /router/hooks/massdriver automation=router,GET /router/status automation=router"
	if got := strings.Join(spans, ","); got != want {
		t.Errorf("spans = %s\nwant    %s", got, want)
	}
}
