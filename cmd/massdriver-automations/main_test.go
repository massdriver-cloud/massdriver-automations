package main

import (
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/massdriver-cloud/massdriver-automations/pkg/automation"
)

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func startTest(t *testing.T, body string, names ...string) ([]automation.Mount, error) {
	t.Helper()
	t.Setenv("MASSDRIVER_ORGANIZATION_ID", "acme")
	t.Setenv("MASSDRIVER_API_KEY", "md_test")
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	return start(ctx, slog.New(slog.DiscardHandler), writeConfig(t, body), names)
}

func whsec(s string) string { return "whsec_" + base64.StdEncoding.EncodeToString([]byte(s)) }

func TestRunStartsEveryAutomationInTheFile(t *testing.T) {
	t.Setenv("MASSDRIVER_SIGNING_SECRET_ROLLBACK_ON_FAILURE", whsec("rollback"))
	t.Setenv("AUTODEPLOY_WHSEC", whsec("autodeploy"))
	mounts, err := startTest(t, "rollback-on-failure:\nautodeploy-downstream:\n  signing_secret_env: AUTODEPLOY_WHSEC\n")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range mounts {
		got = append(got, m.Name+"="+string(m.SigningSecret))
	}
	if strings.Join(got, ",") != "rollback-on-failure=rollback,autodeploy-downstream=autodeploy" {
		t.Fatalf("mounts = %v", got)
	}
}

func TestRunWithNamesStartsOnlyThose(t *testing.T) {
	t.Setenv("MASSDRIVER_SIGNING_SECRET_ROLLBACK_ON_FAILURE", whsec("rollback"))
	// router has no routes, so it would refuse to start.
	mounts, err := startTest(t, "rollback-on-failure:\nrouter:\n", "rollback-on-failure", "rollback-on-failure")
	if err != nil {
		t.Fatal(err)
	}
	if len(mounts) != 1 || mounts[0].Name != "rollback-on-failure" {
		t.Fatalf("mounts = %v", mounts)
	}
}

func TestRunRefusesAnUnknownKey(t *testing.T) {
	_, err := startTest(t, "rollback-on-failure:\nstash_sync:\n")
	var ce *automation.ConfigError
	if !errors.As(err, &ce) || !strings.HasSuffix(err.Error(), "stash_sync is not an automation; run `massdriver-automations list`") {
		t.Fatalf("err = %v", err)
	}
}

func TestRunRefusesAnEmptyFile(t *testing.T) {
	if _, err := startTest(t, "# nothing\n"); err == nil || !strings.Contains(err.Error(), "no automations") {
		t.Fatalf("err = %v", err)
	}
}

func TestStartFailureNamesTheAutomation(t *testing.T) {
	_, err := startTest(t, "rollback-on-failure:\n")
	var se *startError
	if !errors.As(err, &se) || se.name != "rollback-on-failure" || se.err.Error() != "missing required env vars: [MASSDRIVER_SIGNING_SECRET_ROLLBACK_ON_FAILURE or MASSDRIVER_SIGNING_SECRET]" {
		t.Fatalf("err = %v", err)
	}

	t.Setenv("MASSDRIVER_SIGNING_SECRET_ROUTER", whsec("router"))
	_, err = startTest(t, "router:\n  engine: jq\n")
	if !errors.As(err, &se) || se.name != "router" || !strings.Contains(err.Error(), "router: routes: at least one route is required") {
		t.Fatalf("err = %v", err)
	}
}

func secrets(mounts []automation.Mount) string {
	var got []string
	for _, m := range mounts {
		got = append(got, m.Name+"="+string(m.SigningSecret))
	}
	return strings.Join(got, ",")
}

func TestSharedSigningSecret(t *testing.T) {
	const file = "rollback-on-failure:\nautodeploy-downstream:\n"

	t.Run("shared only", func(t *testing.T) {
		t.Setenv("MASSDRIVER_SIGNING_SECRET", whsec("shared"))
		mounts, err := startTest(t, file)
		if err != nil {
			t.Fatal(err)
		}
		if got := secrets(mounts); got != "rollback-on-failure=shared,autodeploy-downstream=shared" {
			t.Fatalf("mounts = %s", got)
		}
	})

	t.Run("per-automation only", func(t *testing.T) {
		t.Setenv("MASSDRIVER_SIGNING_SECRET_ROLLBACK_ON_FAILURE", whsec("rollback"))
		t.Setenv("AUTODEPLOY_WHSEC", whsec("autodeploy"))
		mounts, err := startTest(t, "rollback-on-failure:\nautodeploy-downstream:\n  signing_secret_env: AUTODEPLOY_WHSEC\n")
		if err != nil {
			t.Fatal(err)
		}
		if got := secrets(mounts); got != "rollback-on-failure=rollback,autodeploy-downstream=autodeploy" {
			t.Fatalf("mounts = %s", got)
		}
	})

	t.Run("both, per-automation wins", func(t *testing.T) {
		t.Setenv("MASSDRIVER_SIGNING_SECRET", whsec("shared"))
		t.Setenv("MASSDRIVER_SIGNING_SECRET_ROLLBACK_ON_FAILURE", whsec("rollback"))
		mounts, err := startTest(t, file)
		if err != nil {
			t.Fatal(err)
		}
		if got := secrets(mounts); got != "rollback-on-failure=rollback,autodeploy-downstream=shared" {
			t.Fatalf("mounts = %s", got)
		}
	})

	t.Run("both, signing_secret_env wins", func(t *testing.T) {
		t.Setenv("MASSDRIVER_SIGNING_SECRET", whsec("shared"))
		t.Setenv("AUTODEPLOY_WHSEC", whsec("autodeploy"))
		mounts, err := startTest(t, "autodeploy-downstream:\n  signing_secret_env: AUTODEPLOY_WHSEC\n")
		if err != nil {
			t.Fatal(err)
		}
		if got := secrets(mounts); got != "autodeploy-downstream=autodeploy" {
			t.Fatalf("mounts = %s", got)
		}
	})

	// The operator named a variable, so a missing one is a mistake, not a reason to fall back.
	t.Run("named variable missing does not fall back", func(t *testing.T) {
		t.Setenv("MASSDRIVER_SIGNING_SECRET", whsec("shared"))
		_, err := startTest(t, "autodeploy-downstream:\n  signing_secret_env: AUTODEPLOY_WHSEC\n")
		var se *startError
		if !errors.As(err, &se) || se.name != "autodeploy-downstream" || se.err.Error() != "missing required env vars: [AUTODEPLOY_WHSEC]" {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("neither", func(t *testing.T) {
		t.Setenv("MASSDRIVER_SIGNING_SECRET_ROLLBACK_ON_FAILURE", whsec("rollback"))
		_, err := startTest(t, file)
		var se *startError
		if !errors.As(err, &se) || se.name != "autodeploy-downstream" || se.err.Error() != "missing required env vars: [MASSDRIVER_SIGNING_SECRET_AUTODEPLOY_DOWNSTREAM or MASSDRIVER_SIGNING_SECRET]" {
			t.Fatalf("err = %v", err)
		}
	})
}
