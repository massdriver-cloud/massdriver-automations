package automation_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/massdriver-cloud/massdriver-automations/automations"
	"github.com/massdriver-cloud/massdriver-automations/pkg/automation"
)

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// closedURL is the URL of a server that refuses connections, so every call to it fails.
func closedURL(t *testing.T) string {
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	return srv.URL
}

func TestLogsAndSpansNeverHoldSecrets(t *testing.T) {
	signingKey := []byte("leak-signing-key-0123456789abcdef")
	dead := closedURL(t)
	secrets := map[string]string{
		"MASSDRIVER_API_KEY":                       "md_leak_api_key",
		"MASSDRIVER_SIGNING_SECRET_AUDIT_ARCHIVER": "whsec_" + base64.StdEncoding.EncodeToString(signingKey),
		"SLACK_SIGNING_SECRET":                     "leak-slack-signing-secret",
		"GITHUB_TOKEN":                             "ghp_leak_github_token",
		"DD_API_KEY":                               "leak-datadog-api-key",
		"SPLUNK_HEC_TOKEN":                         "leak-splunk-hec-token",
		"CUSTOM_HEC_TOKEN":                         "leak-custom-hec-token",
		"TEAMS_WEBHOOK_URL":                        dead + "/workflows/leak-teams-path",
		"DRIFT_RUN_TOKEN":                          "leak-drift-run-token",
		"FREEZE_ADMIN_TOKEN":                       "leak-freeze-admin-token",
	}
	for k, v := range secrets {
		t.Setenv(k, v)
	}
	t.Setenv("MASSDRIVER_ORGANIZATION_ID", "acme")
	t.Setenv("MASSDRIVER_URL", dead)
	t.Setenv("STATE_DIR", t.TempDir())
	t.Setenv("AWS_REGION", "us-east-1")

	buf := &lockedBuffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	spans := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(spans))
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.TraceContext{})
	t.Cleanup(func() {
		otel.SetTracerProvider(noop.NewTracerProvider())
		otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator())
	})

	ctx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)

	// Startup of every automation, with its example config, as a bot and as a webhook.
	for _, slackEnv := range []map[string]string{
		{"SLACK_BOT_TOKEN": "xoxb-leak-bot-token", "SLACK_WEBHOOK_URL": ""},
		{"SLACK_BOT_TOKEN": "", "SLACK_WEBHOOK_URL": dead + "/services/T000/B000/leak-webhook-path"},
	} {
		for k, v := range slackEnv {
			t.Setenv(k, v)
			if v != "" {
				secrets[k] = v
			}
		}
		for _, d := range automations.All {
			f, err := automation.ReadConfigFile(filepath.Join("..", "..", "automations", d.Name, "config.example.yaml"))
			if err != nil {
				t.Fatal(err)
			}
			section, err := f.Config(d.Name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := d.New(ctx, section); err != nil {
				slog.Error("exit", "automation", d.Name, "err", err)
			}
		}
	}

	// A config that names its own token variable, and a sink that fails.
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(cfgPath, []byte("audit-archiver:\n  splunk:\n    url: "+dead+"\n    token_env: CUSTOM_HEC_TOKEN\n  datadog:\n    url: "+dead+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := automation.ReadConfigFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	section, err := f.Config("audit-archiver")
	if err != nil {
		t.Fatal(err)
	}
	a, err := definition(t, "audit-archiver").New(ctx, section)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := automation.SigningSecretFromEnv(automation.DefaultSigningSecretEnv("audit-archiver"))
	if err != nil {
		t.Fatal(err)
	}

	// Serve logs its startup and shutdown.
	sctx, cancel := context.WithCancel(ctx)
	served := make(chan error, 1)
	go func() {
		served <- automation.Serve(sctx, "127.0.0.1:0", automation.Mount{Name: "audit-archiver", Automation: a, SigningSecret: secret})
	}()
	time.Sleep(100 * time.Millisecond)
	cancel()
	if err := <-served; err != nil {
		t.Fatal(err)
	}

	// One event whose sinks fail.
	body, _ := json.Marshal(map[string]any{"id": "evt-leak", "type": "project.created", "data": map[string]any{"entity": map[string]any{}}})
	req := httptest.NewRequest(http.MethodPost, automation.HookPath, bytes.NewReader(body))
	automation.SignRequest(req, signingKey, "evt-leak", body, time.Now())
	rec := httptest.NewRecorder()
	automation.Handler(a, signingKey).ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want the failed sinks to answer 500", rec.Code)
	}

	// One Slack post that fails, through the webhook.
	rb, err := definition(t, "rollback-on-failure").New(ctx, automation.Config{Name: "rollback-on-failure"})
	if err != nil {
		t.Fatal(err)
	}
	failed, _ := json.Marshal(map[string]any{
		"id": "evt-rollback", "type": "deployment.failed", "subject": "mri:acme:api:prod:deployment:d1",
		"data": map[string]any{
			"entity":     map[string]any{"id": "d1", "rollback_of_deployment_id": "d0"},
			"attributes": map[string]any{"md-instance": "api-prod-db", "autorollback": "true"},
			"metadata":   map[string]any{"deployment_action": "PROVISION"},
		},
	})
	req = httptest.NewRequest(http.MethodPost, automation.HookPath, bytes.NewReader(failed))
	automation.SignRequest(req, signingKey, "evt-rollback", failed, time.Now())
	automation.Handler(rb, signingKey).ServeHTTP(httptest.NewRecorder(), req)

	logs := buf.String()
	var clientSpans int
	for _, s := range spans.GetSpans() {
		if s.SpanKind == trace.SpanKindClient {
			clientSpans++
		}
		logs += "\n" + s.Name + " " + s.Status.Description
		for _, kv := range s.Attributes {
			logs += " " + string(kv.Key) + "=" + kv.Value.String()
		}
		for _, e := range s.Events {
			for _, kv := range e.Attributes {
				logs += " " + string(kv.Key) + "=" + kv.Value.String()
			}
		}
	}
	if clientSpans == 0 {
		t.Error("no client spans; the sinks and the Slack webhook should be traced")
	}
	for _, want := range []string{`"msg":"listening"`, `"msg":"event handler failed"`, `"msg":"slack post failed"`} {
		if !strings.Contains(logs, want) {
			t.Errorf("logs are missing %s", want)
		}
	}
	for name, v := range secrets {
		probe := v
		if i := strings.LastIndex(v, "/"); strings.HasPrefix(v, "http") && i > 0 {
			// A webhook URL's secret is its path; the host may be logged.
			probe = v[i+1:]
		}
		if strings.Contains(logs, probe) {
			t.Errorf("logs or spans hold %s", name)
		}
	}
}

func definition(t *testing.T, name string) automation.Definition {
	t.Helper()
	for _, d := range automations.All {
		if d.Name == name {
			return d
		}
	}
	t.Fatalf("no automation %s", name)
	return automation.Definition{}
}
