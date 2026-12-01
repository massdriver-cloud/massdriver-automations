package automation

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type testConfig struct {
	Channel string   `yaml:"channel"`
	Rules   []string `yaml:"rules"`
	Nested  struct {
		Key string `yaml:"key"`
	} `yaml:"nested"`
}

func (c *testConfig) Validate() error {
	if len(c.Rules) == 0 {
		return errors.New("rules: at least one rule is required")
	}
	return nil
}

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestConfigFileSectionsKeepDefaults(t *testing.T) {
	path := writeConfig(t, "# header\ndrift:\n  rules: [a, b]\nrouter:\n  channel: '#r'\n  rules: [c]\n")
	f, err := ReadConfigFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.Names(), ","); got != "drift,router" {
		t.Fatalf("names = %s", got)
	}
	cfg := testConfig{Channel: "#default"}
	if err := LoadConfigFile(path, "drift", &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Channel != "#default" || strings.Join(cfg.Rules, ",") != "a,b" {
		t.Fatalf("cfg = %+v", cfg)
	}
	cfg = testConfig{}
	if err := LoadConfigFile(path, "router", &cfg); err != nil || cfg.Channel != "#r" {
		t.Fatalf("cfg = %+v, err = %v", cfg, err)
	}
}

func TestConfigPathDefault(t *testing.T) {
	t.Setenv("CONFIG_FILE", "")
	if ConfigPath() != "/etc/massdriver-automations/config.yaml" {
		t.Fatalf("ConfigPath() = %q", ConfigPath())
	}
}

func TestSigningSecretEnvIsTheRunnersKey(t *testing.T) {
	path := writeConfig(t, "drift:\n  signing_secret_env: DRIFT_WHSEC\n  rules: [a]\nrouter:\n  rules: [b]\n")
	f, err := ReadConfigFile(path)
	if err != nil {
		t.Fatal(err)
	}
	c, err := f.Config("drift")
	if err != nil || c.SigningSecretEnv != "DRIFT_WHSEC" {
		t.Fatalf("SigningSecretEnv = %q, err = %v", c.SigningSecretEnv, err)
	}
	var cfg testConfig
	if err := c.Decode(&cfg); err != nil {
		t.Fatalf("the automation saw signing_secret_env: %v", err)
	}
	if c, _ := f.Config("router"); c.SigningSecretEnv != "" {
		t.Fatalf("router SigningSecretEnv = %q", c.SigningSecretEnv)
	}
	if DefaultSigningSecretEnv("stash-sync") != "MASSDRIVER_SIGNING_SECRET_STASH_SYNC" {
		t.Fatalf("default = %s", DefaultSigningSecretEnv("stash-sync"))
	}
}

func TestConfigFileRefusesAListOrAFlowSection(t *testing.T) {
	for body, want := range map[string]string{
		"- drift\n":                         "line 1: want a map from automation name to its config",
		"drift: {rules: [a]}\n":             "drift: line 1: write the config of drift as a block, one key per line, under its name",
		"drift:\n  - a\n":                   "drift: line 2: want a map",
		"drift:\n  rules: [a]\ndrift: {}\n": "line 3: drift appears twice",
	} {
		path := writeConfig(t, body)
		err := LoadConfigFile(path, "drift", &testConfig{})
		if err == nil || err.Error() != path+": "+want {
			t.Errorf("%q: err = %v, want %s", body, err, want)
		}
	}
}

func TestConfigRefusesUnknownKeysWithPathNameAndFileLine(t *testing.T) {
	path := writeConfig(t, "router:\n  rules: [b]\ndrift:\n  rules: [a]\n  nested:\n    key: x\n    extra: y\n  chanel: '#typo'\n")
	err := LoadConfigFile(path, "drift", &testConfig{})
	var ce *ConfigError
	if !errors.As(err, &ce) || ce.Path != path || ce.Automation != "drift" {
		t.Fatalf("err = %v, want a ConfigError for drift in %s", err, path)
	}
	want := path + ": drift: line 7: field extra not found; line 8: field chanel not found"
	if err.Error() != want {
		t.Fatalf("err = %q\nwant  %q", err, want)
	}
}

func TestMissingSectionRunsValidate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.yaml")
	err := LoadConfigFile(path, "drift", &testConfig{})
	if err == nil || err.Error() != path+": drift: rules: at least one rule is required" {
		t.Fatalf("err = %v", err)
	}

	type optional struct {
		Channel string `yaml:"channel"`
	}
	cfg := optional{Channel: "#default"}
	if err := LoadConfigFile(path, "drift", &cfg); err != nil || cfg.Channel != "#default" {
		t.Fatalf("cfg = %+v, err = %v", cfg, err)
	}
	if err := LoadConfigFile(writeConfig(t, "drift:\n  # nothing\n"), "drift", &cfg); err != nil {
		t.Fatal(err)
	}
}

func TestConfigBadYAML(t *testing.T) {
	path := writeConfig(t, "drift:\n  rules: [a\n")
	if err := LoadConfigFile(path, "drift", &testConfig{}); err == nil || !strings.HasPrefix(err.Error(), path+": yaml: line ") {
		t.Fatalf("err = %v", err)
	}
}

func TestConfigErrorsNeverQuoteValues(t *testing.T) {
	type cfg struct {
		Timeout time.Duration `yaml:"timeout"`
		Tags    []string      `yaml:"tags"`
		Count   int           `yaml:"count"`
	}
	path := writeConfig(t, "x:\n  timeout: xoxb-not-a-duration\n  tags: env:secret-tag\n  count: hunter2\n")
	err := LoadConfigFile(path, "x", &cfg{})
	if err == nil {
		t.Fatal("no error")
	}
	for _, v := range []string{"xoxb-not-a-duration", "secret-tag", "hunter2", "time.Duration", "[]string"} {
		if strings.Contains(err.Error(), v) {
			t.Errorf("error quotes %q: %v", v, err)
		}
	}
	want := path + ": x: line 2: a str value is the wrong type here; line 3: a str value is the wrong type here; line 4: a str value is the wrong type here"
	if err.Error() != want {
		t.Errorf("err = %q\nwant  %q", err, want)
	}
}

func TestIsSigningSecretEnv(t *testing.T) {
	t.Setenv("CUSTOM_WHSEC", "whsec_"+"AAAA")
	if IsSigningSecretEnv("CUSTOM_WHSEC") {
		t.Fatal("a name no automation read is a signing secret")
	}
	if _, err := SigningSecretFromEnv("CUSTOM_WHSEC"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"CUSTOM_WHSEC", "MASSDRIVER_SIGNING_SECRET_DRIFT", SharedSigningSecretEnv} {
		if !IsSigningSecretEnv(name) {
			t.Errorf("%s is not a signing secret", name)
		}
	}
	if IsSigningSecretEnv("GITHUB_TOKEN") {
		t.Error("GITHUB_TOKEN is a signing secret")
	}
}
